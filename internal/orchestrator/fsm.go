package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"koda/internal/agents"
	"koda/internal/config"
	"koda/internal/contracts"
	"koda/internal/gitops"
	"koda/internal/preflight"
	"koda/internal/skills"
	"koda/internal/store"
)

// Engine orchestrates deterministic KODA FSM runs (Phases 1-8).
// It never imports any TUI package; all communication happens over typed channels and methods.
type Engine struct {
	deps Dependencies
}

// NewEngine constructs an orchestrator Engine from Dependencies.
func NewEngine(deps Dependencies) (*Engine, error) {
	if deps.Config == nil {
		return nil, fmt.Errorf("config is required")
	}
	if deps.ProjectsFile == nil {
		return nil, fmt.Errorf("projects file is required")
	}
	if deps.Store == nil {
		return nil, fmt.Errorf("store is required")
	}
	if deps.Runner == nil {
		return nil, fmt.Errorf("agent runner is required")
	}
	if deps.CheckRunner == nil {
		deps.CheckRunner = ShellCheckRunner{}
	}
	if deps.SkillsDir == "" && deps.HomeDir != "" {
		deps.SkillsDir = filepath.Join(deps.HomeDir, "skills")
	}
	return &Engine{deps: deps}, nil
}

// RunSession represents an active asynchronous FSM execution.
type RunSession struct {
	engine *Engine
	ctx    context.Context
	cancel context.CancelFunc

	mu        sync.RWMutex
	runID     string
	state     store.RunState
	meta      *store.RunMeta
	worktrees map[string]string
	resuming  bool

	logMu  sync.Mutex
	runLog strings.Builder

	events           chan Event
	done             chan Result
	answersCh        chan *contracts.AnswersReport
	specDecisionCh   chan SpecDecision
	deliveryDecision chan DeliveryDecision
}

// RunID returns the allocated run identifier.
func (s *RunSession) RunID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runID
}

// State returns the current FSM state.
func (s *RunSession) State() store.RunState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// Events returns the read-only stream of typed FSM events.
func (s *RunSession) Events() <-chan Event {
	return s.events
}

// Done returns a channel that receives the final Result when the run terminates.
func (s *RunSession) Done() <-chan Result {
	return s.done
}

// Cancel aborts the active run and triggers process-group termination on any running agent.
func (s *RunSession) Cancel() {
	s.cancel()
}

// SubmitAnswers delivers human answers while paused in AWAITING_ANSWERS.
func (s *RunSession) SubmitAnswers(ans *contracts.AnswersReport) error {
	if ans == nil {
		return fmt.Errorf("answers report is nil")
	}
	if err := ans.Validate(); err != nil {
		return fmt.Errorf("invalid answers: %w", err)
	}
	select {
	case s.answersCh <- ans:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

// SubmitSpecDecision delivers human approval/revision/cancellation while paused in AWAITING_SPEC_APPROVAL.
func (s *RunSession) SubmitSpecDecision(dec SpecDecision) error {
	select {
	case s.specDecisionCh <- dec:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

// SubmitDeliveryDecision delivers the chosen delivery strategy while paused in AWAITING_DELIVERY_APPROVAL.
func (s *RunSession) SubmitDeliveryDecision(dec DeliveryDecision) error {
	select {
	case s.deliveryDecision <- dec:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

// Start creates a new RunSession and runs Phases 1-8 asynchronously.
func (e *Engine) Start(parentCtx context.Context, opts StartOptions) (*RunSession, error) {
	prompt := strings.TrimSpace(opts.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("prompt is required")
	}
	mentions := preflight.ParseProjectMentions(prompt)
	if len(mentions) == 0 {
		return nil, fmt.Errorf("no @project mentioned in prompt")
	}

	agentName := strings.TrimSpace(opts.AgentOverride)
	if agentName == "" {
		agentName = e.deps.Config.ActiveAgent
	}
	agCfg, ok := e.deps.Config.Agents[agentName]
	if !ok {
		return nil, fmt.Errorf("unknown agent %q", agentName)
	}

	meta, err := e.deps.Store.CreateRun(
		prompt,
		mentions,
		agentName,
		agCfg.Models.Orchestrator,
		agCfg.Models.Executor,
	)
	if err != nil {
		return nil, fmt.Errorf("create run: %w", err)
	}

	ctx, cancel := context.WithCancel(parentCtx)
	sess := &RunSession{
		engine:           e,
		ctx:              ctx,
		cancel:           cancel,
		runID:            meta.RunID,
		state:            store.StatePreflight,
		meta:             meta,
		worktrees:        make(map[string]string),
		events:           make(chan Event, 128),
		done:             make(chan Result, 1),
		answersCh:        make(chan *contracts.AnswersReport, 1),
		specDecisionCh:   make(chan SpecDecision, 1),
		deliveryDecision: make(chan DeliveryDecision, 1),
	}

	go sess.runLoop()
	return sess, nil
}

// Resume reloads an existing non-DONE run from ~/.koda/runs/<run_id>/ and continues
// from the last valid persisted artifact (reusing existing git worktrees when present).
func (e *Engine) Resume(parentCtx context.Context, opts ResumeOptions) (*RunSession, error) {
	runID := strings.TrimSpace(opts.RunID)
	if runID == "" {
		return nil, fmt.Errorf("run_id is required")
	}

	meta, err := e.deps.Store.LoadMeta(runID)
	if err != nil {
		return nil, fmt.Errorf("load run %s: %w", runID, err)
	}
	if meta.State == store.StateDone {
		return nil, fmt.Errorf("run %s is already DONE", runID)
	}

	agentName := strings.TrimSpace(opts.AgentOverride)
	if agentName == "" {
		agentName = strings.TrimSpace(meta.Agent)
	}
	if agentName == "" {
		agentName = e.deps.Config.ActiveAgent
	}
	agCfg, ok := e.deps.Config.Agents[agentName]
	if !ok {
		return nil, fmt.Errorf("unknown agent %q", agentName)
	}

	prevState := meta.State
	meta.Agent = agentName
	meta.OrchestratorModel = agCfg.Models.Orchestrator
	meta.ExecutorModel = agCfg.Models.Executor
	meta.Error = ""
	if err := e.deps.Store.SaveMeta(meta); err != nil {
		return nil, fmt.Errorf("save resumed meta: %w", err)
	}

	ctx, cancel := context.WithCancel(parentCtx)
	sess := &RunSession{
		engine:           e,
		ctx:              ctx,
		cancel:           cancel,
		runID:            meta.RunID,
		state:            prevState,
		meta:             meta,
		worktrees:        make(map[string]string),
		resuming:         true,
		events:           make(chan Event, 128),
		done:             make(chan Result, 1),
		answersCh:        make(chan *contracts.AnswersReport, 1),
		specDecisionCh:   make(chan SpecDecision, 1),
		deliveryDecision: make(chan DeliveryDecision, 1),
	}

	// Preserve existing run.log history before appending resume entries.
	if prevLog, err := e.deps.Store.ReadArtifact(runID, "run.log"); err == nil && len(prevLog) > 0 {
		sess.runLog.Write(prevLog)
		if !strings.HasSuffix(string(prevLog), "\n") {
			sess.runLog.WriteByte('\n')
		}
	}
	sess.appendRunLog(fmt.Sprintf("=== RESUMING RUN from state %s (agent=%s) ===", prevState, agentName))
	sess.flushRunLog()

	go sess.runLoop()
	return sess, nil
}

func (s *RunSession) appendRunLog(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	s.logMu.Lock()
	fmt.Fprintf(&s.runLog, "[%s] %s\n", time.Now().UTC().Format(time.RFC3339), line)
	s.logMu.Unlock()
}

func (s *RunSession) flushRunLog() {
	s.logMu.Lock()
	content := s.runLog.String()
	s.logMu.Unlock()
	if content == "" {
		return
	}
	_ = s.engine.deps.Store.WriteArtifact(s.runID, "run.log", []byte(content))
}

func (s *RunSession) emit(ev Event) {
	ev.Timestamp = time.Now().UTC()
	ev.RunID = s.runID
	if ev.State == "" {
		ev.State = s.State()
	}
	switch ev.Type {
	case EventStateChanged:
		s.appendRunLog(fmt.Sprintf("STATE %s -> %s %s", ev.PrevState, ev.State, strings.TrimSpace(ev.Message)))
	case EventArtifactWritten:
		s.appendRunLog(fmt.Sprintf("ARTIFACT [%s] %s", ev.Phase, ev.Artifact))
	case EventLog:
		s.appendRunLog(fmt.Sprintf("LOG [%s] %s", ev.Phase, ev.Message))
	case EventError:
		s.appendRunLog(fmt.Sprintf("ERROR [%s] %s", ev.State, ev.Message))
	case EventAgentStream:
		if ev.Stream != nil && ev.Stream.Type == agents.EventStderr {
			s.appendRunLog(fmt.Sprintf("STDERR [%s] %s", ev.Phase, ev.Stream.Text))
		}
	}
	select {
	case s.events <- ev:
	case <-s.ctx.Done():
	}
}

func (s *RunSession) transition(next store.RunState, msg string) {
	s.mu.Lock()
	prev := s.state
	s.state = next
	s.meta.State = next
	metaCopy := *s.meta
	s.mu.Unlock()

	_ = s.engine.deps.Store.SaveMeta(&metaCopy)
	s.emit(Event{
		Type:      EventStateChanged,
		PrevState: prev,
		State:     next,
		Message:   msg,
	})
	s.flushRunLog()
}

func (s *RunSession) finish(finalState store.RunState, delivery *contracts.DeliveryReport, err error) {
	if err != nil {
		s.mu.Lock()
		s.meta.Error = err.Error()
		s.mu.Unlock()
	}
	if s.State() != finalState {
		s.transition(finalState, "")
	} else if err != nil {
		s.mu.RLock()
		metaCopy := *s.meta
		s.mu.RUnlock()
		_ = s.engine.deps.Store.SaveMeta(&metaCopy)
	}
	if err != nil {
		s.emit(Event{Type: EventError, State: finalState, Err: err, Message: err.Error()})
	}
	s.flushRunLog()
	s.mu.RLock()
	wtCopy := make(map[string]string, len(s.worktrees))
	for k, v := range s.worktrees {
		wtCopy[k] = v
	}
	s.mu.RUnlock()

	close(s.events)
	s.done <- Result{
		RunID:      s.runID,
		FinalState: finalState,
		Worktrees:  wtCopy,
		Delivery:   delivery,
		Err:        err,
	}
	close(s.done)
}

func (s *RunSession) runLoop() {
	cfg := s.engine.deps.Config
	st := s.engine.deps.Store
	composer := skills.New(s.engine.deps.SkillsDir)

	// =========================================================================
	// PHASE 1 — PREFLIGHT (Go, 0 tokens)
	// =========================================================================
	var (
		contextMD string
		projects  []string
	)
	if s.resuming {
		if raw, err := st.ReadArtifact(s.runID, "01-context.md"); err == nil && strings.TrimSpace(string(raw)) != "" {
			contextMD = string(raw)
			projects = append([]string(nil), s.meta.Projects...)
			if len(projects) == 0 {
				projects = preflight.ParseProjectMentions(s.meta.Prompt)
			}
			s.emit(Event{Type: EventLog, Phase: "preflight", Message: "Resuming: reusing existing 01-context.md"})
		}
	}
	if contextMD == "" {
		pfRes, err := preflight.Run(s.ctx, preflight.Request{
			RunID:        s.runID,
			Timestamp:    s.meta.CreatedAt,
			Prompt:       s.meta.Prompt,
			ProjectsFile: s.engine.deps.ProjectsFile,
			SkillsDir:    s.engine.deps.SkillsDir,
		})
		if err != nil {
			s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("preflight: %w", err))
			return
		}
		if err := st.WriteArtifact(s.runID, "01-context.md", []byte(pfRes.ContextMarkdown)); err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("write 01-context.md: %w", err))
			return
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "preflight", Artifact: "01-context.md"})
		contextMD = pfRes.ContextMarkdown
		projects = pfRes.Projects
	}

	projectPaths, projectStacks, err := s.resolveProjectMetadata(projects)
	if err != nil {
		s.finish(store.StateError, nil, err)
		return
	}

	// =========================================================================
	// PHASE 2 — DISCOVERY (Orchestrator, ModeReadOnly)
	// =========================================================================
	var (
		questions   *contracts.QuestionsReport
		discoveryMD string
	)
	if s.resuming {
		if raw, err := st.ReadArtifact(s.runID, "03-questions.json"); err == nil {
			var q contracts.QuestionsReport
			if json.Unmarshal(raw, &q) == nil && q.Validate() == nil {
				questions = &q
				if dm, err := st.ReadArtifact(s.runID, "02-discovery.md"); err == nil {
					discoveryMD = string(dm)
				}
				s.emit(Event{Type: EventLog, Phase: "discovery", Message: "Resuming: reusing existing 02-discovery.md and 03-questions.json"})
			}
		}
	}
	if questions == nil {
		s.transition(store.StateDiscovery, "Running technical discovery (read-only)")
		discSkills, err := composer.Compose(skills.ComposeOptions{
			Stacks:     projectStacks,
			ProjectIDs: projects,
			Phase:      "discovery",
		})
		if err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("compose discovery skills: %w", err))
			return
		}

		discPrompt := buildDiscoveryPrompt(discSkills.Render(), s.runID, contextMD)
		var discRes agents.Result
		questions, discRes, err = agents.RunJSON(
			s.ctx,
			s.engine.deps.Runner,
			agents.Request{
				Prompt:  discPrompt,
				Role:    s.roleForPhase("discovery", agents.RoleOrchestrator),
				Mode:    agents.ModeReadOnly,
				WorkDir: firstValue(projectPaths),
				AddDirs: mapValuesSorted(projectPaths),
				Timeout: s.timeoutForPhase("discovery"),
			},
			func(q *contracts.QuestionsReport) error { return q.Validate() },
			agents.JSONRunOptions{
				MaxRepairRetries: cfg.Guardrails.MaxJSONRepairRetries,
				OnEvent:          s.streamForwarder("discovery", ""),
				SchemaHint:       discSkills.PhaseSchemaHint(),
			},
		)
		if err != nil {
			s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("discovery: %w", err))
			return
		}

		discoveryMD = extractMarkdownBeforeJSON(discRes.Output)
		if err := st.WriteArtifact(s.runID, "02-discovery.md", []byte(discoveryMD)); err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("write 02-discovery.md: %w", err))
			return
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "discovery", Artifact: "02-discovery.md"})

		if err := st.WriteJSONArtifact(s.runID, "03-questions.json", questions); err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("write 03-questions.json: %w", err))
			return
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "discovery", Artifact: "03-questions.json"})
	}

	// =========================================================================
	// PHASE 3 — AWAITING_ANSWERS (skipped on fast-path ready_for_spec or resume)
	// =========================================================================
	var answers *contracts.AnswersReport
	if questions.Status == "ready_for_spec" {
		s.emit(Event{Type: EventLog, Phase: "discovery", Message: "Fast-path: ready_for_spec (0 questions), skipping AWAITING_ANSWERS"})
	} else {
		if s.resuming {
			if raw, err := st.ReadArtifact(s.runID, "04-answers.json"); err == nil {
				var a contracts.AnswersReport
				if json.Unmarshal(raw, &a) == nil && a.Validate() == nil {
					answers = &a
					s.emit(Event{Type: EventLog, Phase: "answers", Message: "Resuming: reusing existing 04-answers.json"})
				}
			}
		}
		if answers == nil {
			s.transition(store.StateAwaitingAnswers, "Waiting for human answers")
			s.emit(Event{Type: EventAwaitingHuman, Phase: "answers", Artifact: "03-questions.json", Message: "Answer clarifying questions to proceed to Spec"})

			select {
			case ans := <-s.answersCh:
				answers = ans
			case <-s.ctx.Done():
				s.finish(store.StateCancelled, nil, s.ctx.Err())
				return
			}

			if err := st.WriteJSONArtifact(s.runID, "04-answers.json", answers); err != nil {
				s.finish(store.StateError, nil, fmt.Errorf("write 04-answers.json: %w", err))
				return
			}
			s.emit(Event{Type: EventArtifactWritten, Phase: "answers", Artifact: "04-answers.json"})
		}
	}

	// =========================================================================
	// PHASE 4 — SPEC + AWAITING_SPEC_APPROVAL (Orchestrator, ModeReadOnly)
	// =========================================================================
	var spec *contracts.Spec
	var specMD string
	var humanSpecFeedback string
	reuseLoadedSpec := false

	if s.resuming {
		if raw, err := st.ReadArtifact(s.runID, "05-spec.json"); err == nil {
			var sp contracts.Spec
			if json.Unmarshal(raw, &sp) == nil && sp.Validate() == nil {
				spec = &sp
				if mdBytes, err := st.ReadArtifact(s.runID, "05-spec.md"); err == nil && strings.TrimSpace(string(mdBytes)) != "" {
					specMD = string(mdBytes)
				} else {
					specMD = spec.RenderMarkdown()
				}
				if s.hasExecutionStarted(spec) {
					s.emit(Event{Type: EventLog, Phase: "spec", Message: "Resuming: reusing approved 05-spec.json / 05-spec.md"})
					goto ExecutePhase
				}
				reuseLoadedSpec = true
				s.emit(Event{Type: EventLog, Phase: "spec", Message: "Resuming: reusing existing 05-spec.md for human approval"})
			}
		}
	}

	for {
		if !reuseLoadedSpec {
			s.transition(store.StateSpec, "Generating canonical specification (read-only)")
			specSkills, err := composer.Compose(skills.ComposeOptions{
				Stacks:     projectStacks,
				ProjectIDs: projects,
				Phase:      "spec",
			})
			if err != nil {
				s.finish(store.StateError, nil, fmt.Errorf("compose spec skills: %w", err))
				return
			}

			specPrompt := buildSpecPrompt(specSkills.Render(), s.runID, contextMD, discoveryMD, questions, answers, humanSpecFeedback)
			spec, _, err = agents.RunJSON(
				s.ctx,
				s.engine.deps.Runner,
				agents.Request{
					Prompt:  specPrompt,
					Role:    s.roleForPhase("spec", agents.RoleOrchestrator),
					Mode:    agents.ModeReadOnly,
					WorkDir: firstValue(projectPaths),
					AddDirs: mapValuesSorted(projectPaths),
					Timeout: s.timeoutForPhase("spec"),
				},
				func(sp *contracts.Spec) error { return sp.Validate() },
				agents.JSONRunOptions{
					MaxRepairRetries: cfg.Guardrails.MaxJSONRepairRetries,
					OnEvent:          s.streamForwarder("spec", ""),
					SchemaHint:       specSkills.PhaseSchemaHint(),
				},
			)
			if err != nil {
				s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("spec: %w", err))
				return
			}

			specMD = spec.RenderMarkdown()
			if err := st.WriteJSONArtifact(s.runID, "05-spec.json", spec); err != nil {
				s.finish(store.StateError, nil, fmt.Errorf("write 05-spec.json: %w", err))
				return
			}
			s.emit(Event{Type: EventArtifactWritten, Phase: "spec", Artifact: "05-spec.json"})

			if err := st.WriteArtifact(s.runID, "05-spec.md", []byte(specMD)); err != nil {
				s.finish(store.StateError, nil, fmt.Errorf("write 05-spec.md: %w", err))
				return
			}
			s.emit(Event{Type: EventArtifactWritten, Phase: "spec", Artifact: "05-spec.md"})
		}
		reuseLoadedSpec = false

		s.transition(store.StateAwaitingSpecApproval, "Waiting for human spec approval")
		s.emit(Event{Type: EventAwaitingHuman, Phase: "spec", Artifact: "05-spec.md", Message: "Approve, revise, or cancel 05-spec.md"})

		var dec SpecDecision
		select {
		case dec = <-s.specDecisionCh:
		case <-s.ctx.Done():
			s.finish(store.StateCancelled, nil, s.ctx.Err())
			return
		}

		switch dec.normalizedAction() {
		case "approve":
			goto ExecutePhase
		case "revise":
			humanSpecFeedback = strings.TrimSpace(dec.Feedback)
			continue
		default:
			s.finish(store.StateCancelled, nil, nil)
			return
		}
	}

ExecutePhase:
	// =========================================================================
	// PHASE 5 & 6 — EXECUTE -> GATE 1 -> BLIND CRITIC (Circuit Breaker: max_fix_passes <= 1)
	// =========================================================================
	execOrder := spec.ExecutionOrder
	if len(execOrder) == 0 {
		for _, cp := range spec.ChangePlan {
			execOrder = append(execOrder, cp.Project)
		}
	}

	workDirs, err := s.prepareWorktrees(execOrder)
	if err != nil {
		s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("prepare worktrees: %w", err))
		return
	}

	maxFixPasses := cfg.Guardrails.MaxFixPasses
	if maxFixPasses > 1 {
		maxFixPasses = 1 // Hard invariant: zero open autonomous loops.
	}

	var (
		execLogBuf          strings.Builder
		lastGate1           *contracts.Gate1Report
		lastReview          *contracts.ReviewReport
		consolidation       *contracts.ConsolidationReport
		fixPassCount        int
		skipExecuteAndGates bool
	)

	if s.resuming {
		// Load any already-valid Gate 1 / Review / Consolidation artifacts so we skip completed phases.
		if raw, err := st.ReadArtifact(s.runID, "06-gate1.json"); err == nil {
			var g1 contracts.Gate1Report
			if json.Unmarshal(raw, &g1) == nil {
				lastGate1 = &g1
			}
		}
		if raw, err := st.ReadArtifact(s.runID, "07-review.json"); err == nil {
			var rv contracts.ReviewReport
			if json.Unmarshal(raw, &rv) == nil {
				lastReview = &rv
			}
		}
		if raw, err := st.ReadArtifact(s.runID, "08-consolidation.json"); err == nil {
			var cr contracts.ConsolidationReport
			if json.Unmarshal(raw, &cr) == nil && cr.Validate() == nil {
				consolidation = &cr
				skipExecuteAndGates = true
				s.emit(Event{Type: EventLog, Phase: "consolidate", Message: "Resuming: reusing existing 08-consolidation.json — jumping to Delivery approval"})
			}
		}
		if !skipExecuteAndGates && lastGate1 != nil && lastGate1.Passed && lastReview != nil && lastReview.Verdict == "approve" {
			skipExecuteAndGates = true
			s.emit(Event{Type: EventLog, Phase: "critic", Message: "Resuming: Gate 1 and Blind Critic already approved — jumping to Consolidate"})
		}
		if !skipExecuteAndGates {
			if prevExec, err := st.ReadArtifact(s.runID, "06-execution.log"); err == nil && len(prevExec) > 0 {
				execLogBuf.Write(prevExec)
				if !strings.HasSuffix(string(prevExec), "\n") {
					execLogBuf.WriteByte('\n')
				}
			}
		}
	}

	for pass := 1; !skipExecuteAndGates; pass++ {
		if pass == 1 {
			if s.resuming {
				s.transition(store.StateExecute, "Resuming ChangePlan execution in isolated worktrees (Pass 1)")
			} else {
				s.transition(store.StateExecute, "Executing ChangePlan in isolated worktrees (Pass 1)")
			}
		} else {
			s.transition(store.StateExecute, fmt.Sprintf("Executing FIX_PASS %d/%d", fixPassCount, maxFixPasses))
		}

		for _, projID := range execOrder {
			plan, hasPlan := findChangePlan(spec, projID)
			if !hasPlan {
				continue
			}
			workDir := workDirs[projID]
			projCfg := s.engine.deps.ProjectsFile.Projects[projID]

			execSkills, err := composer.Compose(skills.ComposeOptions{
				Stacks:            nonEmptySlice(projCfg.Stack),
				ProjectIDs:        []string{projID},
				ProjectSkillPaths: projCfg.Skills,
				Phase:             "execute",
			})
			if err != nil {
				s.finish(store.StateError, nil, fmt.Errorf("compose execute skills for @%s: %w", projID, err))
				return
			}

			isResumeDirty := false
			if s.resuming && pass == 1 {
				if changed, err := gitops.ChangedFiles(s.ctx, workDir); err == nil && len(changed) > 0 {
					isResumeDirty = true
				}
			}

			execPrompt := buildExecutePrompt(execSkills.Render(), specMD, plan, pass > 1, isResumeDirty, lastGate1, lastReview)
			evCh, resCh := s.engine.deps.Runner.Run(s.ctx, agents.Request{
				Prompt:  execPrompt,
				Role:    s.roleForPhase("execute", agents.RoleExecutor),
				Mode:    agents.ModeExecute,
				WorkDir: workDir,
				Timeout: s.timeoutForPhase("execute"),
			})

			fmt.Fprintf(&execLogBuf, "=== EXECUTE PASS %d | @%s ===\n", pass, projID)
			forward := s.streamForwarder("execute", projID)
			for ev := range evCh {
				forward(ev)
				switch ev.Type {
				case agents.EventText:
					if ev.Text != "" {
						execLogBuf.WriteString(ev.Text)
					}
				case agents.EventTool:
					if ev.Text != "" {
						fmt.Fprintf(&execLogBuf, "\n[tool] %s\n", ev.Text)
					}
				case agents.EventStderr:
					if ev.Text != "" {
						fmt.Fprintf(&execLogBuf, "\n[stderr] %s\n", ev.Text)
					}
				}
			}
			if execLogBuf.Len() > 0 && !strings.HasSuffix(execLogBuf.String(), "\n") {
				execLogBuf.WriteByte('\n')
			}
			res := <-resCh
			if res.Output != "" && !strings.Contains(execLogBuf.String(), res.Output) {
				execLogBuf.WriteString(res.Output + "\n")
			}
			if res.Err != nil {
				_ = st.WriteArtifact(s.runID, "06-execution.log", []byte(execLogBuf.String()))
				s.finish(s.errorOrCancelledState(res.Err), nil, fmt.Errorf("execute @%s: %w", projID, res.Err))
				return
			}
		}

		if err := st.WriteArtifact(s.runID, "06-execution.log", []byte(execLogBuf.String())); err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("write 06-execution.log: %w", err))
			return
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "execute", Artifact: "06-execution.log"})

		// ----- GATE 1 (Deterministic Go, 0 tokens) -----
		s.transition(store.StateGate1, fmt.Sprintf("Running deterministic Gate 1 checks (Pass %d)", pass))
		gate1, err := s.runGate1(pass, spec, execOrder, workDirs)
		if err != nil {
			s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("gate1: %w", err))
			return
		}
		lastGate1 = gate1
		if err := st.WriteJSONArtifact(s.runID, "06-gate1.json", gate1); err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("write 06-gate1.json: %w", err))
			return
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "gate1", Artifact: "06-gate1.json"})
		s.emit(Event{Type: EventGate1Result, Phase: "gate1", Gate1: gate1})

		if !gate1.Passed {
			if fixPassCount < maxFixPasses {
				fixPassCount++
				s.emit(Event{Type: EventLog, Phase: "gate1", Message: "Gate 1 failed; triggering bounded FIX_PASS (1/1)"})
				continue
			}
			s.transition(store.StateEscalated, "Gate 1 failed after max_fix_passes; escalating to human")
			s.finish(store.StateEscalated, nil, nil)
			return
		}

		// ----- GATE 2 (Blind Critic — Orchestrator, ModeReadOnly) -----
		// ADR-003: Blind Critic receives ONLY 05-spec.md, real git diff, and 06-gate1.json.
		s.transition(store.StateCritic, fmt.Sprintf("Running Blind Critic review (Pass %d)", pass))
		consolidatedDiff, err := collectConsolidatedDiff(s.ctx, execOrder, workDirs)
		if err != nil {
			s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("collect git diff for critic: %w", err))
			return
		}

		criticSkills, err := composer.Compose(skills.ComposeOptions{Phase: "critic"})
		if err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("compose critic skills: %w", err))
			return
		}

		criticPrompt := buildBlindCriticPrompt(criticSkills.Render(), pass, specMD, consolidatedDiff, gate1)
		review, _, err := agents.RunJSON(
			s.ctx,
			s.engine.deps.Runner,
			agents.Request{
				Prompt:  criticPrompt,
				Role:    s.roleForPhase("critic", agents.RoleOrchestrator),
				Mode:    agents.ModeReadOnly,
				WorkDir: firstValue(workDirs),
				Timeout: s.timeoutForPhase("critic"),
			},
			func(r *contracts.ReviewReport) error { return r.Validate() },
			agents.JSONRunOptions{
				MaxRepairRetries: cfg.Guardrails.MaxJSONRepairRetries,
				OnEvent:          s.streamForwarder("critic", ""),
				SchemaHint:       criticSkills.PhaseSchemaHint(),
			},
		)
		if err != nil {
			s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("blind critic: %w", err))
			return
		}
		lastReview = review
		if err := st.WriteJSONArtifact(s.runID, "07-review.json", review); err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("write 07-review.json: %w", err))
			return
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "critic", Artifact: "07-review.json"})
		s.emit(Event{Type: EventReviewResult, Phase: "critic", Review: review})

		if review.Verdict == "approve" {
			break
		}

		if fixPassCount < maxFixPasses {
			fixPassCount++
			s.emit(Event{Type: EventLog, Phase: "critic", Message: "Blind Critic rejected diff; triggering bounded FIX_PASS (1/1)"})
			continue
		}
		s.transition(store.StateEscalated, "Blind Critic rejected after max_fix_passes; escalating to human")
		s.finish(store.StateEscalated, nil, nil)
		return
	}

	// =========================================================================
	// PHASE 7 — CONSOLIDATE (Orchestrator + Budget Guard, max_compaction_passes <= 1)
	// =========================================================================
	if consolidation == nil {
		s.transition(store.StateConsolidate, "Consolidating As-Built spec and living .koda/ memory")
		consolidatedDiff, err := collectConsolidatedDiff(s.ctx, execOrder, workDirs)
		if err != nil {
			s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("collect diff for consolidate: %w", err))
			return
		}
		consSkills, err := composer.Compose(skills.ComposeOptions{Phase: "consolidate"})
		if err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("compose consolidate skills: %w", err))
			return
		}

		consPrompt := buildConsolidatePrompt(consSkills.Render(), s.runID, specMD, answers, consolidatedDiff, lastGate1, lastReview, execOrder, workDirs)
		consolidation, _, err = agents.RunJSON(
			s.ctx,
			s.engine.deps.Runner,
			agents.Request{
				Prompt:  consPrompt,
				Role:    s.roleForPhase("consolidate", agents.RoleOrchestrator),
				Mode:    agents.ModeReadOnly,
				WorkDir: firstValue(workDirs),
				Timeout: s.timeoutForPhase("consolidate"),
			},
			func(c *contracts.ConsolidationReport) error { return c.Validate() },
			agents.JSONRunOptions{
				MaxRepairRetries: cfg.Guardrails.MaxJSONRepairRetries,
				OnEvent:          s.streamForwarder("consolidate", ""),
				SchemaHint:       consSkills.PhaseSchemaHint(),
			},
		)
		if err != nil {
			s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("consolidate: %w", err))
			return
		}

		if err := st.WriteJSONArtifact(s.runID, "08-consolidation.json", consolidation); err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("write 08-consolidation.json: %w", err))
			return
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "consolidate", Artifact: "08-consolidation.json"})
		s.emit(Event{Type: EventConsolidationResult, Phase: "consolidate", Consolidation: consolidation})

		if err := ApplyConsolidation(consolidation, specMD, workDirs); err != nil {
			s.finish(store.StateError, nil, fmt.Errorf("apply consolidation: %w", err))
			return
		}

		// Deterministic Budget Guard (max_compaction_passes <= 1).
		if err := s.runBudgetGuard(consSkills.Render(), execOrder, workDirs); err != nil {
			s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("budget guard compaction: %w", err))
			return
		}
	}

	// =========================================================================
	// PHASE 8 — AWAITING_DELIVERY_APPROVAL -> DELIVERY (Go, 0 tokens) -> DONE
	// =========================================================================
	s.transition(store.StateAwaitingDeliveryApproval, "Waiting for human delivery approval")
	s.emit(Event{Type: EventAwaitingHuman, Phase: "delivery", Artifact: "08-consolidation.json", Message: "Select delivery strategy (commit_push_pr, commit_push, commit_only, discard)"})

	var delDec DeliveryDecision
	select {
	case delDec = <-s.deliveryDecision:
	case <-s.ctx.Done():
		s.finish(store.StateCancelled, nil, s.ctx.Err())
		return
	}

	strategy := strings.TrimSpace(delDec.Strategy)
	if strategy == "" {
		strategy = cfg.Delivery.DefaultStrategy
	}

	s.transition(store.StateDelivery, fmt.Sprintf("Executing deterministic Git/PR delivery (%s)", strategy))
	deliveryReport, err := s.runDelivery(strategy, spec, lastGate1, lastReview, consolidation, execOrder, workDirs)
	if err != nil {
		s.finish(s.errorOrCancelledState(err), nil, fmt.Errorf("delivery: %w", err))
		return
	}

	if err := st.WriteJSONArtifact(s.runID, "09-delivery.json", deliveryReport); err != nil {
		s.finish(store.StateError, nil, fmt.Errorf("write 09-delivery.json: %w", err))
		return
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "delivery", Artifact: "09-delivery.json"})
	s.emit(Event{Type: EventDeliveryResult, Phase: "delivery", Delivery: deliveryReport})

	if strategy == "discard" {
		s.finish(store.StateCancelled, deliveryReport, nil)
		return
	}
	s.finish(store.StateDone, deliveryReport, nil)
}

func (s *RunSession) prepareWorktrees(execOrder []string) (map[string]string, error) {
	cfg := s.engine.deps.Config
	workDirs := make(map[string]string, len(execOrder))

	var baseDir string
	if cfg.Guardrails.UseGitWorktree {
		rawBase := strings.TrimSpace(cfg.Guardrails.WorktreeBaseDir)
		if rawBase == "" {
			rawBase = filepath.Join(s.engine.deps.HomeDir, "worktrees")
		}
		expanded, err := config.ExpandPath(rawBase)
		if err != nil {
			return nil, fmt.Errorf("expand worktree_base_dir: %w", err)
		}
		baseDir = expanded
	}

	for _, projID := range execOrder {
		projCfg, ok := s.engine.deps.ProjectsFile.Projects[projID]
		if !ok {
			return nil, fmt.Errorf("project @%s in execution_order not found in projects.yaml", projID)
		}
		repoDir, err := config.ExpandPath(projCfg.Path)
		if err != nil {
			return nil, fmt.Errorf("expand path for @%s: %w", projID, err)
		}

		if !cfg.Guardrails.UseGitWorktree {
			workDirs[projID] = repoDir
			continue
		}

		wtPath := filepath.Join(baseDir, s.runID, projID)
		if s.resuming && isExistingGitWorktree(wtPath) {
			s.emit(Event{
				Type:    EventLog,
				Phase:   "execute",
				Project: projID,
				Message: fmt.Sprintf("Resuming: reusing existing worktree for @%s (%s)", projID, wtPath),
			})
			workDirs[projID] = wtPath
			s.mu.Lock()
			s.worktrees[projID] = wtPath
			s.mu.Unlock()
			continue
		}
		if s.resuming {
			if _, statErr := os.Stat(wtPath); statErr == nil {
				_ = os.RemoveAll(wtPath)
			}
		}
		if err := gitops.CreateWorktree(s.ctx, repoDir, wtPath, projCfg.DefaultBranch); err != nil {
			return nil, fmt.Errorf("create worktree for @%s: %w", projID, err)
		}
		workDirs[projID] = wtPath
		s.mu.Lock()
		s.worktrees[projID] = wtPath
		s.mu.Unlock()
	}

	return workDirs, nil
}

func isExistingGitWorktree(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func (s *RunSession) hasExecutionStarted(spec *contracts.Spec) bool {
	st := s.engine.deps.Store
	for _, artifact := range []string{"06-execution.log", "06-gate1.json", "07-review.json", "08-consolidation.json"} {
		if _, err := st.ReadArtifact(s.runID, artifact); err == nil {
			return true
		}
	}
	cfg := s.engine.deps.Config
	if cfg.Guardrails.UseGitWorktree && spec != nil {
		rawBase := strings.TrimSpace(cfg.Guardrails.WorktreeBaseDir)
		if rawBase == "" {
			rawBase = filepath.Join(s.engine.deps.HomeDir, "worktrees")
		}
		if baseDir, err := config.ExpandPath(rawBase); err == nil {
			for _, projID := range spec.ExecutionOrder {
				if isExistingGitWorktree(filepath.Join(baseDir, s.runID, projID)) {
					return true
				}
			}
		}
	}
	return false
}

func (s *RunSession) runGate1(pass int, spec *contracts.Spec, execOrder []string, workDirs map[string]string) (*contracts.Gate1Report, error) {
	cfg := s.engine.deps.Config
	report := &contracts.Gate1Report{
		SchemaVersion:   1,
		Pass:            pass,
		Passed:          true,
		ScopeViolations: []contracts.ScopeViolation{},
		ProjectChecks:   []contracts.ProjectCheck{},
	}

	for _, projID := range execOrder {
		plan, hasPlan := findChangePlan(spec, projID)
		if !hasPlan {
			continue
		}
		workDir := workDirs[projID]

		if cfg.Guardrails.EnforceDiffScopeGuard {
			changed, err := gitops.ChangedFiles(s.ctx, workDir)
			if err != nil {
				return nil, fmt.Errorf("changed files for @%s: %w", projID, err)
			}
			violations := gitops.CheckDiffScope(projID, changed, plan.Files, false)
			if len(violations) > 0 {
				report.ScopeViolations = append(report.ScopeViolations, violations...)
				report.Passed = false
			}
		}

		cmds := plan.VerificationCommands
		if len(cmds) == 0 {
			projCfg := s.engine.deps.ProjectsFile.Projects[projID]
			cmds = sortedCheckCommands(projCfg.Checks)
		}

		for _, cmdStr := range cmds {
			trimmed := strings.TrimSpace(cmdStr)
			if trimmed == "" {
				continue
			}
			checkCtx, cancelCheck := context.WithTimeout(s.ctx, cfg.Guardrails.CheckTimeout())
			res := s.engine.deps.CheckRunner.RunCheck(checkCtx, workDir, trimmed)
			cancelCheck()
			report.ProjectChecks = append(report.ProjectChecks, contracts.ProjectCheck{
				Project:    projID,
				Command:    trimmed,
				ExitCode:   res.ExitCode,
				DurationMs: res.DurationMs,
				OutputTail: res.OutputTail,
			})
			if res.ExitCode != 0 {
				report.Passed = false
			}
		}
	}

	return report, nil
}

func (s *RunSession) runBudgetGuard(consolidateSkills string, execOrder []string, workDirs map[string]string) error {
	cfg := s.engine.deps.Config
	maxPasses := cfg.Guardrails.MaxCompactionPasses
	if maxPasses > 1 {
		maxPasses = 1 // Hard invariant: max 1 compaction pass.
	}

	for _, projID := range execOrder {
		workDir := workDirs[projID]
		violations := CheckMemoryBudgets(projID, workDir, cfg.MemoryBudgets)
		if len(violations) == 0 {
			continue
		}

		if maxPasses <= 0 {
			s.emit(Event{
				Type:    EventLog,
				Phase:   "consolidate",
				Project: projID,
				Message: fmt.Sprintf("Budget Guard: %d file(s) over budget in @%s (compaction disabled)", len(violations), projID),
			})
			continue
		}

		s.emit(Event{
			Type:    EventLog,
			Phase:   "consolidate",
			Project: projID,
			Message: fmt.Sprintf("Budget Guard: COMPACT_REQUIRED for %d file(s) in @%s (1/1)", len(violations), projID),
		})

		compactPrompt := buildCompactionPrompt(consolidateSkills, projID, workDir, violations)
		compacted, _, err := agents.RunJSON(
			s.ctx,
			s.engine.deps.Runner,
			agents.Request{
				Prompt:  compactPrompt,
				Role:    s.roleForPhase("consolidate", agents.RoleOrchestrator),
				Mode:    agents.ModeReadOnly,
				WorkDir: workDir,
				Timeout: s.timeoutForPhase("consolidate"),
			},
			func(c *contracts.CompactionReport) error { return c.Validate() },
			agents.JSONRunOptions{
				MaxRepairRetries: cfg.Guardrails.MaxJSONRepairRetries,
				OnEvent:          s.streamForwarder("consolidate", projID),
			},
		)
		if err != nil {
			return err
		}

		for relPath, content := range compacted.Files {
			clean := filepath.ToSlash(filepath.Clean(relPath))
			full := filepath.Join(workDir, filepath.FromSlash(clean))
			if err := store.WriteFileAtomic(full, []byte(strings.TrimRight(content, "\n")+"\n"), 0o644); err != nil {
				return fmt.Errorf("write compacted %s for @%s: %w", clean, projID, err)
			}
		}

		remaining := CheckMemoryBudgets(projID, workDir, cfg.MemoryBudgets)
		if len(remaining) > 0 {
			s.emit(Event{
				Type:    EventLog,
				Phase:   "consolidate",
				Project: projID,
				Message: fmt.Sprintf("Budget Guard warning: %d file(s) still over budget in @%s after 1 compaction pass (proceeding without loop)", len(remaining), projID),
			})
		}
	}
	return nil
}

func (s *RunSession) runDelivery(
	strategy string,
	spec *contracts.Spec,
	gate1 *contracts.Gate1Report,
	review *contracts.ReviewReport,
	consolidation *contracts.ConsolidationReport,
	execOrder []string,
	workDirs map[string]string,
) (*contracts.DeliveryReport, error) {
	cfg := s.engine.deps.Config
	report := &contracts.DeliveryReport{
		SchemaVersion: 1,
		RunID:         s.runID,
		DeliveredAt:   time.Now().UTC().Format(time.RFC3339),
		Strategy:      strategy,
		Repositories:  make([]contracts.RepoDelivery, 0, len(execOrder)),
	}

	var prTemplate string
	if s.engine.deps.HomeDir != "" {
		if data, err := os.ReadFile(filepath.Join(s.engine.deps.HomeDir, "repo-koda", "PR_TEMPLATE.md")); err == nil {
			prTemplate = string(data)
		}
	}

	branchName := gitops.BranchName(spec.CommitType, cfg.Delivery.BranchPrefix, spec.BranchSlug)
	gate1Summary := summarizeGate1(gate1)
	gate2Summary := summarizeReview(review)

	var relatedPRs []gitops.RelatedPR

	for _, projID := range execOrder {
		projCfg := s.engine.deps.ProjectsFile.Projects[projID]
		repoDir, err := config.ExpandPath(projCfg.Path)
		if err != nil {
			return nil, fmt.Errorf("expand repo path for @%s: %w", projID, err)
		}
		plan, _ := findChangePlan(spec, projID)
		ab := findAsBuiltSpec(consolidation, projID)

		prBody, err := gitops.RenderPRBody(prTemplate, gitops.PRTemplateData{
			RunID:        s.runID,
			Project:      projID,
			Objective:    spec.Objective,
			Files:        plan.Files,
			Deviations:   ab.DeviationsFromPlan,
			Gate1Summary: gate1Summary,
			Gate2Summary: gate2Summary,
			RelatedPRs:   relatedPRs,
			Followups:    ab.KnownFollowups,
		})
		if err != nil {
			return nil, fmt.Errorf("render PR body for @%s: %w", projID, err)
		}

		wtDir := ""
		if cfg.Guardrails.UseGitWorktree {
			wtDir = workDirs[projID]
		}

		codeCommitMsg := fmt.Sprintf("%s(%s): %s", spec.CommitType, projID, spec.Title)
		memCommitMsg := fmt.Sprintf("docs(koda): update memory and as-built spec (%s)", s.runID)

		repoDel, err := gitops.Deliver(s.ctx, gitops.DeliverRequest{
			RepoDir:                  repoDir,
			WorktreeDir:              wtDir,
			Project:                  projID,
			BaseBranch:               projCfg.DefaultBranch,
			BranchName:               branchName,
			Strategy:                 strategy,
			SplitMemoryCommit:        cfg.Delivery.SplitMemoryCommit,
			CodeCommitMessage:        codeCommitMsg,
			MemoryCommitMessage:      memCommitMsg,
			PRProvider:               cfg.Delivery.PRProvider,
			PRTitle:                  fmt.Sprintf("%s: %s", spec.CommitType, spec.Title),
			PRBody:                   prBody,
			PRDraft:                  cfg.Delivery.PRDraft,
			CleanupWorktreeOnSuccess: cfg.Delivery.CleanupWorktreeOnSuccess,
			GHBinary:                 s.engine.deps.GHBinary,
			PushFunc:                 s.engine.deps.PushFunc,
		})
		if err != nil {
			return nil, fmt.Errorf("deliver @%s: %w", projID, err)
		}

		if repoDel.PRURL != "" {
			relatedPRs = append(relatedPRs, gitops.RelatedPR{Project: projID, URL: repoDel.PRURL})
		}
		report.Repositories = append(report.Repositories, repoDel)
	}

	return report, nil
}

func (s *RunSession) resolveProjectMetadata(projects []string) (map[string]string, []string, error) {
	paths := make(map[string]string, len(projects))
	stacks := make([]string, 0, len(projects))
	for _, id := range projects {
		proj, ok := s.engine.deps.ProjectsFile.Projects[id]
		if !ok {
			return nil, nil, fmt.Errorf("project @%s not found in projects.yaml", id)
		}
		expanded, err := config.ExpandPath(proj.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("expand path for @%s: %w", id, err)
		}
		paths[id] = expanded
		if proj.Stack != "" {
			stacks = append(stacks, proj.Stack)
		}
	}
	return paths, stacks, nil
}

func (s *RunSession) roleForPhase(phase string, fallback agents.Role) agents.Role {
	if role, ok := s.engine.deps.Config.PhaseRouting[phase]; ok {
		switch role {
		case "orchestrator":
			return agents.RoleOrchestrator
		case "executor":
			return agents.RoleExecutor
		}
	}
	return fallback
}

func (s *RunSession) timeoutForPhase(phase string) time.Duration {
	if secs, ok := s.engine.deps.Config.Guardrails.PhaseTimeoutSeconds[phase]; ok && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	return 180 * time.Second
}

func (s *RunSession) streamForwarder(phase, project string) func(agents.StreamEvent) {
	return func(ev agents.StreamEvent) {
		evCopy := ev
		s.emit(Event{
			Type:    EventAgentStream,
			Phase:   phase,
			Project: project,
			Stream:  &evCopy,
			Message: ev.Text,
		})
	}
}

func (s *RunSession) errorOrCancelledState(err error) store.RunState {
	if errors.Is(err, context.Canceled) || s.ctx.Err() != nil {
		return store.StateCancelled
	}
	return store.StateError
}

func buildDiscoveryPrompt(skillsMD, runID, contextMD string) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	fmt.Fprintf(&b, "\n\n---\n\n# RUN ID: `%s`\n\n# 01-context.md\n\n", runID)
	b.WriteString(contextMD)
	fmt.Fprintf(&b, "\n\nRespond with concise technical discovery notes in Markdown followed by the Contract B JSON (with \"run_id\": %q) wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>.\n", runID)
	return b.String()
}

func buildSpecPrompt(skillsMD, runID, contextMD, discoveryMD string, questions *contracts.QuestionsReport, answers *contracts.AnswersReport, feedback string) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	fmt.Fprintf(&b, "\n\n---\n\n# RUN ID: `%s`\n\n# 01-context.md\n\n", runID)
	b.WriteString(contextMD)
	b.WriteString("\n\n---\n\n# 02-discovery.md\n\n")
	b.WriteString(discoveryMD)
	if questions != nil {
		if qJSON, err := json.MarshalIndent(questions, "", "  "); err == nil {
			b.WriteString("\n\n---\n\n# 03-questions.json\n```json\n")
			b.Write(qJSON)
			b.WriteString("\n```\n")
		}
	}
	if answers != nil {
		if aJSON, err := json.MarshalIndent(answers, "", "  "); err == nil {
			b.WriteString("\n\n---\n\n# 04-answers.json\n```json\n")
			b.Write(aJSON)
			b.WriteString("\n```\n")
		}
	}
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\n\n---\n\n# HUMAN REVISION FEEDBACK\n\n")
		b.WriteString(feedback)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\nReturn ONLY the Contract C JSON (05-spec.json, with \"run_id\": %q) wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>.\n", runID)
	return b.String()
}

func buildExecutePrompt(skillsMD, specMD string, plan contracts.ProjectChangePlan, isFixPass bool, isResumeDirty bool, gate1 *contracts.Gate1Report, review *contracts.ReviewReport) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	b.WriteString("\n\n---\n\n# 05-spec.md\n\n")
	b.WriteString(specMD)
	fmt.Fprintf(&b, "\n\n---\n\n# TARGET PROJECT: `@%s`\n\nAllowed files in ChangePlan:\n", plan.Project)
	for _, f := range plan.Files {
		fmt.Fprintf(&b, "- `%s` `%s` — %s\n", f.Action, f.Path, f.Intent)
	}
	if isResumeDirty && !isFixPass {
		b.WriteString("\n\n---\n\n# MODE: RESUME\nThis worktree already contains partial or completed changes from an earlier interrupted execution pass. Inspect `git status` and existing files first, preserve valid completed work, finish any remaining ChangePlan items, and run all verification commands.\n")
	}
	if isFixPass {
		b.WriteString("\n\n---\n\n# MODE: FIX_PASS (1/1)\nFix ONLY the Gate 1 failures and Blind Critic blocker/major defects below:\n")
		if gate1 != nil && !gate1.Passed {
			if gJSON, err := json.MarshalIndent(gate1, "", "  "); err == nil {
				b.WriteString("\n## 06-gate1.json\n```json\n")
				b.Write(gJSON)
				b.WriteString("\n```\n")
			}
		}
		if review != nil && review.Verdict == "reject" {
			if rJSON, err := json.MarshalIndent(review, "", "  "); err == nil {
				b.WriteString("\n## 07-review.json\n```json\n")
				b.Write(rJSON)
				b.WriteString("\n```\n")
			}
		}
	}
	return b.String()
}

// buildBlindCriticPrompt strictly enforces ADR-003: ONLY critic skill, 05-spec.md, git diff, and 06-gate1.json.
func buildBlindCriticPrompt(criticSkills string, pass int, specMD, consolidatedDiff string, gate1 *contracts.Gate1Report) string {
	var b strings.Builder
	b.WriteString(criticSkills)
	fmt.Fprintf(&b, "\n\n---\n\n# REVIEW PASS: %d\n\n# 05-spec.md\n\n", pass)
	b.WriteString(specMD)
	b.WriteString("\n\n---\n\n# REAL GIT DIFF\n```diff\n")
	b.WriteString(consolidatedDiff)
	b.WriteString("\n```\n")
	if gate1 != nil {
		if gJSON, err := json.MarshalIndent(gate1, "", "  "); err == nil {
			b.WriteString("\n---\n\n# 06-gate1.json\n```json\n")
			b.Write(gJSON)
			b.WriteString("\n```\n")
		}
	}
	fmt.Fprintf(&b, "\nReturn ONLY the Contract D JSON (07-review.json, with \"pass\": %d) wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>.\n", pass)
	return b.String()
}

func buildConsolidatePrompt(
	skillsMD, runID, specMD string,
	answers *contracts.AnswersReport,
	consolidatedDiff string,
	gate1 *contracts.Gate1Report,
	review *contracts.ReviewReport,
	execOrder []string,
	workDirs map[string]string,
) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	fmt.Fprintf(&b, "\n\n---\n\n# RUN ID: `%s`\n\n# 05-spec.md\n\n%s\n", runID, specMD)
	if answers != nil {
		if aJSON, err := json.MarshalIndent(answers, "", "  "); err == nil {
			b.WriteString("\n# 04-answers.json\n```json\n")
			b.Write(aJSON)
			b.WriteString("\n```\n")
		}
	}
	b.WriteString("\n# REAL GIT DIFF\n```diff\n")
	b.WriteString(consolidatedDiff)
	b.WriteString("\n```\n")
	if gate1 != nil {
		if gJSON, err := json.MarshalIndent(gate1, "", "  "); err == nil {
			b.WriteString("\n# 06-gate1.json\n```json\n")
			b.Write(gJSON)
			b.WriteString("\n```\n")
		}
	}
	if review != nil {
		if rJSON, err := json.MarshalIndent(review, "", "  "); err == nil {
			b.WriteString("\n# 07-review.json\n```json\n")
			b.Write(rJSON)
			b.WriteString("\n```\n")
		}
	}
	b.WriteString("\n# CURRENT .koda/ MEMORY FILES\n")
	for _, projID := range execOrder {
		workDir := workDirs[projID]
		for _, rel := range []string{".koda/context.md", ".koda/rules.md", ".koda/decisions.md", ".koda/specs/INDEX.md"} {
			if data, err := os.ReadFile(filepath.Join(workDir, filepath.FromSlash(rel))); err == nil {
				fmt.Fprintf(&b, "\n## @%s — `%s`\n%s\n", projID, rel, strings.TrimSpace(string(data)))
			}
		}
	}
	b.WriteString("\nReturn ONLY the Contract E JSON (08-consolidation.json) wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>.\n")
	return b.String()
}

func buildCompactionPrompt(consolidateSkills, project, workDir string, violations []BudgetViolation) string {
	var b strings.Builder
	b.WriteString(consolidateSkills)
	fmt.Fprintf(&b, "\n\n---\n\n# MODE: COMPACT_REQUIRED (`@%s`)\n", project)
	b.WriteString("The following living-memory files exceeded their line budget. Compact them by removing duplicates and obsolete entries until each file is at least 15% below its max line cap.\n\n")
	for _, v := range violations {
		target := int(float64(v.MaxLines) * 0.85)
		fmt.Fprintf(&b, "## `%s` (current: %d lines, cap: %d, target: <= %d)\n", v.File, v.Lines, v.MaxLines, target)
		if data, err := os.ReadFile(filepath.Join(workDir, filepath.FromSlash(v.File))); err == nil {
			b.WriteString("```markdown\n")
			b.Write(data)
			b.WriteString("\n```\n\n")
		}
	}
	b.WriteString("Return ONLY JSON wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>> with schema: {\"schema_version\": 1, \"files\": {\"<relpath>\": \"<compacted markdown>\"}}.\n")
	return b.String()
}

func collectConsolidatedDiff(ctx context.Context, execOrder []string, workDirs map[string]string) (string, error) {
	var b strings.Builder
	for _, projID := range execOrder {
		workDir, ok := workDirs[projID]
		if !ok {
			continue
		}
		diff, err := gitops.Diff(ctx, workDir)
		if err != nil {
			return "", fmt.Errorf("diff @%s: %w", projID, err)
		}
		fmt.Fprintf(&b, "### @%s\n%s\n", projID, diff)
	}
	return b.String(), nil
}

func extractMarkdownBeforeJSON(output string) string {
	idx := strings.Index(output, contracts.JSONStartMarker)
	if idx > 0 {
		return strings.TrimSpace(output[:idx]) + "\n"
	}
	return strings.TrimSpace(output) + "\n"
}

func findChangePlan(spec *contracts.Spec, project string) (contracts.ProjectChangePlan, bool) {
	for _, cp := range spec.ChangePlan {
		if cp.Project == project {
			return cp, true
		}
	}
	return contracts.ProjectChangePlan{}, false
}

func findAsBuiltSpec(report *contracts.ConsolidationReport, project string) contracts.AsBuiltSpec {
	if report == nil {
		return contracts.AsBuiltSpec{}
	}
	for _, ab := range report.AsBuiltSpecs {
		if ab.Project == project {
			return ab
		}
	}
	return contracts.AsBuiltSpec{}
}

func summarizeGate1(g *contracts.Gate1Report) string {
	if g == nil {
		return "N/A"
	}
	status := "PASS"
	if !g.Passed {
		status = "FAIL"
	}
	return fmt.Sprintf("%s (pass %d, %d checks, %d scope violations)", status, g.Pass, len(g.ProjectChecks), len(g.ScopeViolations))
}

func summarizeReview(r *contracts.ReviewReport) string {
	if r == nil {
		return "N/A"
	}
	return fmt.Sprintf("%s (pass %d, %d defect(s))", strings.ToUpper(r.Verdict), r.Pass, len(r.Defects))
}

func sortedCheckCommands(checks map[string]string) []string {
	if len(checks) == 0 {
		return nil
	}
	keys := make([]string, 0, len(checks))
	for k := range checks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, checks[k])
	}
	return out
}

func firstValue(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return ""
	}
	return m[keys[0]]
}

func mapValuesSorted(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return out
}

func nonEmptySlice(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return []string{strings.TrimSpace(s)}
}
