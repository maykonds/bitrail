package orchestrator

import (
	"context"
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

	// sendMu serializes every send on events (FSM goroutine + coalescing timer) and guards
	// pending/eventsClosed, so batching never reorders events.
	sendMu       sync.Mutex
	pending      *pendingStream
	eventsClosed bool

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
	s.sendMu.Lock()
	s.flushPendingLocked()
	s.sendLocked(ev)
	s.sendMu.Unlock()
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

	s.sendMu.Lock()
	s.flushPendingLocked()
	s.eventsClosed = true
	close(s.events)
	s.sendMu.Unlock()
	s.done <- Result{
		RunID:      s.runID,
		FinalState: finalState,
		Worktrees:  wtCopy,
		Delivery:   delivery,
		Err:        err,
	}
	close(s.done)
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

// runGate1 runs the deterministic Gate 1 (Diff Scope Guard + verification checks). Projects
// run concurrently (distinct worktrees, guardrails.gate1_parallelism workers) while the checks
// of one project stay sequential. The report is assembled in execution order, so
// 06-gate1.json is deterministic regardless of completion order. Cancellation reaches every
// check through s.ctx (each check runs in its own process group).
func (s *RunSession) runGate1(pass int, spec *contracts.Spec, execOrder []string, workDirs map[string]string) (*contracts.Gate1Report, error) {
	cfg := s.engine.deps.Config
	report := &contracts.Gate1Report{
		SchemaVersion:   1,
		Pass:            pass,
		Passed:          true,
		ScopeViolations: []contracts.ScopeViolation{},
		ProjectChecks:   []contracts.ProjectCheck{},
	}

	type projectGate struct {
		violations []contracts.ScopeViolation
		checks     []contracts.ProjectCheck
		err        error
	}
	var planned []string
	for _, projID := range execOrder {
		if _, ok := findChangePlan(spec, projID); ok {
			planned = append(planned, projID)
		}
	}
	results := make([]projectGate, len(planned))

	runProject := func(i int) {
		projID := planned[i]
		plan, _ := findChangePlan(spec, projID)
		workDir := workDirs[projID]
		res := &results[i]

		if cfg.Guardrails.EnforceDiffScopeGuard {
			changed, err := gitops.ChangedFiles(s.ctx, workDir)
			if err != nil {
				res.err = fmt.Errorf("changed files for @%s: %w", projID, err)
				return
			}
			res.violations = gitops.CheckDiffScope(projID, changed, plan.Files, false)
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
			out := s.engine.deps.CheckRunner.RunCheck(checkCtx, workDir, trimmed)
			cancelCheck()
			res.checks = append(res.checks, contracts.ProjectCheck{
				Project:    projID,
				Command:    trimmed,
				ExitCode:   out.ExitCode,
				DurationMs: out.DurationMs,
				OutputTail: out.OutputTail,
			})
		}
	}

	workers := cfg.Guardrails.EffectiveGate1Parallelism(len(planned))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				runProject(i)
			}
		}()
	}
	for i := range planned {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	for _, res := range results {
		if res.err != nil {
			return nil, res.err
		}
		if len(res.violations) > 0 {
			report.ScopeViolations = append(report.ScopeViolations, res.violations...)
			report.Passed = false
		}
		for _, c := range res.checks {
			report.ProjectChecks = append(report.ProjectChecks, c)
			if c.ExitCode != 0 {
				report.Passed = false
			}
		}
	}
	return report, nil
}

// runBudgetGuard enforces memory line budgets with at most ONE compaction call for the
// whole run (all projects batched; max_compaction_passes <= 1 in total).
func (s *RunSession) runBudgetGuard(consolidateSkills string, execOrder []string, workDirs map[string]string) error {
	cfg := s.engine.deps.Config
	maxPasses := cfg.Guardrails.MaxCompactionPasses
	if maxPasses > 1 {
		maxPasses = 1 // Hard invariant: max 1 compaction pass.
	}

	var violations []BudgetViolation
	for _, projID := range execOrder {
		projViolations := CheckMemoryBudgets(projID, workDirs[projID], cfg.MemoryBudgets)
		if len(projViolations) == 0 {
			continue
		}
		if maxPasses <= 0 {
			s.emit(Event{
				Type:    EventLog,
				Phase:   "consolidate",
				Project: projID,
				Message: fmt.Sprintf("Budget Guard: %d file(s) over budget in @%s (compaction disabled)", len(projViolations), projID),
			})
			continue
		}
		violations = append(violations, projViolations...)
	}
	if len(violations) == 0 {
		return nil
	}

	s.emit(Event{
		Type:    EventLog,
		Phase:   "consolidate",
		Message: fmt.Sprintf("Budget Guard: COMPACT_REQUIRED for %d file(s) across %d project(s) (1/1)", len(violations), countProjects(violations)),
	})

	compacted, res, err := agents.RunJSON(
		s.ctx,
		s.engine.deps.Runner,
		agents.Request{
			Prompt:  buildCompactionPrompt(consolidateSkills, workDirs, violations),
			Role:    s.roleForPhase("consolidate", agents.RoleOrchestrator),
			Mode:    agents.ModeReadOnly,
			WorkDir: workDirs[violations[0].Project],
			Timeout: s.timeoutForPhase("consolidate"),
		},
		func(c *contracts.CompactionReport) error { return c.Validate() },
		agents.JSONRunOptions{
			MaxRepairRetries: cfg.Guardrails.MaxJSONRepairRetries,
			OnEvent:          s.streamForwarder("consolidate", ""),
			SchemaHint:       compactionSchemaHint,
		},
	)
	s.recordUsage("compaction", res)
	if err != nil {
		return err
	}

	accepted, rejected := resolveCompactionFiles(compacted, violations)
	for _, key := range rejected {
		s.emit(Event{Type: EventLog, Phase: "consolidate", Message: fmt.Sprintf("Budget Guard: rejected compaction target %q (not a violated memory file of this run)", key)})
	}
	for _, f := range accepted {
		full := filepath.Join(workDirs[f.project], filepath.FromSlash(f.rel))
		if err := store.WriteFileAtomic(full, []byte(strings.TrimRight(f.content, "\n")+"\n"), 0o644); err != nil {
			return fmt.Errorf("write compacted %s for @%s: %w", f.rel, f.project, err)
		}
	}

	violatedByProject := violatedFiles(violations)
	for _, projID := range execOrder {
		if _, violated := violatedByProject[projID]; !violated {
			continue
		}
		if remaining := CheckMemoryBudgets(projID, workDirs[projID], cfg.MemoryBudgets); len(remaining) > 0 {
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

const compactionSchemaHint = `{"schema_version": 1, "files": {"@<project>/<relpath>": "<compacted markdown>"}}`

type compactedFile struct {
	project, rel, content string
}

// resolveCompactionFiles keeps only entries targeting a violated memory file of a violated
// project. Bare keys (no "@project/") are accepted only when a single project is involved.
func resolveCompactionFiles(report *contracts.CompactionReport, violations []BudgetViolation) ([]compactedFile, []string) {
	allowed := violatedFiles(violations)
	single := ""
	if len(allowed) == 1 {
		for p := range allowed {
			single = p
		}
	}
	keys := make([]string, 0, len(report.Files))
	for k := range report.Files {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var accepted []compactedFile
	var rejected []string
	for _, key := range keys {
		project, rel, ok := contracts.SplitCompactionKey(key)
		if ok && project == "" {
			project = single
		}
		if !ok || project == "" || !allowed[project][rel] {
			rejected = append(rejected, key)
			continue
		}
		accepted = append(accepted, compactedFile{project: project, rel: rel, content: report.Files[key]})
	}
	return accepted, rejected
}

func violatedFiles(violations []BudgetViolation) map[string]map[string]bool {
	out := make(map[string]map[string]bool)
	for _, v := range violations {
		if out[v.Project] == nil {
			out[v.Project] = make(map[string]bool)
		}
		out[v.Project][v.File] = true
	}
	return out
}

func countProjects(violations []BudgetViolation) int {
	return len(violatedFiles(violations))
}

// deliverRepositories performs the deterministic Git/PR delivery for every project (0 tokens).
func (s *RunSession) deliverRepositories(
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
		if ev.Type == agents.EventText && ev.Text != "" {
			s.emitStreamText(phase, project, ev)
			return
		}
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

// recordUsage accumulates agent telemetry into meta.json (per phase, repair retries
// billed to "repair") and emits EventUsage with the run total.
func (s *RunSession) recordUsage(phase string, res agents.Result) {
	if res.Usage.Calls == 0 {
		return
	}
	primary := toPhaseUsage(res.Usage)
	repair := toPhaseUsage(res.RepairUsage)
	primary.Add(negUsage(repair))

	s.mu.Lock()
	if s.meta.Usage == nil {
		s.meta.Usage = make(map[string]store.PhaseUsage)
	}
	cur := s.meta.Usage[phase]
	cur.Add(primary)
	s.meta.Usage[phase] = cur
	if repair.Calls > 0 {
		r := s.meta.Usage["repair"]
		r.Add(repair)
		s.meta.Usage["repair"] = r
	}
	total := s.meta.TotalUsage()
	metaCopy := *s.meta
	metaCopy.Usage = make(map[string]store.PhaseUsage, len(s.meta.Usage))
	for k, v := range s.meta.Usage {
		metaCopy.Usage[k] = v
	}
	s.mu.Unlock()

	_ = s.engine.deps.Store.SaveMeta(&metaCopy)
	s.emit(Event{
		Type:    EventUsage,
		Phase:   phase,
		Usage:   &total,
		Message: fmt.Sprintf("usage %s: %d tokens, $%.4f (run total: %d tokens, $%.4f)", phase, primary.TotalTokens()+repair.TotalTokens(), primary.CostUSD+repair.CostUSD, total.TotalTokens(), total.CostUSD),
	})
}

func toPhaseUsage(u agents.Usage) store.PhaseUsage {
	return store.PhaseUsage{
		InputTokens:              u.InputTokens,
		OutputTokens:             u.OutputTokens,
		CacheReadInputTokens:     u.CacheReadInputTokens,
		CacheCreationInputTokens: u.CacheCreationInputTokens,
		CostUSD:                  u.CostUSD,
		NumTurns:                 u.NumTurns,
		Calls:                    u.Calls,
	}
}

// negUsage returns -u, used to subtract the repair share from a RunJSON total.
func negUsage(u store.PhaseUsage) store.PhaseUsage {
	return store.PhaseUsage{
		InputTokens:              -u.InputTokens,
		OutputTokens:             -u.OutputTokens,
		CacheReadInputTokens:     -u.CacheReadInputTokens,
		CacheCreationInputTokens: -u.CacheCreationInputTokens,
		CostUSD:                  -u.CostUSD,
		NumTurns:                 -u.NumTurns,
		Calls:                    -u.Calls,
	}
}

func (s *RunSession) errorOrCancelledState(err error) store.RunState {
	if errors.Is(err, context.Canceled) || s.ctx.Err() != nil {
		return store.StateCancelled
	}
	return store.StateError
}

// collectConsolidatedDiff concatenates the per-project diffs under "### @proj" headers.
// opts.MaxTotalBytes is shared across projects (each project gets the remaining budget).
func collectConsolidatedDiff(ctx context.Context, execOrder []string, workDirs map[string]string, opts gitops.DiffOptions) (string, error) {
	var b strings.Builder
	for _, projID := range execOrder {
		workDir, ok := workDirs[projID]
		if !ok {
			continue
		}
		projOpts := opts
		if opts.MaxTotalBytes > 0 {
			projOpts.MaxTotalBytes = opts.MaxTotalBytes - b.Len()
			if projOpts.MaxTotalBytes < 1 {
				projOpts.MaxTotalBytes = 1 // only the --stat header and one-line summaries
			}
		}
		diff, err := gitops.DiffWithOptions(ctx, workDir, projOpts)
		if err != nil {
			return "", fmt.Errorf("diff @%s: %w", projID, err)
		}
		fmt.Fprintf(&b, "### @%s\n%s\n", projID, diff)
	}
	return b.String(), nil
}

// diffOptions builds the LLM-facing diff budget from guardrails.diff_budget / diff_exclude_globs.
func (s *RunSession) diffOptions() gitops.DiffOptions {
	g := s.engine.deps.Config.Guardrails
	maxFile, maxTotal := g.EffectiveDiffBudget()
	return gitops.DiffOptions{MaxFileBytes: maxFile, MaxTotalBytes: maxTotal, ExcludeGlobs: g.EffectiveDiffExcludeGlobs()}
}

// reviewDiff returns the budgeted consolidated diff, reusing the one collected for the
// Critic when no execution happened since (the cache is cleared by every execute pass).
func (s *RunSession) reviewDiff(rs *runState) (string, error) {
	if rs.diffCached {
		return rs.diffCache, nil
	}
	diff, err := collectConsolidatedDiff(s.ctx, rs.execOrder, rs.workDirs, s.diffOptions())
	if err != nil {
		return "", err
	}
	rs.diffCache, rs.diffCached = diff, true
	return diff, nil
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
