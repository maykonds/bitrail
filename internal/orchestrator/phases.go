package orchestrator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"bitrail/internal/agents"
	"bitrail/internal/contracts"
	"bitrail/internal/gitops"
	"bitrail/internal/preflight"
	"bitrail/internal/skills"
	"bitrail/internal/store"
)

// runEnd describes how the FSM terminates; a phase returns nil to continue.
type runEnd struct {
	state    store.RunState
	delivery *contracts.DeliveryReport
	err      error
}

func endWith(state store.RunState, err error) *runEnd {
	return &runEnd{state: state, err: err}
}

// resumePoint holds every valid artifact found on disk for a resumed run. It is computed
// exactly once (resolveResumePoint); each phase decides from it whether to skip.
type resumePoint struct {
	intent    *contracts.IntentIR
	contextMD string
	projects  []string

	questions   *contracts.QuestionsReport
	discoveryMD string
	answers     *contracts.AnswersReport

	spec             *contracts.Spec
	specMD           string
	executionStarted bool

	gate1         *contracts.Gate1Report
	review        *contracts.ReviewReport
	consolidation *contracts.ConsolidationReport
	executionLog  []byte
	scopeExt      []contracts.ScopeExtension // 07-scope-extensions.json
}

// runState is the data handed from phase to phase within one run.
type runState struct {
	composer *skills.Composer
	resume   *resumePoint // nil for fresh runs

	profile          string
	intentMode       string
	intent           *contracts.IntentIR
	policy           EffectivePolicy
	promotedFromFast bool
	changedByProj    map[string][]gitops.ChangedFile

	contextMD    string
	projects     []string
	projectPaths map[string]string

	questions   *contracts.QuestionsReport
	discoveryMD string
	answers     *contracts.AnswersReport

	// priorFailures are the failures persisted by the previous attempt of a resumed run
	// (failed 06-gate1.json or rejected 07-review.json); nil on fresh runs.
	priorFailures *fixPlan

	spec            *contracts.Spec
	specMD          string
	reuseLoadedSpec bool
	skipToExecute   bool

	execOrder []string
	workDirs  map[string]string

	execLog             strings.Builder
	gate1               *contracts.Gate1Report
	review              *contracts.ReviewReport
	consolidation       *contracts.ConsolidationReport
	skipExecuteAndGates bool
	// fix is the per-project failure attribution driving the next FIX_PASS (nil on pass 1).
	fix *fixPlan
	// scopeExt are the out-of-plan files unlocked by Blind Critic defects (cumulative).
	scopeExt []contracts.ScopeExtension
	// diffCache holds the budgeted diff collected for the Critic; valid until the next execute pass.
	diffCache  string
	diffCached bool
}

func (s *RunSession) runLoop() {
	profile, err := store.NormalizeProfile(s.meta.Profile)
	if err != nil {
		s.finish(store.StateError, nil, err)
		return
	}
	intentMode, err := store.NormalizeIntentMode(s.meta.IntentMode)
	if err != nil {
		s.finish(store.StateError, nil, err)
		return
	}
	rs := &runState{
		composer:   skills.New(s.engine.deps.SkillsDir),
		profile:    profile,
		intentMode: intentMode,
	}
	if s.resuming {
		rs.resume = s.resolveResumePoint()
	}

	// Follow-up runs (M23): delta preflight + triage replace Discovery/Spec; Intent is skipped
	// (the operator feedback is triaged against the delivered code, not compiled as a demand).
	if s.meta.IsFollowup() {
		if rs.profile == store.ProfileInspect {
			s.finish(store.StateError, nil, fmt.Errorf("profile inspect is not valid for follow-ups"))
			return
		}
		for _, phase := range []func(*runState) *runEnd{
			s.runFollowupPreflight,
			s.runTriage,
			s.runExecuteAndGates,
			s.runConsolidate,
			s.runDelivery,
		} {
			if end := phase(rs); end != nil {
				s.finish(end.state, end.delivery, end.err)
				return
			}
		}
		s.finish(store.StateError, nil, fmt.Errorf("internal: follow-up FSM ended without a terminal state"))
		return
	}

	// Stage 1: deterministic Preflight (0 tokens) + Intent Normalization / Policy Resolution.
	for _, prep := range []func(*runState) *runEnd{s.runPreflight, s.runIntentNormalization} {
		if end := prep(rs); end != nil {
			s.finish(end.state, end.delivery, end.err)
			return
		}
	}

	// Stage 2: dispatch remaining phases according to the effective policy resolved in Go.
	var phases []func(*runState) *runEnd
	if s.meta.PlanOnly && rs.profile != store.ProfileInspect {
		if rs.profile == store.ProfileFast {
			rs.profile = store.ProfileStandard
			s.emit(Event{Type: EventLog, Phase: "intent", Message: "Plan-only: promoting fast to standard to generate a formal Spec"})
		}
		phases = []func(*runState) *runEnd{
			s.runDiscovery,
			s.awaitAnswers,
			s.runDiscoveryRound2,
			s.runSpecLoop,
		}
	} else {
		switch rs.profile {
		case store.ProfileInspect:
			phases = []func(*runState) *runEnd{
				s.runInspect,
			}
		case store.ProfileFast:
			phases = []func(*runState) *runEnd{
				s.runFastSpec,
				s.runExecuteAndGates,
				s.runConsolidate,
				s.runDelivery,
			}
		default:
			phases = []func(*runState) *runEnd{
				s.runDiscovery,
				s.awaitAnswers,
				s.runDiscoveryRound2,
				s.runSpecLoop,
				s.runExecuteAndGates,
				s.runConsolidate,
				s.runDelivery,
			}
		}
	}
	for _, phase := range phases {
		if end := phase(rs); end != nil {
			s.finish(end.state, end.delivery, end.err)
			return
		}
	}
	if s.meta.PlanOnly && rs.profile != store.ProfileInspect {
		s.finish(store.StateDone, nil, nil)
		return
	}
	s.finish(store.StateError, nil, fmt.Errorf("internal: FSM ended without a terminal state"))
}

// runIntentNormalization produces 00-intent.json (deterministic DIRECT with 0 tokens by default,
// or semantic COMPILE/DEEP when requested) and resolves 00-policy.json deterministically in Go.
func (s *RunSession) runIntentNormalization(rs *runState) *runEnd {
	st := s.engine.deps.Store
	if rs.resume != nil && rs.resume.intent != nil {
		rs.intent = rs.resume.intent
		s.emit(Event{Type: EventLog, Phase: "intent", Message: "Resuming: reusing existing 00-intent.json"})
	}

	if rs.intent == nil {
		if rs.intentMode == contracts.IntentModeDirect {
			rs.intent = NormalizeIntentDirect(s.meta.Prompt, rs.projects, s.meta.Profile)
		} else {
			skillMD := readEmbeddedIntentSkill()
			if composed, err := rs.composer.ComposeExplicit("intent/intent-compiler.md"); err == nil && len(composed.Entries) > 0 {
				skillMD = composed.Render()
			}
			intentPrompt := buildIntentIRPrompt(skillMD, rs.intentMode, s.meta.Prompt, rs.contextMD)
			if end := s.checkPreInvocationBudget("intent", len(intentPrompt)); end != nil {
				return end
			}
			rt := s.resolvePhaseRoute("intent", agents.RoleOrchestrator)
			ir, irRes, err := agents.RunJSON(
				s.ctx,
				rt.runner,
				agents.Request{
					Prompt:        intentPrompt,
					Role:          rt.role,
					Mode:          agents.ModeReadOnly,
					ModelOverride: rt.modelOverride,
					Effort:        rt.effort,
					Ephemeral:     true,
					JSONSchema:    s.nativeSchema(contracts.IntentIRJSONSchema),
					WorkDir:       firstValue(rs.projectPaths),
					AddDirs:       mapValuesSorted(rs.projectPaths),
					Timeout:       rt.timeout,
					MaxBudgetUSD:  s.remainingCostBudgetUSD(),
				},
				func(x *contracts.IntentIR) error { return x.Validate() },
				agents.JSONRunOptions{
					MaxRepairRetries: s.engine.deps.Config.Guardrails.MaxJSONRepairRetries,
					OnEvent:          s.streamForwarder("intent", ""),
				},
			)
			s.recordUsageRouted("intent", "", rt, irRes)
			if err != nil {
				return endWith(s.errorOrCancelledState(err), fmt.Errorf("intent compilation: %w", err))
			}
			// Hard invariant: Preserve Intent — OriginalRequest is never alterable by the LLM.
			ir.OriginalRequest = strings.TrimSpace(s.meta.Prompt)
			ir.CompilationMode = rs.intentMode
			rs.intent = ir
		}

		if err := st.WriteJSONArtifact(s.runID, "00-intent.json", rs.intent); err != nil {
			return endWith(store.StateError, fmt.Errorf("write 00-intent.json: %w", err))
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "intent", Artifact: "00-intent.json"})
	}

	rs.policy = ResolveEffectivePolicyWithOptions(s.meta.Profile, rs.intent, rs.projects, s.engine.deps.ProjectsFile, s.meta.AllowLegacyFast)
	rs.profile = rs.policy.EffectiveProfile
	if rs.policy.LegacyMode {
		s.emit(Event{Type: EventLog, Phase: "intent", Message: "Policy Engine: legacy policy active for @" + strings.Join(rs.policy.LegacyProjects, ", @")})
	}
	if rs.policy.AllowLegacyFast {
		s.emit(Event{Type: EventLog, Phase: "intent", Message: fmt.Sprintf("Policy Engine: --allow-legacy-fast active (strict cap: %d changed files before Blind Critic promotion)", LegacyFastMaxChangedFiles)})
	}
	if rs.policy.Promoted {
		s.emit(Event{Type: EventLog, Phase: "intent", Message: "Policy Engine: " + rs.policy.PromotionReason})
	}
	if rs.policy.DowngradeBlocked {
		s.emit(Event{Type: EventLog, Phase: "intent", Message: "Policy Engine: " + rs.policy.DowngradeReason})
	}
	if err := st.WriteJSONArtifact(s.runID, "00-policy.json", rs.policy); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 00-policy.json: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "intent", Artifact: "00-policy.json"})
	return nil
}

// runInspect — INSPECT profile: single-shot read-only query/audit -> 02-report.md -> DONE.
func (s *RunSession) runInspect(rs *runState) *runEnd {
	st := s.engine.deps.Store
	s.transition(store.StateInspect, "Running read-only inspection (INSPECT profile)")

	inspectPrompt := buildInspectPrompt("", s.runID, rs.contextMD, inspectReadOnlyCommands)
	if end := s.checkPreInvocationBudget("inspect", len(inspectPrompt)); end != nil {
		return end
	}

	rt := s.resolvePhaseRoute("inspect", agents.RoleOrchestrator)
	beforeSnap := s.snapshotWorktrees(rs.projects, rs.projectPaths)
	evCh, resCh := rt.runner.Run(s.ctx, agents.Request{
		Prompt:          inspectPrompt,
		Role:            rt.role,
		Mode:            agents.ModeReadOnly,
		AllowedCommands: inspectReadOnlyCommands,
		ModelOverride:   rt.modelOverride,
		Effort:          rt.effort,
		Ephemeral:       true,
		WorkDir:         firstValue(rs.projectPaths),
		AddDirs:         mapValuesSorted(rs.projectPaths),
		Timeout:         rt.timeout,
		MaxBudgetUSD:    s.remainingCostBudgetUSD(),
	})
	forward := s.streamForwarder("inspect", "")
	// Agent-reported errors (e.g. agy result.status=ERROR) arrive as stdout stream
	// events, not in res.Stderr; collect them so an empty report fails loudly.
	var agentErrs []string
	for ev := range evCh {
		if ev.Type == agents.EventStderr && strings.TrimSpace(ev.Text) != "" {
			agentErrs = append(agentErrs, strings.TrimSpace(ev.Text))
		}
		forward(ev)
	}
	res := <-resCh
	s.recordUsageRouted("inspect", "", rt, res)
	if res.Err != nil {
		return endWith(s.errorOrCancelledState(res.Err), fmt.Errorf("inspect: %w", res.Err))
	}
	if mutated := s.detectWorktreeMutation(rs.projects, rs.projectPaths, beforeSnap); mutated != "" {
		return endWith(store.StateError, fmt.Errorf("read-only violation: inspect modified repository @%s", mutated))
	}

	report := strings.TrimSpace(res.Output)
	if report == "" {
		reason := "no stderr"
		if len(agentErrs) > 0 {
			reason = strings.Join(agentErrs, "; ")
		}
		return endWith(store.StateError, fmt.Errorf("inspect: agent produced empty report (exit %d): %s", res.ExitCode, reason))
	}
	report += "\n"
	if err := st.WriteArtifact(s.runID, "02-report.md", []byte(report)); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 02-report.md: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "inspect", Artifact: "02-report.md"})
	return &runEnd{state: store.StateDone}
}

// runFastSpec — FAST profile: synthesizes a minimal Contract C Spec deterministically in Go (0 tokens).
func (s *RunSession) runFastSpec(rs *runState) *runEnd {
	st := s.engine.deps.Store
	if rp := rs.resume; rp != nil && rp.spec != nil {
		rs.spec, rs.specMD = rp.spec, rp.specMD
		s.emit(Event{Type: EventLog, Phase: "spec", Message: "Resuming FAST: reusing existing 05-spec.json / 05-spec.md"})
		return nil
	}
	rs.spec = buildFastSpec(s.runID, s.meta.Prompt, rs.projects, s.engine.deps.ProjectsFile)
	rs.specMD = rs.spec.RenderMarkdown()
	if err := st.WriteJSONArtifact(s.runID, "05-spec.json", rs.spec); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 05-spec.json: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "spec", Artifact: "05-spec.json"})
	if err := st.WriteArtifact(s.runID, "05-spec.md", []byte(rs.specMD)); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 05-spec.md: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "spec", Artifact: "05-spec.md"})
	s.emit(Event{Type: EventLog, Phase: "spec", Message: "FAST profile: synthesized minimal spec in Go (0 tokens), skipping Discovery/Spec/Approval"})
	return nil
}

// resolveResumePoint loads every valid persisted artifact once, without side effects.
func (s *RunSession) resolveResumePoint() *resumePoint {
	st := s.engine.deps.Store
	rp := &resumePoint{}

	if raw, err := st.ReadArtifact(s.runID, "00-intent.json"); err == nil {
		var ir contracts.IntentIR
		if json.Unmarshal(raw, &ir) == nil && ir.Validate() == nil {
			rp.intent = &ir
		}
	}
	if raw, err := st.ReadArtifact(s.runID, "01-context.md"); err == nil && strings.TrimSpace(string(raw)) != "" {
		rp.contextMD = string(raw)
		rp.projects = append([]string(nil), s.meta.Projects...)
		if len(rp.projects) == 0 {
			rp.projects = preflight.ParseProjectMentions(s.meta.Prompt)
		}
	}
	if raw, err := st.ReadArtifact(s.runID, "03-questions.json"); err == nil {
		var q contracts.QuestionsReport
		if json.Unmarshal(raw, &q) == nil && q.Validate() == nil {
			rp.questions = &q
			if dm, err := st.ReadArtifact(s.runID, "02-discovery.md"); err == nil {
				rp.discoveryMD = string(dm)
			}
		}
	}
	if raw, err := st.ReadArtifact(s.runID, "04-answers.json"); err == nil {
		var a contracts.AnswersReport
		if json.Unmarshal(raw, &a) == nil && a.Validate() == nil {
			rp.answers = &a
		}
	}
	if raw, err := st.ReadArtifact(s.runID, "05-spec.json"); err == nil {
		var sp contracts.Spec
		if json.Unmarshal(raw, &sp) == nil && sp.Validate() == nil {
			rp.spec = &sp
			if mdBytes, err := st.ReadArtifact(s.runID, "05-spec.md"); err == nil && strings.TrimSpace(string(mdBytes)) != "" {
				rp.specMD = string(mdBytes)
			} else {
				rp.specMD = sp.RenderMarkdown()
			}
			rp.executionStarted = s.hasExecutionStarted(&sp)
		}
	}
	if raw, err := st.ReadArtifact(s.runID, "06-gate1.json"); err == nil {
		var g1 contracts.Gate1Report
		if json.Unmarshal(raw, &g1) == nil {
			rp.gate1 = &g1
		}
	}
	if raw, err := st.ReadArtifact(s.runID, "07-review.json"); err == nil {
		var rv contracts.ReviewReport
		if json.Unmarshal(raw, &rv) == nil {
			rp.review = &rv
		}
	}
	if raw, err := st.ReadArtifact(s.runID, "08-consolidation.json"); err == nil {
		var cr contracts.ConsolidationReport
		if json.Unmarshal(raw, &cr) == nil && cr.Validate() == nil {
			rp.consolidation = &cr
		}
	}
	if raw, err := st.ReadArtifact(s.runID, "06-execution.log"); err == nil && len(raw) > 0 {
		rp.executionLog = raw
	}
	if raw, err := st.ReadArtifact(s.runID, scopeExtensionsArtifact); err == nil {
		rp.scopeExt = loadScopeExtensions(raw)
	}
	return rp
}

// runPreflight — PHASE 1 (Go, 0 tokens) -> 01-context.md.
func (s *RunSession) runPreflight(rs *runState) *runEnd {
	st := s.engine.deps.Store
	if rs.resume != nil && rs.resume.contextMD != "" {
		rs.contextMD = rs.resume.contextMD
		rs.projects = rs.resume.projects
		s.emit(Event{Type: EventLog, Phase: "preflight", Message: "Resuming: reusing existing 01-context.md"})
	}
	if rs.contextMD == "" {
		mentioned := preflight.ParseProjectMentions(s.meta.Prompt)
		legacy := len(s.engine.deps.ProjectsFile.LegacyProjects(mentioned)) > 0
		pfRes, err := preflight.Run(s.ctx, preflight.Request{
			RunID:        s.runID,
			Timestamp:    s.meta.CreatedAt,
			Prompt:       s.meta.Prompt,
			ProjectsFile: s.engine.deps.ProjectsFile,
			SkillsDir:    s.engine.deps.SkillsDir,
			Impact:       s.impactOptions(legacy),
			MaxAreas:     s.engine.deps.Config.Guardrails.Impact.MaxAreasPerRun,
		})
		if err != nil {
			return endWith(s.errorOrCancelledState(err), fmt.Errorf("preflight: %w", err))
		}
		if pfRes.Impact != nil {
			s.writeImpactArtifacts(pfRes.Impact)
		}
		if err := st.WriteArtifact(s.runID, "01-context.md", []byte(pfRes.ContextMarkdown)); err != nil {
			return endWith(store.StateError, fmt.Errorf("write 01-context.md: %w", err))
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "preflight", Artifact: "01-context.md"})
		if pfRes.Manifest != nil {
			if err := st.WriteJSONArtifact(s.runID, "01-context-manifest.json", pfRes.Manifest); err == nil {
				s.emit(Event{Type: EventArtifactWritten, Phase: "preflight", Artifact: "01-context-manifest.json"})
			}
		}
		rs.contextMD = pfRes.ContextMarkdown
		rs.projects = pfRes.Projects
	}

	paths, _, err := s.resolveProjectMetadata(rs.projects)
	if err != nil {
		return endWith(store.StateError, err)
	}
	rs.projectPaths = paths
	return nil
}

// runDiscovery — PHASE 2 (Orchestrator, read-only) -> 02-discovery.md + 03-questions.json.
func (s *RunSession) runDiscovery(rs *runState) *runEnd {
	st := s.engine.deps.Store
	if rs.resume != nil && rs.resume.questions != nil {
		rs.questions = rs.resume.questions
		rs.discoveryMD = rs.resume.discoveryMD
		s.emit(Event{Type: EventLog, Phase: "discovery", Message: "Resuming: reusing existing 02-discovery.md and 03-questions.json"})
		return nil
	}

	s.transition(store.StateDiscovery, "Running technical discovery (read-only)")
	// 01-context.md (embedded in the prompt) already carries global/stack/project skills.
	discSkills, err := rs.composer.Compose(skills.ComposeOptions{Phase: "discovery", PhaseOnly: true})
	if err != nil {
		return endWith(store.StateError, fmt.Errorf("compose discovery skills: %w", err))
	}

	var discIntent string
	if rs.intent != nil && rs.intent.CompilationMode != contracts.IntentModeDirect {
		discIntent = rs.intent.ProjectForDiscovery()
	}
	discPrompt := buildDiscoveryPrompt(discSkills.Render(), s.runID, rs.contextMD, discIntent, rs.profile == store.ProfileStrict, rs.policy.LegacyProjects...)
	if end := s.checkPreInvocationBudget("discovery", len(discPrompt)); end != nil {
		return end
	}

	rt := s.resolvePhaseRoute("discovery", agents.RoleOrchestrator)
	questions, discRes, err := agents.RunJSON(
		s.ctx,
		rt.runner,
		agents.Request{
			Prompt:        discPrompt,
			Role:          rt.role,
			Mode:          agents.ModeReadOnly,
			ModelOverride: rt.modelOverride,
			Effort:        rt.effort,
			Ephemeral:     true,
			WorkDir:       firstValue(rs.projectPaths),
			AddDirs:       mapValuesSorted(rs.projectPaths),
			Timeout:       rt.timeout,
			MaxBudgetUSD:  s.remainingCostBudgetUSD(),
		},
		func(q *contracts.QuestionsReport) error {
			if (rs.policy.LegacyMode || rs.profile == store.ProfileStrict) && q.ImpactMap == nil {
				return fmt.Errorf("impact_map is required for legacy or strict discovery")
			}
			return q.Validate()
		},
		s.jsonOptions("discovery", discSkills),
	)
	s.recordUsageRouted("discovery", "", rt, discRes)
	if err != nil {
		return endWith(s.errorOrCancelledState(err), fmt.Errorf("discovery: %w", err))
	}
	rs.questions = questions

	rs.discoveryMD = extractMarkdownBeforeJSON(discRes.Output)
	if err := st.WriteArtifact(s.runID, "02-discovery.md", []byte(rs.discoveryMD)); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 02-discovery.md: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "discovery", Artifact: "02-discovery.md"})

	if err := st.WriteJSONArtifact(s.runID, "03-questions.json", questions); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 03-questions.json: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "discovery", Artifact: "03-questions.json"})
	return nil
}

// awaitAnswers — PHASE 3 (Human) -> 04-answers.json; skipped on the ready_for_spec fast-path.
func (s *RunSession) awaitAnswers(rs *runState) *runEnd {
	if rs.questions.Status == "ready_for_spec" {
		s.emit(Event{Type: EventLog, Phase: "discovery", Message: "Fast-path: ready_for_spec (0 questions), skipping AWAITING_ANSWERS"})
		return nil
	}
	if rs.resume != nil && rs.resume.answers != nil {
		rs.answers = rs.resume.answers
		s.emit(Event{Type: EventLog, Phase: "answers", Message: "Resuming: reusing existing 04-answers.json"})
		return nil
	}

	s.transition(store.StateAwaitingAnswers, "Waiting for human answers")
	s.emit(Event{Type: EventAwaitingHuman, Phase: "answers", Artifact: "03-questions.json", Message: "Answer clarifying questions to proceed to Spec"})

	select {
	case ans := <-s.answersCh:
		rs.answers = ans
	case <-s.ctx.Done():
		return endWith(store.StateCancelled, s.ctx.Err())
	}

	if err := s.engine.deps.Store.WriteJSONArtifact(s.runID, "04-answers.json", rs.answers); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 04-answers.json: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "answers", Artifact: "04-answers.json"})
	return nil
}

// runDiscoveryRound2 — M25 bounded 2nd Discovery round (guardrails.max_discovery_rounds, max 2).
// Runs ONLY when Round 1 awaited human answers AND Round 1's impact_map still has unknowns.
// Sends only Round 1 answers + remaining unknowns (never re-injecting 01-context.md).
func (s *RunSession) runDiscoveryRound2(rs *runState) *runEnd {
	st := s.engine.deps.Store
	if rs.resume != nil {
		if rs.resume.spec != nil {
			return nil
		}
		if raw, err := st.ReadArtifact(s.runID, questionsRound2Artifact); err == nil {
			var second contracts.QuestionsReport
			if err := json.Unmarshal(raw, &second); err != nil {
				return endWith(store.StateError, fmt.Errorf("read round 2 questions: %w", err))
			}
			raw, err := st.ReadArtifact(s.runID, questionsRound1Artifact)
			if err != nil {
				return endWith(store.StateError, fmt.Errorf("read round 1 questions: %w", err))
			}
			var firstQuestions contracts.QuestionsReport
			if err := json.Unmarshal(raw, &firstQuestions); err != nil {
				return endWith(store.StateError, fmt.Errorf("read round 1 questions: %w", err))
			}
			raw, err = st.ReadArtifact(s.runID, answersRound1Artifact)
			if err != nil {
				return endWith(store.StateError, fmt.Errorf("read round 1 answers: %w", err))
			}
			var first contracts.AnswersReport
			if err := json.Unmarshal(raw, &first); err != nil {
				return endWith(store.StateError, fmt.Errorf("read round 1 answers: %w", err))
			}
			rs.questions, rs.answers = &firstQuestions, &first
			return s.awaitRound2Answers(rs, &second)
		}
	}
	maxRounds := s.engine.deps.Config.Guardrails.EffectiveMaxDiscoveryRounds()
	if maxRounds < 2 || rs.questions == nil || rs.answers == nil {
		return nil
	}
	unknowns := rs.questions.ImpactMap.RemainingUnknowns()
	if len(unknowns) == 0 {
		return nil
	}

	if err := st.WriteJSONArtifact(s.runID, questionsRound1Artifact, rs.questions); err != nil {
		return endWith(store.StateError, fmt.Errorf("archive round 1 questions: %w", err))
	}
	if err := st.WriteJSONArtifact(s.runID, answersRound1Artifact, rs.answers); err != nil {
		return endWith(store.StateError, fmt.Errorf("archive round 1 answers: %w", err))
	}

	s.transition(store.StateDiscovery, "Running technical discovery (Round 2/2, read-only)")
	discSkills, err := rs.composer.Compose(skills.ComposeOptions{Phase: "discovery", PhaseOnly: true})
	if err != nil {
		return endWith(store.StateError, fmt.Errorf("compose discovery skills (round 2): %w", err))
	}

	r2Prompt := buildDiscoveryRound2Prompt(discSkills.Render(), s.runID, rs.questions, rs.answers, unknowns, rs.policy.LegacyProjects)
	if end := s.checkPreInvocationBudget("discovery", len(r2Prompt)); end != nil {
		return end
	}

	rt := s.resolvePhaseRoute("discovery", agents.RoleOrchestrator)
	q2, discRes, err := agents.RunJSON(
		s.ctx,
		rt.runner,
		agents.Request{
			Prompt:        r2Prompt,
			Role:          rt.role,
			Mode:          agents.ModeReadOnly,
			ModelOverride: rt.modelOverride,
			Effort:        rt.effort,
			Ephemeral:     true,
			WorkDir:       firstValue(rs.projectPaths),
			AddDirs:       mapValuesSorted(rs.projectPaths),
			Timeout:       rt.timeout,
			MaxBudgetUSD:  s.remainingCostBudgetUSD(),
		},
		func(q *contracts.QuestionsReport) error { return q.Validate() },
		s.jsonOptions("discovery", discSkills),
	)
	s.recordUsageRouted("discovery", "", rt, discRes)
	if err != nil {
		return endWith(s.errorOrCancelledState(err), fmt.Errorf("discovery round 2: %w", err))
	}

	r2MD := extractMarkdownBeforeJSON(discRes.Output)
	if strings.TrimSpace(r2MD) != "" {
		rs.discoveryMD = strings.TrimRight(rs.discoveryMD, "\n") + "\n\n---\n\n## Discovery Round 2\n\n" + r2MD
		if err := st.WriteArtifact(s.runID, "02-discovery.md", []byte(rs.discoveryMD)); err != nil {
			return endWith(store.StateError, fmt.Errorf("write 02-discovery.md: %w", err))
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "discovery", Artifact: "02-discovery.md"})
	}
	if err := st.WriteJSONArtifact(s.runID, questionsRound2Artifact, q2); err != nil {
		return endWith(store.StateError, fmt.Errorf("persist round 2 questions: %w", err))
	}
	return s.awaitRound2Answers(rs, q2)
}

func (s *RunSession) awaitRound2Answers(rs *runState, second *contracts.QuestionsReport) *runEnd {
	st := s.engine.deps.Store
	rs.questions = mergeQuestionsReports(rs.questions, second)
	if second.Status == "ready_for_spec" {
		return s.writeDiscoveryQuestions(rs.questions)
	}

	var ans2 contracts.AnswersReport
	if raw, err := st.ReadArtifact(s.runID, answersRound2Artifact); err == nil {
		if err := json.Unmarshal(raw, &ans2); err != nil {
			return endWith(store.StateError, fmt.Errorf("read round 2 answers: %w", err))
		}
	} else {
		if end := s.writeDiscoveryQuestions(second); end != nil {
			return end
		}
		s.transition(store.StateAwaitingAnswers, "Waiting for human answers (Round 2/2)")
		s.emit(Event{Type: EventAwaitingHuman, Phase: "answers", Artifact: "03-questions.json", Message: "Answer Round 2 clarifying questions to proceed to Spec"})
		select {
		case submitted := <-s.answersCh:
			ans2 = *submitted
		case <-s.ctx.Done():
			return endWith(store.StateCancelled, s.ctx.Err())
		}
		if err := st.WriteJSONArtifact(s.runID, answersRound2Artifact, &ans2); err != nil {
			return endWith(store.StateError, fmt.Errorf("persist round 2 answers: %w", err))
		}
	}
	rs.answers = mergeAnswersReports(rs.answers, &ans2)
	if err := st.WriteJSONArtifact(s.runID, "04-answers.json", rs.answers); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 04-answers.json: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "answers", Artifact: "04-answers.json"})
	return s.writeDiscoveryQuestions(rs.questions)
}

func (s *RunSession) writeDiscoveryQuestions(questions *contracts.QuestionsReport) *runEnd {
	if err := s.engine.deps.Store.WriteJSONArtifact(s.runID, "03-questions.json", questions); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 03-questions.json: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "discovery", Artifact: "03-questions.json"})
	return nil
}

// runSpecLoop — PHASE 4 (Orchestrator, read-only) -> 05-spec.json/.md + AWAITING_SPEC_APPROVAL.
// Human "revise" decisions regenerate the spec; this loop is human-driven, never autonomous.
func (s *RunSession) runSpecLoop(rs *runState) *runEnd {
	st := s.engine.deps.Store
	if rp := rs.resume; rp != nil && rp.spec != nil {
		rs.spec, rs.specMD = rp.spec, rp.specMD
		if rp.executionStarted {
			s.emit(Event{Type: EventLog, Phase: "spec", Message: "Resuming: reusing approved 05-spec.json / 05-spec.md"})
			return nil
		}
		rs.reuseLoadedSpec = true
		s.emit(Event{Type: EventLog, Phase: "spec", Message: "Resuming: reusing existing 05-spec.md for human approval"})
	}

	var humanSpecFeedback string
	sliceBounced := false
	for {
		var sliceViolation string
		if !rs.reuseLoadedSpec {
			s.transition(store.StateSpec, "Generating canonical specification (read-only)")
			// 01-context.md (embedded in the prompt) already carries global/stack/project skills.
			specSkills, err := rs.composer.Compose(skills.ComposeOptions{Phase: "spec", PhaseOnly: true})
			if err != nil {
				return endWith(store.StateError, fmt.Errorf("compose spec skills: %w", err))
			}

			var specIntent string
			if rs.intent != nil && rs.intent.CompilationMode != contracts.IntentModeDirect {
				specIntent = rs.intent.ProjectForSpec()
			}
			var legacyHint []legacySpecHint
			if rs.policy.LegacyMode {
				maxFiles, maxAreas := s.engine.deps.Config.EffectiveLegacyLimits()
				var uncovHints []string
				if imp := s.loadImpactReport(); imp != nil {
					for _, pi := range imp.Projects {
						for _, c := range pi.Coverage {
							if c.Test == "" {
								uncovHints = append(uncovHints, fmt.Sprintf("`@%s:%s`", pi.Project, c.Path))
							}
						}
					}
				}
				legacyHint = []legacySpecHint{{
					LegacyProjects: rs.policy.LegacyProjects,
					MaxPlanFiles:   maxFiles,
					MaxAreas:       maxAreas,
					UncoveredHints: uncovHints,
				}}
			}
			specPrompt := buildSpecPrompt(specSkills.Render(), s.runID, rs.contextMD, specIntent, rs.discoveryMD, rs.questions, rs.answers, humanSpecFeedback, rs.profile == store.ProfileStrict, legacyHint...)
			if end := s.checkPreInvocationBudget("spec", len(specPrompt)); end != nil {
				return end
			}

			rt := s.resolvePhaseRoute("spec", agents.RoleOrchestrator)
			spec, specRes, err := agents.RunJSON(
				s.ctx,
				rt.runner,
				agents.Request{
					Prompt:        specPrompt,
					Role:          rt.role,
					Mode:          agents.ModeReadOnly,
					ModelOverride: rt.modelOverride,
					Effort:        rt.effort,
					Ephemeral:     true,
					JSONSchema:    s.nativeSchema(contracts.SpecJSONSchema),
					WorkDir:       firstValue(rs.projectPaths),
					AddDirs:       mapValuesSorted(rs.projectPaths),
					Timeout:       rt.timeout,
					MaxBudgetUSD:  s.remainingCostBudgetUSD(),
				},
				func(sp *contracts.Spec) error {
					if err := sp.Validate(); err != nil {
						return err
					}
					if rs.profile == store.ProfileStrict && len(sp.ContractsAndBehavior.EdgeCases) == 0 {
						return fmt.Errorf("strict profile requires at least 1 edge case in contracts_and_behavior.edge_cases")
					}
					if rs.policy.LegacyMode {
						if err := ValidateLegacyCharacterization(sp, s.uncoveredLegacyFilesForSpec(sp, rs)); err != nil {
							return err
						}
					}
					return nil
				},
				s.jsonOptions("spec", specSkills),
			)
			s.recordUsageRouted("spec", "", rt, specRes)
			if err != nil {
				return endWith(s.errorOrCancelledState(err), fmt.Errorf("spec: %w", err))
			}

			// Legacy Slice Guard (M25): deterministically bounce oversized specs once ("dividir em etapas").
			sliceViolation = s.checkLegacySliceBounds(rs, spec)
			if sliceViolation != "" && !sliceBounced {
				sliceBounced = true
				humanSpecFeedback = legacySliceBounceFeedback(sliceViolation)
				s.emit(Event{Type: EventLog, Phase: "spec", Message: "Legacy slice guard: " + sliceViolation + " — devolvendo Spec para dividir em etapas (1/1)"})
				continue
			}

			rs.spec = spec
			rs.specMD = spec.RenderMarkdown()
			if sliceViolation != "" {
				rs.specMD = fmt.Sprintf("> [!WARNING]\n> **Política Legado — Excedente de Fatia:** %s. Recomenda-se revisar (`r`) para **dividir em etapas**; a execução exige aprovação explícita do excedente.\n\n", sliceViolation) + rs.specMD
			}
			if err := st.WriteJSONArtifact(s.runID, "05-spec.json", spec); err != nil {
				return endWith(store.StateError, fmt.Errorf("write 05-spec.json: %w", err))
			}
			s.emit(Event{Type: EventArtifactWritten, Phase: "spec", Artifact: "05-spec.json"})

			if err := st.WriteArtifact(s.runID, "05-spec.md", []byte(rs.specMD)); err != nil {
				return endWith(store.StateError, fmt.Errorf("write 05-spec.md: %w", err))
			}
			s.emit(Event{Type: EventArtifactWritten, Phase: "spec", Artifact: "05-spec.md"})
		} else {
			sliceViolation = s.checkLegacySliceBounds(rs, rs.spec)
		}
		rs.reuseLoadedSpec = false

		awaitMsg := "Approve, revise, or cancel 05-spec.md"
		if sliceViolation != "" {
			awaitMsg = "Legacy slice limit exceeded (" + sliceViolation + ") — explicit oversize approval or revision ('dividir em etapas') required"
		}
		s.transition(store.StateAwaitingSpecApproval, "Waiting for human spec approval")
		s.emit(Event{Type: EventAwaitingHuman, Phase: "spec", Artifact: "05-spec.md", Message: awaitMsg, LegacyOversize: sliceViolation})

		var dec SpecDecision
		select {
		case dec = <-s.specDecisionCh:
		case <-s.ctx.Done():
			return endWith(store.StateCancelled, s.ctx.Err())
		}

		switch dec.normalizedAction() {
		case "approve":
			if sliceViolation != "" && !dec.AllowOversize {
				msg := fmt.Sprintf("legacy slice guard: Spec exceeds limits (%s); explicit human oversize approval (AllowOversize) or splitting into stages required", sliceViolation)
				s.transition(store.StateEscalated, msg)
				return endWith(store.StateEscalated, fmt.Errorf("%s", msg))
			}
			if sliceViolation != "" {
				s.emit(Event{Type: EventLog, Phase: "spec", Message: "Legacy slice guard: excedente aprovado explicitamente pelo operador"})
			}
			return nil
		case "revise":
			humanSpecFeedback = strings.TrimSpace(dec.Feedback)
		default:
			return endWith(store.StateCancelled, nil)
		}
	}
}

// runExecuteAndGates — PHASES 5 & 6: Execute -> Gate 1 -> Blind Critic, with the
// circuit breaker max_fix_passes <= 1 (persistent failure -> ESCALATED).
func (s *RunSession) runExecuteAndGates(rs *runState) *runEnd {
	cfg := s.engine.deps.Config
	st := s.engine.deps.Store

	rs.execOrder = rs.spec.ExecutionOrder
	if len(rs.execOrder) == 0 {
		for _, cp := range rs.spec.ChangePlan {
			rs.execOrder = append(rs.execOrder, cp.Project)
		}
	}

	// Concurrent runs (M10): advertise which projects this run executes on.
	defer s.engine.locks().JoinProjects(s.runID, rs.execOrder)()

	workDirs, err := s.prepareWorktrees(rs.execOrder)
	if err != nil {
		return endWith(s.errorOrCancelledState(err), fmt.Errorf("prepare worktrees: %w", err))
	}
	rs.workDirs = workDirs

	maxFixPasses := cfg.Guardrails.MaxFixPasses
	if maxFixPasses > 1 {
		maxFixPasses = 1 // Hard invariant: zero open autonomous loops.
	}

	if rp := rs.resume; rp != nil {
		// Reuse already-valid Gate 1 / Review / Consolidation artifacts to skip completed phases.
		rs.gate1, rs.review = rp.gate1, rp.review
		rs.scopeExt = rp.scopeExt
		if len(rs.scopeExt) > 0 {
			s.emit(Event{Type: EventLog, Phase: "execute", Message: fmt.Sprintf("Resuming: honoring %d scope extension(s) from %s", len(rs.scopeExt), scopeExtensionsArtifact)})
		}
		if rp.consolidation != nil {
			rs.consolidation = rp.consolidation
			rs.skipExecuteAndGates = true
			s.emit(Event{Type: EventLog, Phase: "consolidate", Message: "Resuming: reusing existing 08-consolidation.json — jumping to Delivery approval"})
		}
		if !rs.skipExecuteAndGates && rs.gate1 != nil && rs.gate1.Passed && rs.review != nil && rs.review.Verdict == "approve" {
			rs.skipExecuteAndGates = true
			s.emit(Event{Type: EventLog, Phase: "critic", Message: "Resuming: Gate 1 and Blind Critic already approved — jumping to Consolidate"})
		}
		if !rs.skipExecuteAndGates {
			rs.priorFailures = priorFailurePlan(rp, rs.spec, rs.execOrder, rs.scopeExt)
		}
		if !rs.skipExecuteAndGates && len(rp.executionLog) > 0 {
			rs.execLog.Write(rp.executionLog)
			if !strings.HasSuffix(string(rp.executionLog), "\n") {
				rs.execLog.WriteByte('\n')
			}
		}
	}
	if rs.skipExecuteAndGates {
		if s.operatorNotes != "" {
			s.emit(Event{Type: EventLog, Phase: "execute", Message: "Resume instructions ignored: execution and gates are already complete for this run"})
		}
		return nil
	}

	fixPassCount := 0
	startPass := 1

	// Resume Gate-First (M11): when resuming without explicit operator instructions, avoid
	// re-running Execute if Gate 1 already passed (e.g. Critic errored) or now passes after
	// config/worktree adjustments (e.g. scope_exempt updated).
	if s.resuming && s.operatorNotes == "" && rs.gate1 != nil {
		if !rs.gate1.Passed {
			s.emit(Event{Type: EventLog, Phase: "gate1", Message: "Resuming: re-running deterministic Gate 1 before Execute (0 tokens)"})
			s.transition(store.StateGate1, fmt.Sprintf("Re-checking deterministic Gate 1 (Pass %d)", rs.gate1.Pass))
			rechecked, changedByProj, err := s.runGate1WithChanges(rs.gate1.Pass, rs.spec, rs.execOrder, rs.workDirs, rs.scopeExt, rs.profile == store.ProfileFast)
			if err != nil {
				return endWith(s.errorOrCancelledState(err), fmt.Errorf("gate1: %w", err))
			}
			rs.gate1 = rechecked
			rs.changedByProj = changedByProj
			if err := st.WriteJSONArtifact(s.runID, "06-gate1.json", rechecked); err != nil {
				return endWith(store.StateError, fmt.Errorf("write 06-gate1.json: %w", err))
			}
			s.emit(Event{Type: EventArtifactWritten, Phase: "gate1", Artifact: "06-gate1.json"})
			s.emit(Event{Type: EventGate1Result, Phase: "gate1", Gate1: rechecked})
			if !rechecked.Passed {
				rs.priorFailures = buildFixPlan(rechecked, nil, rs.spec, rs.execOrder)
			} else {
				rs.priorFailures = nil
			}
		}

		if rs.gate1.Passed && (rs.review == nil || rs.review.Pass < rs.gate1.Pass) {
			if rs.profile == store.ProfileFast && !rs.promotedFromFast {
				if promoted, reasons := evaluateFastPromotion(rs.execOrder, rs.changedByProj, s.engine.deps.ProjectsFile, effectiveFastMaxChangedFiles(rs, cfg.Guardrails.EffectiveFastMaxChangedFiles())); !promoted {
					s.emit(Event{Type: EventLog, Phase: "gate1", Message: "Resuming FAST: Gate 1 passed within low-risk bounds — skipping Blind Critic (0 tokens)"})
					return nil
				} else {
					rs.promotedFromFast = true
					s.emit(Event{Type: EventLog, Phase: "gate1", Message: "FAST -> STANDARD promoted: " + strings.Join(reasons, "; ")})
				}
			}
			s.emit(Event{Type: EventLog, Phase: "critic", Message: "Resuming: Gate 1 already passed — skipping Execute and running Blind Critic"})
			review, end := s.runBlindCritic(rs, rs.gate1.Pass)
			if end != nil {
				return end
			}
			rs.review = review
			if review.Verdict == "approve" {
				return nil
			}
			if fixPassCount < maxFixPasses {
				fixPassCount++
				s.emit(Event{Type: EventLog, Phase: "critic", Message: "Blind Critic rejected diff; triggering bounded FIX_PASS (1/1)"})
				if err := s.applyScopeExtensions(rs, review); err != nil {
					return endWith(store.StateError, err)
				}
				rs.fix = s.planFixPass(rs, rs.gate1, review)
				startPass = rs.gate1.Pass + 1
			} else {
				s.transition(store.StateEscalated, "Blind Critic rejected after max_fix_passes; escalating to human")
				return endWith(store.StateEscalated, nil)
			}
		}
	}

	for pass := startPass; ; pass++ {
		if pass == 1 {
			if s.resuming {
				s.transition(store.StateExecute, "Resuming ChangePlan execution in isolated worktrees (Pass 1)")
			} else {
				s.transition(store.StateExecute, "Executing ChangePlan in isolated worktrees (Pass 1)")
			}
		} else {
			s.transition(store.StateExecute, fmt.Sprintf("Executing FIX_PASS %d/%d", fixPassCount, maxFixPasses))
		}

		if end := s.executePass(rs, pass); end != nil {
			return end
		}

		// ----- GATE 1 (Deterministic Go, 0 tokens) -----
		s.transition(store.StateGate1, fmt.Sprintf("Running deterministic Gate 1 checks (Pass %d)", pass))
		gate1, changedByProj, err := s.runGate1WithChanges(pass, rs.spec, rs.execOrder, rs.workDirs, rs.scopeExt, rs.profile == store.ProfileFast)
		if err != nil {
			return endWith(s.errorOrCancelledState(err), fmt.Errorf("gate1: %w", err))
		}
		rs.gate1 = gate1
		rs.changedByProj = changedByProj
		if err := st.WriteJSONArtifact(s.runID, "06-gate1.json", gate1); err != nil {
			return endWith(store.StateError, fmt.Errorf("write 06-gate1.json: %w", err))
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "gate1", Artifact: "06-gate1.json"})
		s.emit(Event{Type: EventGate1Result, Phase: "gate1", Gate1: gate1})

		if !gate1.Passed {
			if fixPassCount < maxFixPasses {
				fixPassCount++
				s.emit(Event{Type: EventLog, Phase: "gate1", Message: "Gate 1 failed; triggering bounded FIX_PASS (1/1)"})
				// The Critic did not run in this pass: only Gate 1 failures drive the fix.
				rs.fix = s.planFixPass(rs, gate1, nil)
				continue
			}
			s.transition(store.StateEscalated, "Gate 1 failed after max_fix_passes; escalating to human")
			return endWith(store.StateEscalated, nil)
		}

		// FAST profile (Option 2): skip Blind Critic when changes stay within low-risk bounds;
		// automatically promote to STANDARD (mandatory Blind Critic) if bounds are exceeded.
		if rs.profile == store.ProfileFast && !rs.promotedFromFast {
			promoted, reasons := evaluateFastPromotion(rs.execOrder, changedByProj, s.engine.deps.ProjectsFile, effectiveFastMaxChangedFiles(rs, cfg.Guardrails.EffectiveFastMaxChangedFiles()))
			if !promoted {
				s.emit(Event{Type: EventLog, Phase: "gate1", Message: "FAST profile: Gate 1 passed within low-risk bounds — skipping Blind Critic (0 tokens)"})
				return nil
			}
			rs.promotedFromFast = true
			s.emit(Event{Type: EventLog, Phase: "gate1", Message: "FAST -> STANDARD promoted: " + strings.Join(reasons, "; ")})
		}

		// ----- GATE 2 (Blind Critic — Orchestrator, ModeReadOnly) -----
		review, end := s.runBlindCritic(rs, pass)
		if end != nil {
			return end
		}
		rs.review = review
		if review.Verdict == "approve" {
			return nil
		}
		if fixPassCount < maxFixPasses {
			fixPassCount++
			s.emit(Event{Type: EventLog, Phase: "critic", Message: "Blind Critic rejected diff; triggering bounded FIX_PASS (1/1)"})
			if err := s.applyScopeExtensions(rs, review); err != nil {
				return endWith(store.StateError, err)
			}
			rs.fix = s.planFixPass(rs, gate1, review)
			continue
		}
		s.transition(store.StateEscalated, "Blind Critic rejected after max_fix_passes; escalating to human")
		return endWith(store.StateEscalated, nil)
	}
}

// executePass runs the executor on every project of the ChangePlan for one pass and
// persists 06-execution.log.
func (s *RunSession) executePass(rs *runState, pass int) *runEnd {
	st := s.engine.deps.Store
	rs.diffCache, rs.diffCached = "", false // worktrees are about to change
	for _, projID := range rs.execOrder {
		plan, hasPlan := effectivePlan(rs.spec, projID, rs.scopeExt)
		if !hasPlan {
			continue
		}
		var fix *projectFailures
		if pass > 1 && rs.fix != nil {
			if fix = rs.fix.failuresFor(projID); fix == nil {
				s.emit(Event{Type: EventLog, Phase: "execute", Project: projID, Message: fmt.Sprintf("FIX_PASS: skipping @%s (no failures attributed)", projID)})
				continue
			}
		} else if s.resuming && pass == 1 && s.operatorNotes == "" && rs.priorFailures != nil && !rs.priorFailures.runAll() {
			if rs.priorFailures.failuresFor(projID) == nil {
				s.emit(Event{Type: EventLog, Phase: "execute", Project: projID, Message: fmt.Sprintf("RESUME: skipping @%s (no prior failures attributed)", projID)})
				continue
			}
		}
		workDir := rs.workDirs[projID]
		projCfg := s.engine.deps.ProjectsFile.Projects[projID]

		execSkills, err := rs.composer.Compose(skills.ComposeOptions{
			Stacks:            nonEmptySlice(projCfg.Stack),
			ProjectIDs:        []string{projID},
			ProjectSkillPaths: projCfg.Skills,
			Phase:             "execute",
		})
		if err != nil {
			return endWith(store.StateError, fmt.Errorf("compose execute skills for @%s: %w", projID, err))
		}

		var rb *resumeBrief
		if s.resuming && pass == 1 {
			rb = &resumeBrief{}
			if changed, err := gitops.ChangedFiles(s.ctx, workDir); err == nil && len(changed) > 0 {
				rb.dirty = true
			}
			if rs.priorFailures != nil {
				rb.prior = rs.priorFailures.failuresFor(projID)
			}
		}

		if pass > 1 && fix == nil {
			fix = &projectFailures{} // defensive: a FIX_PASS prompt is always in fix mode
		}
		verifyCmds := uniqueStrings(append(append([]string(nil), gate1Commands(plan, projCfg)...), doneWhenCommandsForProject(rs.spec, projID, rs.execOrder)...))
		var execPrompt string
		if rs.profile == store.ProfileFast {
			execPrompt = buildFastExecutePrompt(execSkills.Render(), rs.contextMD, projID, fix, rb, s.operatorNotes, verifyCmds, effectiveFastMaxChangedFiles(rs, s.engine.deps.Config.Guardrails.EffectiveFastMaxChangedFiles()))
		} else {
			execPrompt = buildExecutePrompt(execSkills.Render(), rs.specMD, plan, fix, rb, s.operatorNotes, verifyCmds, rs.spec.CharacterizationFor(projID)...)
		}
		if s.engine.locks().OtherRunsOn(projID, s.runID) > 0 {
			execPrompt += concurrentRunsNote
		}
		if end := s.checkPreInvocationBudget("execute", len(execPrompt)); end != nil {
			return end
		}
		rt := s.resolvePhaseRoute("execute", agents.RoleExecutor)
		evCh, resCh := rt.runner.Run(s.ctx, agents.Request{
			Prompt:        execPrompt,
			Role:          rt.role,
			Mode:          agents.ModeExecute,
			ModelOverride: rt.modelOverride,
			Effort:        rt.effort,
			Ephemeral:     true,
			WorkDir:       workDir,
			Timeout:       rt.timeout,
			// Pre-authorized so the Executor can reproduce Gate 1 and verify its own fixes.
			AllowedCommands: uniqueStrings(append(executorAllowedCommands(plan, projCfg), verifyCmds...)),
			MaxBudgetUSD:    s.remainingCostBudgetUSD(),
		})

		execLog := &rs.execLog
		fmt.Fprintf(execLog, "=== EXECUTE PASS %d | @%s ===\n", pass, projID)
		forward := s.streamForwarder("execute", projID)
		for ev := range evCh {
			forward(ev)
			switch ev.Type {
			case agents.EventText:
				if ev.Text != "" {
					execLog.WriteString(ev.Text)
				}
			case agents.EventTool:
				if ev.Text != "" {
					fmt.Fprintf(execLog, "\n[tool] %s\n", ev.Text)
				}
			case agents.EventStderr:
				if ev.Text != "" {
					fmt.Fprintf(execLog, "\n[stderr] %s\n", ev.Text)
				}
			}
		}
		if execLog.Len() > 0 && !strings.HasSuffix(execLog.String(), "\n") {
			execLog.WriteByte('\n')
		}
		res := <-resCh
		s.recordUsageRouted("execute", projID, rt, res)
		if res.Output != "" && !strings.Contains(execLog.String(), res.Output) {
			execLog.WriteString(res.Output + "\n")
		}
		if res.Err != nil {
			_ = st.WriteArtifact(s.runID, "06-execution.log", []byte(execLog.String()))
			return endWith(s.errorOrCancelledState(res.Err), fmt.Errorf("execute @%s: %w", projID, res.Err))
		}
		if len(plan.Files) > 0 {
			if changed, cerr := gitops.ChangedFiles(s.ctx, workDir); cerr == nil && len(changed) == 0 {
				s.emit(Event{Type: EventLog, Phase: "execute", Project: projID, Message: fmt.Sprintf("Warning: @%s exited 0 with no file changes despite %d planned file(s)", projID, len(plan.Files))})
			}
		}
	}

	if err := st.WriteArtifact(s.runID, "06-execution.log", []byte(rs.execLog.String())); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 06-execution.log: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "execute", Artifact: "06-execution.log"})
	return nil
}

// planFixPass attributes failures to projects; unattributable defects fall back to
// re-executing every project (logged).
func (s *RunSession) planFixPass(rs *runState, gate1 *contracts.Gate1Report, review *contracts.ReviewReport) *fixPlan {
	plan := buildFixPlan(gate1, review, rs.spec, rs.execOrder)
	if plan.runAll() {
		s.emit(Event{Type: EventLog, Phase: "execute", Message: fmt.Sprintf("FIX_PASS: failures could not be attributed to specific projects (%d unattributed defect(s)); re-executing all projects", len(plan.unattributed))})
	}
	return plan
}

// runBlindCritic — Gate 2. ADR-003: the critic receives ONLY its skill, 05-spec.md,
// the real git diff and 06-gate1.json.
func (s *RunSession) runBlindCritic(rs *runState, pass int) (*contracts.ReviewReport, *runEnd) {
	s.transition(store.StateCritic, fmt.Sprintf("Running Blind Critic review (Pass %d)", pass))
	consolidatedDiff, err := s.reviewDiff(rs)
	if err != nil {
		return nil, endWith(s.errorOrCancelledState(err), fmt.Errorf("collect git diff for critic: %w", err))
	}

	criticSkills, err := rs.composer.Compose(skills.ComposeOptions{Phase: "critic"})
	if err != nil {
		return nil, endWith(store.StateError, fmt.Errorf("compose critic skills: %w", err))
	}

	// ADR-015 / M25: the Critic stays blind to the Executor, not to the codebase history or manual done_when.
	criticPrompt := buildBlindCriticPrompt(criticSkills.Render(), pass, rs.specMD, consolidatedDiff, rs.gate1, s.criticImpactChecklist(rs), rs.spec.ManualDoneWhen()...)
	if end := s.checkPreInvocationBudget("critic", len(criticPrompt)); end != nil {
		return nil, end
	}

	beforeSnap := s.snapshotWorktrees(rs.execOrder, rs.workDirs)

	rt := s.resolvePhaseRoute("critic", agents.RoleOrchestrator)
	review, criticRes, err := agents.RunJSON(
		s.ctx,
		rt.runner,
		agents.Request{
			Prompt:        criticPrompt,
			Role:          rt.role,
			Mode:          agents.ModeReadOnly,
			ModelOverride: rt.modelOverride,
			Effort:        rt.effort,
			Ephemeral:     true,
			JSONSchema:    s.nativeSchema(contracts.ReviewJSONSchema),
			WorkDir:       firstValue(rs.workDirs),
			AddDirs:       mapValuesSorted(rs.workDirs),
			Timeout:       rt.timeout,
			MaxBudgetUSD:  s.remainingCostBudgetUSD(),
		},
		func(r *contracts.ReviewReport) error { return r.Validate() },
		s.jsonOptions("critic", criticSkills),
	)
	s.recordUsageRouted("critic", "", rt, criticRes)
	if err != nil {
		return nil, endWith(s.errorOrCancelledState(err), fmt.Errorf("blind critic: %w", err))
	}
	if mutated := s.detectWorktreeMutation(rs.execOrder, rs.workDirs, beforeSnap); mutated != "" {
		return nil, endWith(store.StateError, fmt.Errorf("read-only violation: blind critic modified worktree @%s", mutated))
	}
	if err := s.engine.deps.Store.WriteJSONArtifact(s.runID, "07-review.json", review); err != nil {
		return nil, endWith(store.StateError, fmt.Errorf("write 07-review.json: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "critic", Artifact: "07-review.json"})
	s.emit(Event{Type: EventReviewResult, Phase: "critic", Review: review})
	return review, nil
}

// runConsolidate — PHASE 7 (Orchestrator + Budget Guard, max_compaction_passes <= 1).
// For non-promoted FAST runs, consolidation is 100% deterministic in Go (0 tokens).
func (s *RunSession) runConsolidate(rs *runState) *runEnd {
	if rs.consolidation != nil {
		return nil
	}
	st := s.engine.deps.Store

	// Follow-ups always consolidate in Go: their As-Built links the parent run (ADR-014).
	useDeterministic := (rs.profile == store.ProfileFast && !rs.promotedFromFast) || s.meta.IsFollowup()
	if !useDeterministic && rs.profile != store.ProfileStrict && !s.meta.IsFollowup() {
		switch s.engine.deps.Config.Guardrails.EffectiveConsolidateMode() {
		case "deterministic":
			useDeterministic = true
		case "auto":
			if needed, reason := needsLLMConsolidation(rs.spec, rs.scopeExt, rs.changedByProj, s.engine.deps.ProjectsFile); !needed {
				useDeterministic = true
			} else {
				s.emit(Event{Type: EventLog, Phase: "consolidate", Message: "Consolidate LLM triggered (" + reason + ")"})
			}
		}
	}
	if useDeterministic {
		s.transition(store.StateConsolidate, "Consolidating As-Built spec deterministically (Go, 0 tokens)")
		includeAsBuilt := !(rs.profile == store.ProfileFast && !rs.promotedFromFast && !s.meta.IsFollowup())
		consolidation := buildDeterministicConsolidation(s.runID, rs.spec, rs.gate1, rs.changedByProj, includeAsBuilt)
		if s.followup != nil {
			consolidation.MemoryUpdates = append(consolidation.MemoryUpdates, s.followupLandmines(rs)...)
		}
		rs.consolidation = consolidation
		if err := st.WriteJSONArtifact(s.runID, "08-consolidation.json", consolidation); err != nil {
			return endWith(store.StateError, fmt.Errorf("write 08-consolidation.json: %w", err))
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "consolidate", Artifact: "08-consolidation.json"})
		s.emit(Event{Type: EventConsolidationResult, Phase: "consolidate", Consolidation: consolidation})
		if err := ApplyConsolidation(consolidation, rs.specMD, rs.workDirs); err != nil {
			return endWith(store.StateError, fmt.Errorf("apply consolidation: %w", err))
		}
		return nil
	}

	s.transition(store.StateConsolidate, "Consolidating As-Built spec and living .bitrail/ memory")
	consolidatedDiff, err := s.reviewDiff(rs)
	if err != nil {
		return endWith(s.errorOrCancelledState(err), fmt.Errorf("collect diff for consolidate: %w", err))
	}
	consSkills, err := rs.composer.Compose(skills.ComposeOptions{Phase: "consolidate"})
	if err != nil {
		return endWith(store.StateError, fmt.Errorf("compose consolidate skills: %w", err))
	}

	consPrompt := buildConsolidatePrompt(consSkills.Render(), s.runID, rs.specMD, rs.answers, consolidatedDiff, rs.gate1, rs.review, rs.execOrder, rs.workDirs)
	if end := s.checkPreInvocationBudget("consolidate", len(consPrompt)); end != nil {
		return end
	}

	rt := s.resolvePhaseRoute("consolidate", agents.RoleOrchestrator)
	consolidation, consRes, err := agents.RunJSON(
		s.ctx,
		rt.runner,
		agents.Request{
			Prompt:        consPrompt,
			Role:          rt.role,
			Mode:          agents.ModeReadOnly,
			ModelOverride: rt.modelOverride,
			Effort:        rt.effort,
			Ephemeral:     true,
			JSONSchema:    s.nativeSchema(contracts.ConsolidationJSONSchema),
			WorkDir:       firstValue(rs.workDirs),
			Timeout:       rt.timeout,
			MaxBudgetUSD:  s.remainingCostBudgetUSD(),
		},
		func(c *contracts.ConsolidationReport) error { return c.Validate() },
		s.jsonOptions("consolidate", consSkills),
	)
	s.recordUsageRouted("consolidate", "", rt, consRes)
	if err != nil {
		return endWith(s.errorOrCancelledState(err), fmt.Errorf("consolidate: %w", err))
	}
	rs.consolidation = consolidation

	if err := st.WriteJSONArtifact(s.runID, "08-consolidation.json", consolidation); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 08-consolidation.json: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "consolidate", Artifact: "08-consolidation.json"})
	s.emit(Event{Type: EventConsolidationResult, Phase: "consolidate", Consolidation: consolidation})

	if err := ApplyConsolidation(consolidation, rs.specMD, rs.workDirs); err != nil {
		return endWith(store.StateError, fmt.Errorf("apply consolidation: %w", err))
	}

	// Deterministic Budget Guard (max_compaction_passes <= 1).
	if err := s.runBudgetGuard(consSkills.Render(), rs.execOrder, rs.workDirs); err != nil {
		return endWith(s.errorOrCancelledState(err), fmt.Errorf("budget guard compaction: %w", err))
	}
	return nil
}

// runDelivery — PHASE 8: AWAITING_DELIVERY_APPROVAL -> DELIVERY (Go, 0 tokens) -> DONE.
func (s *RunSession) runDelivery(rs *runState) *runEnd {
	cfg := s.engine.deps.Config
	st := s.engine.deps.Store

	s.transition(store.StateAwaitingDeliveryApproval, "Waiting for human delivery approval")
	s.emit(Event{Type: EventAwaitingHuman, Phase: "delivery", Artifact: "08-consolidation.json", Message: "Select delivery strategy (commit_push_pr, commit_push, commit_only, discard)"})

	var delDec DeliveryDecision
	select {
	case delDec = <-s.deliveryDecision:
	case <-s.ctx.Done():
		return endWith(store.StateCancelled, s.ctx.Err())
	}

	strategy := strings.TrimSpace(delDec.Strategy)
	if strategy == "" {
		strategy = cfg.Delivery.DefaultStrategy
	}

	s.transition(store.StateDelivery, fmt.Sprintf("Executing deterministic Git/PR delivery (%s)", strategy))
	deliveryReport, err := s.deliverRepositories(strategy, rs.spec, rs.gate1, rs.review, rs.consolidation, rs.execOrder, rs.workDirs)
	if err != nil {
		return endWith(s.errorOrCancelledState(err), fmt.Errorf("delivery: %w", err))
	}

	if err := st.WriteJSONArtifact(s.runID, "09-delivery.json", deliveryReport); err != nil {
		return endWith(store.StateError, fmt.Errorf("write 09-delivery.json: %w", err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "delivery", Artifact: "09-delivery.json"})
	s.emit(Event{Type: EventDeliveryResult, Phase: "delivery", Delivery: deliveryReport})
	s.cleanupPathDepLinks(deliveryReport)
	if s.followup != nil {
		s.removeWorktrees(unusedFollowupProjects(rs.projects, rs.execOrder), rs.workDirs)
	}

	if strategy == "discard" {
		return &runEnd{state: store.StateCancelled, delivery: deliveryReport}
	}
	return &runEnd{state: store.StateDone, delivery: deliveryReport}
}

func (s *RunSession) jsonOptions(phase string, composed skills.ComposedSkills) agents.JSONRunOptions {
	return agents.JSONRunOptions{
		MaxRepairRetries: s.engine.deps.Config.Guardrails.MaxJSONRepairRetries,
		OnEvent:          s.streamForwarder(phase, ""),
		SchemaHint:       composed.PhaseSchemaHint(),
	}
}

// priorFailurePlan attributes the failures of the interrupted attempt so the resumed
// Executor knows why it stopped. A review is only trusted when Gate 1 passed in the same pass
// (07-review.json from an older pass is stale once a later Gate 1 failed).
func priorFailurePlan(rp *resumePoint, spec *contracts.Spec, execOrder []string, exts []contracts.ScopeExtension) *fixPlan {
	if rp == nil || rp.gate1 == nil {
		return nil
	}
	// Violations covered by a granted extension are not failures anymore (never "revert" a
	// file the Critic required).
	g := dropExtendedViolations(rp.gate1, exts)
	if !g.Passed {
		return buildFixPlan(g, nil, spec, execOrder)
	}
	if rp.review != nil && rp.review.Verdict != "approve" && rp.review.Pass == g.Pass {
		return buildFixPlan(g, rp.review, spec, execOrder)
	}
	return nil
}

// snapshotWorktrees hashes each git worktree's status + diff before a read-only phase so
// BitRail can deterministically verify that the agent did not mutate files on disk.
func (s *RunSession) snapshotWorktrees(execOrder []string, workDirs map[string]string) map[string]string {
	snaps := make(map[string]string, len(execOrder))
	for _, projID := range execOrder {
		wd := workDirs[projID]
		if wd == "" {
			continue
		}
		if h, ok := s.worktreeHash(wd); ok {
			snaps[projID] = h
		}
	}
	return snaps
}

func (s *RunSession) detectWorktreeMutation(execOrder []string, workDirs map[string]string, before map[string]string) string {
	for _, projID := range execOrder {
		prev, ok := before[projID]
		if !ok {
			continue
		}
		cur, ok := s.worktreeHash(workDirs[projID])
		if !ok || cur != prev {
			return projID
		}
	}
	return ""
}

func (s *RunSession) worktreeHash(workDir string) (string, bool) {
	changed, err := gitops.ChangedFiles(s.ctx, workDir)
	if err != nil {
		return "", false
	}
	diff, err := gitops.Diff(s.ctx, workDir)
	if err != nil {
		return "", false
	}
	h := sha256.New()
	for _, ch := range changed {
		fmt.Fprintf(h, "%s:%s\n", ch.Status, ch.Path)
	}
	h.Write([]byte("---\n"))
	h.Write([]byte(diff))
	return hex.EncodeToString(h.Sum(nil)), true
}

// cleanupPathDepLinks removes the path-dependency symlinks of the run dir once every worktree
// of the run was cleaned by delivery (kept otherwise, so preserved worktrees stay checkable).
func (s *RunSession) cleanupPathDepLinks(rep *contracts.DeliveryReport) {
	cfg := s.engine.deps.Config
	if !cfg.Guardrails.UseGitWorktree || rep == nil || len(rep.Repositories) == 0 {
		return
	}
	for _, r := range rep.Repositories {
		if !r.WorktreeCleaned {
			return
		}
	}
	if base, err := WorktreeBaseDir(cfg, s.engine.deps.HomeDir); err == nil {
		gitops.RemovePathDepLinks(filepath.Join(base, s.runID), nil)
	}
}

// effectiveFastMaxChangedFiles returns the FAST changed-file threshold, enforcing the
// strict cap of LegacyFastMaxChangedFiles when --allow-legacy-fast is active on a legacy repo.
func effectiveFastMaxChangedFiles(rs *runState, configuredMax int) int {
	if rs.policy.LegacyMode && rs.policy.AllowLegacyFast {
		if configuredMax <= 0 || configuredMax > LegacyFastMaxChangedFiles {
			return LegacyFastMaxChangedFiles
		}
	}
	return configuredMax
}
