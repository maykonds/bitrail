package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/gitops"
	"bitrail/internal/preflight"
	"bitrail/internal/skills"
	"bitrail/internal/store"
	"bitrail/templates"
)

// Follow-up artifacts (M23).
const (
	followupFeedbackArtifact = "00-feedback.md"
	followupBaseArtifact     = "00-followup.json"
	deltaSpecArtifact        = "05-delta-spec.json"

	followupMaxAttachments    = 5
	followupAttachMaxBytes    = 64 * 1024
	followupParentSpecMaxRune = 6000
)

// StartFollowupOptions starts a post-delivery adjustment run linked to a DONE parent run.
type StartFollowupOptions struct {
	ParentRunID string
	// Feedback is what the operator observed when testing the delivery (required).
	Feedback string
	// Attachments are local files (logs, stack traces) copied into 00-feedback.md (tail,
	// at most 64 KiB each, at most 5 files).
	Attachments   []string
	AgentOverride string
	// Profile: "standard" (default), "fast" (auto-approves bug/adjust triage within
	// fast_max_changed_files) or "strict". "inspect" is refused.
	Profile string
}

// followupState is the follow-up data of a session (nil for regular demands).
type followupState struct {
	base *contracts.FollowupBase
}

// StartFollowup validates the parent run, resolves where each delivered repository resumes
// from (Go, 0 tokens) and only then allocates the follow-up run, so a refused follow-up
// never leaves a dangling run behind.
func (e *Engine) StartFollowup(parentCtx context.Context, opts StartFollowupOptions) (*RunSession, error) {
	feedback := strings.TrimSpace(opts.Feedback)
	if feedback == "" {
		return nil, fmt.Errorf("feedback is required: describe what failed or must change")
	}
	parentID := strings.TrimSpace(opts.ParentRunID)
	if parentID == "" {
		return nil, fmt.Errorf("parent run_id is required")
	}
	st := e.deps.Store
	parent, err := st.LoadMeta(parentID)
	if err != nil {
		return nil, fmt.Errorf("load parent run %s: %w", parentID, err)
	}
	if parent.State != store.StateDone {
		return nil, fmt.Errorf("run %s is %s: follow-ups start only from a DONE run (use resume for unfinished runs)", parentID, parent.State)
	}

	profile, err := store.NormalizeProfile(opts.Profile)
	if err != nil {
		return nil, err
	}
	if profile == store.ProfileInspect {
		return nil, fmt.Errorf("profile inspect is not valid for follow-ups (they change code)")
	}

	var delivery contracts.DeliveryReport
	raw, err := st.ReadArtifact(parentID, "09-delivery.json")
	if err != nil {
		return nil, fmt.Errorf("run %s has no 09-delivery.json (nothing was delivered to adjust)", parentID)
	}
	if err := json.Unmarshal(raw, &delivery); err != nil {
		return nil, fmt.Errorf("parse %s/09-delivery.json: %w", parentID, err)
	}
	if delivery.Strategy == "discard" {
		return nil, fmt.Errorf("run %s was discarded: open a new demand instead", parentID)
	}

	chainRoot := parent.RunID
	if parent.IsFollowup() && parent.ChainRootID != "" {
		chainRoot = parent.ChainRootID
	}
	seq, err := e.nextFollowupSeq(chainRoot)
	if err != nil {
		return nil, err
	}

	agentName := strings.TrimSpace(opts.AgentOverride)
	if agentName == "" {
		agentName = strings.TrimSpace(parent.Agent)
	}
	if agentName == "" {
		agentName = e.deps.Config.ActiveAgent
	}
	agCfg, ok := e.deps.Config.Agents[agentName]
	if !ok {
		return nil, fmt.Errorf("unknown agent %q", agentName)
	}

	attachments, err := readAttachments(opts.Attachments)
	if err != nil {
		return nil, err
	}

	base, err := ResolveFollowupBase(parentCtx, parent, &delivery, e.deps.ProjectsFile)
	if err != nil {
		return nil, err
	}

	projects := make([]string, 0, len(base.Repos))
	for _, r := range base.Repos {
		projects = append(projects, r.Project)
	}
	meta, err := st.CreateFollowupRun(feedback, projects, agentName, agCfg.Models.Orchestrator, agCfg.Models.Executor, store.FollowupLink{
		ParentRunID: parent.RunID,
		ChainRootID: chainRoot,
		Seq:         seq,
		ParentSlug:  store.RunSlug(chainRoot),
	})
	if err != nil {
		return nil, fmt.Errorf("create follow-up run: %w", err)
	}
	if profile != store.ProfileStandard {
		meta.Profile = profile
		if err := st.SaveMeta(meta); err != nil {
			return nil, fmt.Errorf("save follow-up profile: %w", err)
		}
	}

	base.RunID = meta.RunID
	base.ChainRootID = chainRoot
	base.Seq = seq
	if err := st.WriteJSONArtifact(meta.RunID, followupBaseArtifact, base); err != nil {
		return nil, fmt.Errorf("write %s: %w", followupBaseArtifact, err)
	}
	if err := st.WriteArtifact(meta.RunID, followupFeedbackArtifact, []byte(renderFeedback(parent.RunID, feedback, attachments))); err != nil {
		return nil, fmt.Errorf("write %s: %w", followupFeedbackArtifact, err)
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
		followup:         &followupState{base: base},
		events:           make(chan Event, 128),
		done:             make(chan Result, 1),
		answersCh:        make(chan *contracts.AnswersReport, 1),
		specDecisionCh:   make(chan SpecDecision, 1),
		deliveryDecision: make(chan DeliveryDecision, 1),
	}
	go sess.runLoop()
	return sess, nil
}

// nextFollowupSeq enforces guardrails.max_followups_per_chain and returns the next 1-based
// position in the chain.
func (e *Engine) nextFollowupSeq(chainRoot string) (int, error) {
	runs, err := e.deps.Store.ListRuns()
	if err != nil {
		return 0, err
	}
	count, maxSeq := 0, 0
	for _, r := range runs {
		if r.IsFollowup() && r.ChainRootID == chainRoot {
			count++
			if r.FollowupSeq > maxSeq {
				maxSeq = r.FollowupSeq
			}
		}
	}
	limit := e.deps.Config.Guardrails.EffectiveMaxFollowupsPerChain()
	if count >= limit {
		return 0, fmt.Errorf("demand %s already has %d follow-up(s) (guardrails.max_followups_per_chain = %d): open a new demand", chainRoot, count, limit)
	}
	return maxSeq + 1, nil
}

// ResolveFollowupBase decides, per delivered repository, where the follow-up resumes from:
// the delivered branch tip (update_branch: commits land on the same branch and its PR
// updates) or the default branch when the delivered branch is already merged (new_branch).
// Deterministic Go, 0 tokens; it never mutates local branches (only refreshes remote refs).
func ResolveFollowupBase(ctx context.Context, parent *store.RunMeta, delivery *contracts.DeliveryReport, pf *config.ProjectsFile) (*contracts.FollowupBase, error) {
	base := &contracts.FollowupBase{SchemaVersion: 1, ParentRunID: parent.RunID}
	for _, rd := range delivery.Repositories {
		if strings.TrimSpace(rd.Branch) == "" {
			continue
		}
		projCfg, ok := pf.Projects[rd.Project]
		if !ok {
			return nil, fmt.Errorf("project @%s of run %s is no longer in projects.yaml", rd.Project, parent.RunID)
		}
		repoDir, err := config.ExpandPath(projCfg.Path)
		if err != nil {
			return nil, fmt.Errorf("expand path for @%s: %w", rd.Project, err)
		}

		localTip, _ := gitops.RefSHA(ctx, repoDir, "refs/heads/"+rd.Branch)
		tip := localTip
		if rd.Pushed {
			remoteTip, ferr := gitops.FetchRemoteBranch(ctx, repoDir, rd.Branch)
			switch {
			case ferr != nil && localTip == "":
				return nil, fmt.Errorf("@%s: delivered branch %s exists neither locally nor on origin: %w", rd.Project, rd.Branch, ferr)
			case ferr == nil && localTip == "":
				tip = remoteTip
			case ferr == nil && remoteTip != localTip:
				return nil, fmt.Errorf("@%s: branch %s diverged (local %s, origin %s): sync it (git pull/push) before the follow-up", rd.Project, rd.Branch, short(localTip), short(remoteTip))
			}
		}
		if tip == "" {
			return nil, fmt.Errorf("@%s: delivered branch %s not found locally", rd.Project, rd.Branch)
		}

		defaultSHA, err := defaultBranchSHA(ctx, repoDir, projCfg.DefaultBranch, rd.Pushed)
		if err != nil {
			return nil, fmt.Errorf("@%s: %w", rd.Project, err)
		}
		merged, err := gitops.IsAncestor(ctx, repoDir, tip, defaultSHA)
		if err != nil {
			return nil, fmt.Errorf("@%s: merge check: %w", rd.Project, err)
		}

		repo := contracts.FollowupRepo{
			Project:      rd.Project,
			ParentBranch: rd.Branch,
			ParentPRURL:  rd.PRURL,
			Pushed:       rd.Pushed,
		}
		if n := len(rd.Commits); n > 0 {
			repo.DiffFrom, repo.DiffTo = rd.Commits[0].SHA, rd.Commits[n-1].SHA
		}
		if merged {
			repo.Mode = contracts.FollowupNewBranch
			repo.BaseSHA = defaultSHA
			repo.ParentPRURL = "" // merged PR: a new one is opened
		} else {
			repo.Mode = contracts.FollowupUpdateBranch
			repo.BaseSHA = tip
			repo.TargetBranch = rd.Branch
			repo.LocalBranch = localTip != ""
			if wt, err := gitops.BranchWorktree(ctx, repoDir, rd.Branch); err != nil {
				return nil, fmt.Errorf("@%s: %w", rd.Project, err)
			} else if wt != "" {
				return nil, fmt.Errorf("@%s: branch %s is checked out at %s; switch that worktree away from it (or remove it) before the follow-up", rd.Project, rd.Branch, wt)
			}
		}
		base.Repos = append(base.Repos, repo)
	}
	if len(base.Repos) == 0 {
		return nil, fmt.Errorf("run %s delivered no branch to adjust", parent.RunID)
	}
	return base, nil
}

func defaultBranchSHA(ctx context.Context, repoDir, branch string, preferRemote bool) (string, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return gitops.RefSHA(ctx, repoDir, "HEAD")
	}
	if preferRemote {
		if sha, err := gitops.FetchRemoteBranch(ctx, repoDir, branch); err == nil {
			return sha, nil
		}
	}
	if sha, err := gitops.RefSHA(ctx, repoDir, "refs/heads/"+branch); err == nil {
		return sha, nil
	}
	return "", fmt.Errorf("default branch %s not found", branch)
}

func short(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}

type attachment struct {
	name      string
	content   string
	truncated bool
}

func readAttachments(paths []string) ([]attachment, error) {
	if len(paths) > followupMaxAttachments {
		return nil, fmt.Errorf("at most %d attachments per follow-up", followupMaxAttachments)
	}
	out := make([]attachment, 0, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read attachment %s: %w", p, err)
		}
		a := attachment{name: filepath.Base(p)}
		if len(data) > followupAttachMaxBytes {
			data = data[len(data)-followupAttachMaxBytes:]
			a.truncated = true
		}
		a.content = strings.ToValidUTF8(string(data), "?")
		out = append(out, a)
	}
	return out, nil
}

func renderFeedback(parentID, feedback string, atts []attachment) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Feedback do operador — follow-up de `%s`\n\n%s\n", parentID, feedback)
	for _, a := range atts {
		fmt.Fprintf(&b, "\n## Anexo: `%s`", a.name)
		if a.truncated {
			fmt.Fprintf(&b, " (últimos %d bytes)", followupAttachMaxBytes)
		}
		b.WriteString("\n\n```text\n")
		b.WriteString(strings.ReplaceAll(a.content, "```", "'''"))
		if !strings.HasSuffix(a.content, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("```\n")
	}
	return b.String()
}

// loadFollowupBase restores the follow-up state of a resumed session from disk.
func (s *RunSession) loadFollowupBase() error {
	if s.followup != nil {
		return nil
	}
	var base contracts.FollowupBase
	raw, err := s.engine.deps.Store.ReadArtifact(s.runID, followupBaseArtifact)
	if err != nil {
		return fmt.Errorf("read %s: %w", followupBaseArtifact, err)
	}
	if err := json.Unmarshal(raw, &base); err != nil {
		return fmt.Errorf("parse %s: %w", followupBaseArtifact, err)
	}
	if err := base.Validate(); err != nil {
		return fmt.Errorf("invalid %s: %w", followupBaseArtifact, err)
	}
	s.followup = &followupState{base: &base}
	return nil
}

// runFollowupPreflight — follow-up PHASE 1 (Go, 0 tokens): 01-context.md with the compact
// parent spec, delivered state, parent diff stat and operator feedback; worktrees of every
// delivered repository at their resolved base (the triage reads the DELIVERED code).
func (s *RunSession) runFollowupPreflight(rs *runState) *runEnd {
	st := s.engine.deps.Store
	if err := s.loadFollowupBase(); err != nil {
		return endWith(store.StateError, err)
	}
	base := s.followup.base
	rs.projects = nil
	for _, r := range base.Repos {
		rs.projects = append(rs.projects, r.Project)
	}

	if rs.resume != nil && rs.resume.contextMD != "" {
		rs.contextMD = rs.resume.contextMD
		s.emit(Event{Type: EventLog, Phase: "preflight", Message: "Resuming follow-up: reusing existing 01-context.md"})
	} else {
		s.transition(store.StatePreflight, "Building follow-up context (Go, 0 tokens)")
		md, err := s.buildFollowupContext(base)
		if err != nil {
			return endWith(s.errorOrCancelledState(err), fmt.Errorf("follow-up preflight: %w", err))
		}
		if err := st.WriteArtifact(s.runID, "01-context.md", []byte(md)); err != nil {
			return endWith(store.StateError, fmt.Errorf("write 01-context.md: %w", err))
		}
		s.emit(Event{Type: EventArtifactWritten, Phase: "preflight", Artifact: "01-context.md"})
		rs.contextMD = md
	}

	rs.policy = ResolveEffectivePolicy(rs.profile, nil, rs.projects, s.engine.deps.ProjectsFile)
	rs.profile = rs.policy.EffectiveProfile
	if rs.policy.LegacyMode {
		s.emit(Event{Type: EventLog, Phase: "preflight", Message: "Policy Engine: legacy policy active for follow-up (@" + strings.Join(rs.policy.LegacyProjects, ", @") + ")"})
	}

	paths, _, err := s.resolveProjectMetadata(rs.projects)
	if err != nil {
		return endWith(store.StateError, err)
	}
	rs.projectPaths = paths

	workDirs, err := s.prepareWorktrees(rs.projects)
	if err != nil {
		return endWith(s.errorOrCancelledState(err), fmt.Errorf("prepare follow-up worktrees: %w", err))
	}
	rs.workDirs = workDirs
	return nil
}

func (s *RunSession) buildFollowupContext(base *contracts.FollowupBase) (string, error) {
	st := s.engine.deps.Store
	var b strings.Builder
	fmt.Fprintf(&b, "# BitRail Follow-up Context — `%s`\n\n", s.runID)
	fmt.Fprintf(&b, "- **Run pai:** `%s` (raiz da cadeia: `%s`, follow-up #%d)\n", base.ParentRunID, base.ChainRootID, base.Seq)
	b.WriteString("- **Regra:** a entrega da run pai já foi feita; trate SOMENTE o feedback abaixo.\n\n")

	b.WriteString("## Spec da run pai (compacta)\n\n")
	if raw, err := st.ReadArtifact(base.ParentRunID, "05-spec.json"); err == nil {
		var sp contracts.Spec
		if json.Unmarshal(raw, &sp) == nil {
			b.WriteString(truncateRunes(compactParentSpec(&sp), followupParentSpecMaxRune))
		}
	} else {
		b.WriteString("_(05-spec.json da run pai indisponível)_\n")
	}

	b.WriteString("\n## Estado entregue por repositório\n\n")
	for _, r := range base.Repos {
		fmt.Fprintf(&b, "### `@%s`\n- Modo: `%s` | base: `%s`", r.Project, r.Mode, short(r.BaseSHA))
		if r.TargetBranch != "" {
			fmt.Fprintf(&b, " | branch: `%s`", r.TargetBranch)
		}
		if r.ParentPRURL != "" {
			fmt.Fprintf(&b, " | PR: %s", r.ParentPRURL)
		}
		b.WriteByte('\n')
		if r.Mode == contracts.FollowupNewBranch {
			b.WriteString("- A branch entregue já foi mergeada: o código entregue está na branch padrão.\n")
		}
		if r.DiffFrom != "" {
			projCfg := s.engine.deps.ProjectsFile.Projects[r.Project]
			if repoDir, err := config.ExpandPath(projCfg.Path); err == nil {
				if stat, err := gitops.DiffStatRange(s.ctx, repoDir, r.DiffFrom, r.DiffTo); err == nil && stat != "" {
					b.WriteString("- Arquivos alterados pela run pai:\n\n```text\n" + stat + "\n```\n")
				}
			}
		}
		if checks := sortedCheckCommands(s.engine.deps.ProjectsFile.Projects[r.Project].Checks); len(checks) > 0 {
			b.WriteString("- Checks do Gate 1: `" + strings.Join(checks, "`, `") + "`\n")
		}
		b.WriteByte('\n')
	}

	fb, err := st.ReadArtifact(s.runID, followupFeedbackArtifact)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", followupFeedbackArtifact, err)
	}
	b.WriteString("## Relato do operador (fonte da verdade desta run)\n\n")
	b.Write(fb)
	return b.String(), nil
}

func compactParentSpec(sp *contracts.Spec) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- **Título:** %s (`%s`)\n- **Objetivo:** %s\n", sp.Title, sp.CommitType, sp.Objective)
	for _, c := range sp.Constraints {
		fmt.Fprintf(&b, "- **Restrição:** %s\n", c)
	}
	for _, cp := range sp.ChangePlan {
		fmt.Fprintf(&b, "- **ChangePlan `@%s`:**", cp.Project)
		for _, f := range cp.Files {
			fmt.Fprintf(&b, " `%s`", f.Path)
		}
		b.WriteByte('\n')
	}
	for _, d := range sp.DoneWhen {
		fmt.Fprintf(&b, "- **Done when:** %s\n", d)
	}
	return b.String()
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "\n…(truncado)\n"
}

// runTriage — follow-up PHASE 2 (Orchestrator, read-only) -> 05-delta-spec.json, converted in
// Go into 05-spec.json/05-spec.md and approved through the regular spec checkpoint.
func (s *RunSession) runTriage(rs *runState) *runEnd {
	st := s.engine.deps.Store
	base := s.followup.base

	if rp := rs.resume; rp != nil && rp.spec != nil {
		rs.spec, rs.specMD = rp.spec, rp.specMD
		if rp.executionStarted {
			s.emit(Event{Type: EventLog, Phase: "spec", Message: "Resuming follow-up: reusing approved triage spec"})
			return nil
		}
		rs.reuseLoadedSpec = true
	}

	var revision string
	for {
		var delta *contracts.DeltaSpec
		if !rs.reuseLoadedSpec {
			s.transition(store.StateSpec, "Triage: mapping operator feedback to surgical items (read-only)")
			var end *runEnd
			delta, end = s.runTriageAgent(rs, revision)
			if end != nil {
				return end
			}
			spec := delta.ToSpec(contracts.FollowupSpecInput{RunID: s.runID, Seq: base.Seq, Parent: s.parentSpec(), ParentRunID: base.ParentRunID})
			if spec == nil {
				for _, it := range delta.NewScopeItems() {
					s.emit(Event{Type: EventLog, Phase: "spec", Message: fmt.Sprintf("[%s] novo escopo (abra uma nova demanda): %s", it.ID, it.Summary)})
				}
				s.emit(Event{Type: EventLog, Phase: "spec", Message: "Triage: nenhum item executável neste follow-up"})
				s.removeWorktrees(rs.projects, rs.workDirs)
				return &runEnd{state: store.StateDone}
			}
			if err := spec.Validate(); err != nil {
				return endWith(store.StateError, fmt.Errorf("follow-up spec: %w", err))
			}
			rs.spec = spec
			rs.specMD = spec.RenderMarkdown()
			if err := st.WriteJSONArtifact(s.runID, "05-spec.json", spec); err != nil {
				return endWith(store.StateError, fmt.Errorf("write 05-spec.json: %w", err))
			}
			s.emit(Event{Type: EventArtifactWritten, Phase: "spec", Artifact: "05-spec.json"})
			if err := st.WriteArtifact(s.runID, "05-spec.md", []byte(rs.specMD)); err != nil {
				return endWith(store.StateError, fmt.Errorf("write 05-spec.md: %w", err))
			}
			s.emit(Event{Type: EventArtifactWritten, Phase: "spec", Artifact: "05-spec.md"})

			if rs.profile == store.ProfileFast && len(delta.Questions) == 0 && countPlanFiles(spec) <= s.engine.deps.Config.Guardrails.EffectiveFastMaxChangedFiles() {
				s.emit(Event{Type: EventLog, Phase: "spec", Message: "FAST follow-up: triage within low-risk bounds — auto-approved"})
				return nil
			}
		}
		rs.reuseLoadedSpec = false

		s.transition(store.StateAwaitingSpecApproval, "Waiting for human approval of the follow-up triage")
		s.emit(Event{Type: EventAwaitingHuman, Phase: "spec", Artifact: "05-spec.md", Message: "Approve, revise, or cancel the follow-up items (05-spec.md)"})
		var dec SpecDecision
		select {
		case dec = <-s.specDecisionCh:
		case <-s.ctx.Done():
			return endWith(store.StateCancelled, s.ctx.Err())
		}
		switch dec.normalizedAction() {
		case "approve":
			return nil
		case "revise":
			revision = strings.TrimSpace(dec.Feedback)
		default:
			s.removeWorktrees(rs.projects, rs.workDirs)
			return endWith(store.StateCancelled, nil)
		}
	}
}

func (s *RunSession) runTriageAgent(rs *runState, revision string) (*contracts.DeltaSpec, *runEnd) {
	st := s.engine.deps.Store
	base := s.followup.base
	composed, err := rs.composer.Compose(skills.ComposeOptions{Phase: "triage", PhaseOnly: true})
	skillMD := composed.Render()
	if err != nil || len(composed.Entries) == 0 {
		// Homes initialized before M23 lack phases/triage.md: use the embedded skill.
		embedded, rerr := templates.FS.ReadFile("skills/phases/triage.md")
		if rerr != nil {
			return nil, endWith(store.StateError, fmt.Errorf("triage skill: %w", err))
		}
		skillMD = string(embedded)
		composed = skills.ComposedSkills{Entries: []skills.SkillEntry{{Layer: "phase", RelPath: "phases/triage.md", Content: skillMD}}}
	}

	prompt := buildTriagePrompt(skillMD, s.runID, base.ParentRunID, rs.contextMD, rs.workDirs, revision)
	if end := s.checkPreInvocationBudget("triage", len(prompt)); end != nil {
		return nil, end
	}
	rt := s.resolvePhaseRoute("triage", agents.RoleOrchestrator)
	before := s.snapshotWorktrees(rs.projects, rs.workDirs)
	delta, res, err := agents.RunJSON(
		s.ctx,
		rt.runner,
		agents.Request{
			Prompt:        prompt,
			Role:          rt.role,
			Mode:          agents.ModeReadOnly,
			ModelOverride: rt.modelOverride,
			Effort:        rt.effort,
			Ephemeral:     true,
			JSONSchema:    s.nativeSchema(contracts.DeltaSpecJSONSchema),
			WorkDir:       s.firstWorkDir(rs),
			AddDirs:       mapValuesSorted(rs.workDirs),
			Timeout:       rt.timeout,
			MaxBudgetUSD:  s.remainingCostBudgetUSD(),
		},
		func(d *contracts.DeltaSpec) error { return d.Validate(rs.projects) },
		s.jsonOptions("triage", composed),
	)
	s.recordUsageRouted("triage", "", rt, res)
	if err != nil {
		return nil, endWith(s.errorOrCancelledState(err), fmt.Errorf("triage: %w", err))
	}
	if mutated := s.detectWorktreeMutation(rs.projects, rs.workDirs, before); mutated != "" {
		return nil, endWith(store.StateError, fmt.Errorf("read-only violation: triage modified worktree @%s", mutated))
	}
	delta.RunID = s.runID
	delta.ParentRunID = base.ParentRunID
	if err := st.WriteJSONArtifact(s.runID, deltaSpecArtifact, delta); err != nil {
		return nil, endWith(store.StateError, fmt.Errorf("write %s: %w", deltaSpecArtifact, err))
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "spec", Artifact: deltaSpecArtifact})
	return delta, nil
}

func (s *RunSession) firstWorkDir(rs *runState) string {
	for _, p := range rs.projects {
		if d := rs.workDirs[p]; d != "" {
			return d
		}
	}
	return firstValue(rs.workDirs)
}

func (s *RunSession) parentSpec() *contracts.Spec {
	raw, err := s.engine.deps.Store.ReadArtifact(s.followup.base.ParentRunID, "05-spec.json")
	if err != nil {
		return nil
	}
	var sp contracts.Spec
	if json.Unmarshal(raw, &sp) != nil {
		return nil
	}
	return &sp
}

func countPlanFiles(sp *contracts.Spec) int {
	n := 0
	for _, cp := range sp.ChangePlan {
		n += len(cp.Files)
	}
	return n
}

// removeWorktrees best-effort removes follow-up worktrees of projects that will not be
// delivered (triage without executable items, cancellation, or projects not in the plan).
func (s *RunSession) removeWorktrees(projects []string, workDirs map[string]string) {
	if !s.engine.deps.Config.Guardrails.UseGitWorktree {
		return
	}
	for _, p := range projects {
		wt := workDirs[p]
		if wt == "" {
			continue
		}
		projCfg := s.engine.deps.ProjectsFile.Projects[p]
		repoDir, err := config.ExpandPath(projCfg.Path)
		if err != nil || wt == repoDir {
			continue
		}
		if err := gitops.RemoveWorktree(context.Background(), repoDir, wt); err != nil {
			s.emit(Event{Type: EventLog, Phase: "delivery", Project: p, Message: "Could not remove unused follow-up worktree: " + err.Error()})
		}
	}
}

// unusedFollowupProjects returns delivered projects that the triage left out of the plan.
func unusedFollowupProjects(all, execOrder []string) []string {
	used := make(map[string]bool, len(execOrder))
	for _, p := range execOrder {
		used[p] = true
	}
	var out []string
	for _, p := range all {
		if !used[p] {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func buildTriagePrompt(skillMD, runID, parentRunID, contextMD string, workDirs map[string]string, revision string) string {
	var b strings.Builder
	b.WriteString(skillMD)
	fmt.Fprintf(&b, "\n\n---\n\nRUN_ID: `%s`\nPARENT_RUN_ID: `%s`\n\n## Diretórios de trabalho (código entregue, somente leitura)\n", runID, parentRunID)
	keys := make([]string, 0, len(workDirs))
	for k := range workDirs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "- `@%s`: `%s`\n", k, workDirs[k])
	}
	b.WriteString("\n---\n\n# 01-context.md (follow-up)\n\n")
	b.WriteString(contextMD)
	if r := strings.TrimSpace(revision); r != "" {
		b.WriteString("\n\n---\n\n# REVISÃO DO OPERADOR\nO operador revisou a triagem anterior. Refaça os itens aplicando estas instruções (elas prevalecem):\n\n")
		b.WriteString(r)
		b.WriteByte('\n')
	}
	return b.String()
}

// followupLandmines turns `bug` items of the triage into deterministic area landmines (M24):
// only areas that already exist and whose globs match the item's files are touched — no area
// is invented. Each item yields at most one landmine.
func (s *RunSession) followupLandmines(rs *runState) []contracts.MemoryUpdate {
	raw, err := s.engine.deps.Store.ReadArtifact(s.runID, deltaSpecArtifact)
	if err != nil {
		return nil
	}
	var delta contracts.DeltaSpec
	if json.Unmarshal(raw, &delta) != nil {
		return nil
	}
	var out []contracts.MemoryUpdate
	for _, it := range delta.Items {
		if it.Kind != contracts.DeltaKindBug || strings.TrimSpace(it.RootCauseHypothesis) == "" {
			continue
		}
		workDir := rs.workDirs[it.Project]
		if workDir == "" {
			continue
		}
		files := make([]string, 0, len(it.Files))
		for _, f := range it.Files {
			files = append(files, f.Path)
		}
		areas := preflight.AreasForFiles(workDir, files, 1)
		if len(areas) == 0 {
			continue
		}
		verify := "revisar " + strings.Join(files, ", ")
		if len(it.Verify) > 0 {
			verify = "`" + strings.Join(it.Verify, "`, `") + "`"
		}
		content := fmt.Sprintf("- **Gatilho:** %s → **Efeito:** %s (causa: %s) → **Verificar:** %s",
			"`"+strings.Join(files, "`, `")+"`", it.Summary, it.RootCauseHypothesis, verify)
		out = append(out, contracts.MemoryUpdate{
			Project:     it.Project,
			File:        contracts.AreaFile(areas[0]),
			Action:      "append_landmine",
			SectionOrID: contracts.LandmineHeading,
			Content:     content,
			Reason:      fmt.Sprintf("defeito escapado da run %s (follow-up %s, item %s)", s.followup.base.ParentRunID, s.runID, it.ID),
		})
	}
	return out
}
