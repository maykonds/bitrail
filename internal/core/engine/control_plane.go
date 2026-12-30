package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"bitrail/internal/adapters"
	"bitrail/internal/core/bus"
	"bitrail/internal/core/critic"
	"bitrail/internal/core/gates"
	"bitrail/internal/core/memory"
	"bitrail/internal/core/repo"
	"bitrail/internal/core/router"
	"bitrail/internal/core/session"
	"bitrail/internal/core/worktree"
	"bitrail/internal/store"
)

// Options wires the dependencies of the decoupled BitRail Control Plane.
// Strictly UI-agnostic: zero Bubble Tea or HTTP dependencies here.
type Options struct {
	GlobalConfig    *repo.GlobalConfig
	Store           *store.Store
	Bus             *bus.Bus
	Adapters        *adapters.Registry
	Worktrees       *worktree.Manager
	Sessions        *session.Manager
	GateRunner      gates.CommandRunner
	CriticRunner    critic.Runner
	ArchitectRunner critic.Runner
	LibrarianRunner memory.LibrarianRunner
	Notifier        Notifier
	LogsDir         string
	MaxConcurrent   int
}

// PlanPreview is the zero-token pre-flight preview displayed before/during dispatch (RF-01 + RF-02).
type PlanPreview struct {
	Prompt         string                 `json:"prompt"`
	Projects       []router.TargetProject `json:"projects"`
	Health         []*repo.HealthStatus   `json:"health"`
	NeedsBootstrap bool                   `json:"needs_bootstrap"`
	Plan           *router.ExecutionPlan  `json:"plan"`
	SummaryOneLine string                 `json:"summary_one_line"`
}

// SubmitRequest submits a new demand to the Control Plane.
type SubmitRequest struct {
	Prompt        string
	Agent         string
	Override      *router.Override
	AutoBootstrap bool
	AutoApprove   bool
	Cols          int
	Rows          int
}

type activeDemand struct {
	demand      *store.Demand
	plan        *router.ExecutionPlan
	projects    []router.TargetProject
	primaryProj router.TargetProject
	extraDirs   []string
	workDirs    map[string]string // alias -> worktree/repo dir
	cancel      context.CancelFunc
	approvalCh  chan bool
}

// ControlPlane orchestrates demands, concurrency slots, worktrees, PTY sessions,
// verification gates, blind critic, and post-demand memory sync.
type ControlPlane struct {
	cfg             *repo.GlobalConfig
	store           *store.Store
	bus             *bus.Bus
	adapters        *adapters.Registry
	worktrees       *worktree.Manager
	sessions        *session.Manager
	gateRunner      gates.CommandRunner
	criticRunner    critic.Runner
	architectRunner critic.Runner
	librarianRunner memory.LibrarianRunner
	notifier        Notifier
	sem             chan struct{}

	mu     sync.RWMutex
	active map[string]*activeDemand
}

// New constructs a ControlPlane with safe defaults for any nil collaborators.
func New(opts Options) (*ControlPlane, error) {
	if opts.Store == nil {
		return nil, errors.New("store is required")
	}
	if opts.GlobalConfig == nil {
		opts.GlobalConfig, _ = repo.LoadGlobalConfig("")
	}
	if opts.Bus == nil {
		opts.Bus = bus.New()
	}
	if opts.Adapters == nil {
		opts.Adapters = adapters.NewRegistry(opts.GlobalConfig)
	}
	if opts.Worktrees == nil {
		opts.Worktrees = worktree.NewManager(opts.GlobalConfig.WorktreeBase, nil)
	}
	logsDir := opts.LogsDir
	if logsDir == "" {
		logsDir = filepath.Join(repo.DefaultConfigDir(), "logs")
	}
	if opts.Sessions == nil {
		opts.Sessions = session.NewManager(opts.Bus, opts.Store, logsDir, parseDetachByte(opts.GlobalConfig.DetachKey))
	}
	if opts.GateRunner == nil {
		opts.GateRunner = gates.ShellRunner{}
	}
	if opts.CriticRunner == nil {
		opts.CriticRunner = critic.ExecRunner{}
	}
	if opts.ArchitectRunner == nil {
		opts.ArchitectRunner = critic.ExecRunner{}
	}
	if opts.LibrarianRunner == nil {
		opts.LibrarianRunner = memory.ExecLibrarianRunner{}
	}
	maxConc := opts.MaxConcurrent
	if maxConc <= 0 {
		maxConc = opts.GlobalConfig.MaxConcurrent
	}
	if maxConc <= 0 {
		maxConc = 4
	}

	// Reconcile any non-terminal demands left over from a previous bitrail process.
	_, _ = opts.Store.ReconcileOrphanedDemands(context.Background())

	return &ControlPlane{
		cfg:             opts.GlobalConfig,
		store:           opts.Store,
		bus:             opts.Bus,
		adapters:        opts.Adapters,
		worktrees:       opts.Worktrees,
		sessions:        opts.Sessions,
		gateRunner:      opts.GateRunner,
		criticRunner:    opts.CriticRunner,
		architectRunner: opts.ArchitectRunner,
		librarianRunner: opts.LibrarianRunner,
		notifier:        opts.Notifier,
		sem:             make(chan struct{}, maxConc),
		active:          make(map[string]*activeDemand),
	}, nil
}

// Bus returns the Control Plane EventBus for thin clients (TUI, HTTP/SSE server).
func (cp *ControlPlane) Bus() *bus.Bus { return cp.bus }

// GlobalConfig returns the active global BitRail configuration.
func (cp *ControlPlane) GlobalConfig() *repo.GlobalConfig { return cp.cfg }

// Sessions returns the underlying PTY SessionManager.
func (cp *ControlPlane) Sessions() *session.Manager { return cp.sessions }

// Worktrees returns the underlying WorktreeManager.
func (cp *ControlPlane) Worktrees() *worktree.Manager { return cp.worktrees }

// PreviewPlan runs zero-token RF-01 HealthCheck + RF-02 Auto-Triage for prompt.
func (cp *ControlPlane) PreviewPlan(prompt string, ov *router.Override) (*PlanPreview, error) {
	mentions := repo.ParseProjectMentions(prompt)
	var targets []router.TargetProject
	var healthList []*repo.HealthStatus
	needsBootstrap := false

	for _, m := range mentions {
		alias, path, ok := cp.cfg.ResolveProject(m)
		if !ok {
			return nil, fmt.Errorf("unknown project @%s (register via `br scan` or `br add`)", m)
		}
		h := repo.HealthCheck(path)
		healthList = append(healthList, h)
		if !h.Healthy {
			needsBootstrap = true
		}
		cfg := h.Config
		if cfg == nil {
			cfg = repo.DetectConfig(context.Background(), path)
		}
		targets = append(targets, router.TargetProject{Alias: alias, Path: path, Config: cfg})
	}

	if len(targets) == 0 {
		cwd, _ := os.Getwd()
		h := repo.HealthCheck(cwd)
		healthList = append(healthList, h)
		if !h.Healthy {
			needsBootstrap = true
		}
		cfg := h.Config
		if cfg == nil {
			cfg = repo.DetectConfig(context.Background(), cwd)
		}
		targets = append(targets, router.TargetProject{Alias: filepath.Base(cwd), Path: cwd, Config: cfg})
	}

	plan := router.Plan(router.TriageRequest{Prompt: prompt, Projects: targets})
	if ov != nil {
		plan = plan.ApplyOverride(*ov)
	}
	return &PlanPreview{
		Prompt:         prompt,
		Projects:       targets,
		Health:         healthList,
		NeedsBootstrap: needsBootstrap,
		Plan:           plan,
		SummaryOneLine: plan.FormatOneLine(),
	}, nil
}

// Submit creates and starts a demand asynchronously on the Control Plane.
func (cp *ControlPlane) Submit(parentCtx context.Context, req SubmitRequest) (*store.Demand, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, errors.New("prompt is required")
	}
	preview, err := cp.PreviewPlan(req.Prompt, req.Override)
	if err != nil {
		return nil, err
	}

	agentName := strings.TrimSpace(req.Agent)
	if agentName == "" {
		agentName = cp.cfg.DefaultAgent
	}
	if _, err := cp.adapters.Get(agentName); err != nil {
		return nil, err
	}

	projAliases := make([]string, 0, len(preview.Projects))
	extraDirs := make([]string, 0, max(0, len(preview.Projects)-1))
	for i, tp := range preview.Projects {
		projAliases = append(projAliases, tp.Alias)
		if i > 0 {
			extraDirs = append(extraDirs, tp.Path)
		}
	}

	planBytes, _ := json.Marshal(preview.Plan)
	demandID := time.Now().UTC().Format("20060102-150405") + "-" + uuid.NewString()[:4]
	demand := &store.Demand{
		ID:       demandID,
		Prompt:   req.Prompt,
		Projects: projAliases,
		Lane:     string(preview.Plan.Lane),
		Agent:    agentName,
		Phase:    store.PhaseQueued,
		PlanJSON: string(planBytes),
	}
	if err := cp.store.CreateDemand(parentCtx, demand); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(parentCtx)
	ad := &activeDemand{
		demand:      demand,
		plan:        preview.Plan,
		projects:    preview.Projects,
		primaryProj: preview.Projects[0],
		extraDirs:   extraDirs,
		workDirs:    make(map[string]string, len(preview.Projects)),
		cancel:      cancel,
		approvalCh:  make(chan bool, 1),
	}

	cp.mu.Lock()
	cp.active[demandID] = ad
	cp.mu.Unlock()

	cp.publishAndRecord(bus.Event{
		Type:     bus.EventDemandCreated,
		DemandID: demandID,
		Project:  ad.primaryProj.Alias,
		Phase:    string(store.PhaseQueued),
		Message:  preview.SummaryOneLine,
	})

	go cp.runDemand(ctx, ad, req, preview.NeedsBootstrap)
	return demand, nil
}

// Approve releases a demand paused at awaiting_approval.
func (cp *ControlPlane) Approve(demandID string) error {
	cp.mu.RLock()
	ad, ok := cp.active[demandID]
	cp.mu.RUnlock()
	if !ok {
		return fmt.Errorf("demand %q is not active", demandID)
	}
	select {
	case ad.approvalCh <- true:
		return nil
	default:
		return nil
	}
}

// CancelDemand cancels an active demand and kills its live PTY session process group.
func (cp *ControlPlane) CancelDemand(demandID string) error {
	cp.mu.RLock()
	ad, ok := cp.active[demandID]
	cp.mu.RUnlock()
	if !ok {
		return fmt.Errorf("demand %q is not active", demandID)
	}
	ad.cancel()
	wait, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cp.sessions.WaitForDemand(wait, demandID)
	return nil
}

// Shutdown terminates all active PTY sessions cleanly before process exit so no zombie
// processes or stale "executing" rows remain in SQLite.
func (cp *ControlPlane) Shutdown() {
	cp.mu.RLock()
	ids := make([]string, 0, len(cp.active))
	for id := range cp.active {
		ids = append(ids, id)
	}
	cp.mu.RUnlock()
	for _, id := range ids {
		_ = cp.CancelDemand(id)
	}
	_, _ = cp.store.ReconcileOrphanedDemands(context.Background())
}

// HasLiveSession reports whether demandID currently has a running PTY session in memory.
func (cp *ControlPlane) HasLiveSession(demandID string) bool {
	sess, ok := cp.sessions.LatestForDemand(demandID)
	if !ok {
		return false
	}
	select {
	case <-sess.Done():
		return false
	default:
		return true
	}
}

// ResumeDemand relaunches an interactive PTY session for a previously stopped/completed
// demand using its persisted native_session_id (when available).
func (cp *ControlPlane) ResumeDemand(parentCtx context.Context, demandID string, cols, rows int) error {
	if cp.HasLiveSession(demandID) {
		return nil
	}
	d, err := cp.store.GetDemand(parentCtx, demandID)
	if err != nil {
		return fmt.Errorf("demand %q not found", demandID)
	}
	prevSess, err := cp.store.LatestSessionForDemand(parentCtx, demandID, "")
	if err != nil || strings.TrimSpace(prevSess.NativeSessionID) == "" {
		return fmt.Errorf("demanda %s encerrada (sem session_id nativo para retomar)", demandID)
	}

	adapter, err := cp.adapters.Get(d.Agent)
	if err != nil {
		return err
	}
	workDir := d.WorktreePath
	if workDir == "" {
		workDir = prevSess.WorkDir
	}
	if workDir == "" || !dirExists(workDir) {
		if len(d.Projects) > 0 {
			if _, p, ok := cp.cfg.ResolveProject(d.Projects[0]); ok {
				workDir = p
			}
		}
	}

	spec, err := adapter.BuildCommand(adapters.LaunchRequest{
		Role:            router.RoleExecutor,
		Lane:            router.Lane(d.Lane),
		ReadOnly:        router.Lane(d.Lane) == router.LaneInspect,
		WorkDir:         workDir,
		ResumeSessionID: prevSess.NativeSessionID,
	})
	if err != nil {
		return err
	}

	d.Phase = store.PhaseExecuting
	d.NeedsInput = false
	d.FinishedAt = nil
	d.ErrorMsg = ""
	_ = cp.store.UpdateDemand(context.Background(), d)

	ctx, cancel := context.WithCancel(parentCtx)
	ad := &activeDemand{
		demand: d,
		cancel: cancel,
	}
	cp.mu.Lock()
	cp.active[demandID] = ad
	cp.mu.Unlock()

	_, err = cp.sessions.Start(ctx, session.StartSpec{
		DemandID:    demandID,
		Role:        string(router.RoleExecutor),
		Agent:       d.Agent,
		Model:       spec.Model,
		Binary:      spec.Binary,
		Args:        spec.Args,
		WorkDir:     workDir,
		AssignedSID: prevSess.NativeSessionID,
		Cols:        cols,
		Rows:        rows,
		OnExit: func(sess *session.ManagedSession, _ int, _ error) {
			switch {
			case ctx.Err() != nil || errors.Is(sess.Result(), context.Canceled):
				cp.finishDemand(ad, store.PhaseCancelled, "resumed session cancelled")
			case sess.Result() != nil:
				cp.finishDemand(ad, store.PhaseFailed, sess.Result().Error())
			default:
				cp.finishDemand(ad, store.PhaseDone, "resumed session exited")
			}
			cp.mu.Lock()
			delete(cp.active, demandID)
			cp.mu.Unlock()
			cancel()
		},
	})
	if err != nil {
		cp.mu.Lock()
		delete(cp.active, demandID)
		cp.mu.Unlock()
		cancel()
		cp.finishDemand(ad, store.PhaseFailed, err.Error())
		return err
	}
	return nil
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// AttachSession attaches stdin/stdout directly to the active PTY session of demandID (RF-04).
func (cp *ControlPlane) AttachSession(ctx context.Context, demandID string, stdin io.Reader, stdout io.Writer) error {
	sess, ok := cp.sessions.LatestForDemand(demandID)
	if !ok {
		return fmt.Errorf("no live session for demand %q", demandID)
	}
	return cp.sessions.Attach(ctx, sess.ID, stdin, stdout)
}

// ResizeSession resizes the live PTY for demandID.
func (cp *ControlPlane) ResizeSession(demandID string, cols, rows int) error {
	sess, ok := cp.sessions.LatestForDemand(demandID)
	if !ok {
		return nil
	}
	return cp.sessions.Resize(sess.ID, cols, rows)
}

// TailDemand returns visible rows from the active or most recent terminal screen.
func (cp *ControlPlane) TailDemand(demandID string, maxLines int) []string {
	if sess, ok := cp.sessions.LatestForDemand(demandID); ok {
		return sess.Tail(maxLines)
	}
	return nil
}

// ListDemands returns persisted demands newest-first.
func (cp *ControlPlane) ListDemands(ctx context.Context, limit int) ([]*store.Demand, error) {
	return cp.store.ListDemands(ctx, limit)
}

// GetDemand fetches a demand by ID.
func (cp *ControlPlane) GetDemand(ctx context.Context, demandID string) (*store.Demand, error) {
	return cp.store.GetDemand(ctx, demandID)
}

// DeleteDemand removes an inactive demand record from SQLite (native CLI transcripts are kept).
func (cp *ControlPlane) DeleteDemand(ctx context.Context, demandID string) (bool, error) {
	if demandID == "" {
		return false, nil
	}
	cp.mu.Lock()
	_, isActive := cp.active[demandID]
	cp.mu.Unlock()
	if isActive || cp.HasLiveSession(demandID) {
		return false, fmt.Errorf("demanda %s ainda está em execução; cancele (x) antes de remover", demandID)
	}
	return cp.store.DeleteDemand(ctx, demandID)
}

// CleanupWorktree removes a demand's worktree safely (blocked if uncommitted changes unless force=true).
func (cp *ControlPlane) CleanupWorktree(ctx context.Context, demandID string, force bool) error {
	d, err := cp.store.GetDemand(ctx, demandID)
	if err != nil {
		return err
	}
	if d.WorktreePath == "" || len(d.Projects) == 0 {
		return nil
	}
	_, repoPath, ok := cp.cfg.ResolveProject(d.Projects[0])
	if !ok {
		repoPath = filepath.Dir(filepath.Dir(filepath.Dir(d.WorktreePath)))
	}
	var exempt []string
	if cfg, _, _ := repo.LoadRepoConfig(repoPath); cfg != nil {
		exempt = cfg.Worktree.ScopeExempt
	}
	return cp.worktrees.SafeRemove(ctx, repoPath, d.WorktreePath, exempt, force)
}

func (cp *ControlPlane) runDemand(ctx context.Context, ad *activeDemand, req SubmitRequest, needsBootstrap bool) {
	defer func() {
		cp.mu.Lock()
		delete(cp.active, ad.demand.ID)
		cp.mu.Unlock()
		ad.cancel()
	}()

	select {
	case cp.sem <- struct{}{}:
		defer func() { <-cp.sem }()
	case <-ctx.Done():
		cp.finishDemand(ad, store.PhaseCancelled, "cancelled while queued")
		return
	}

	// Phase 1: RF-01 Auto-Bootstrap for any uninitialized target repository
	if needsBootstrap && req.AutoBootstrap {
		cp.setPhase(ad, store.PhaseBootstrapping, false, "auto-bootstrapping repositories (.bitrail/config.yaml + AGENTS.md)")
		for i := range ad.projects {
			if !repo.HealthCheck(ad.projects[i].Path).Healthy {
				res, err := repo.Bootstrap(ctx, ad.projects[i].Path, repo.BootstrapOptions{})
				if err != nil {
					cp.finishDemand(ad, store.PhaseFailed, fmt.Sprintf("bootstrap @%s failed: %v", ad.projects[i].Alias, err))
					return
				}
				ad.projects[i].Config = res.Config
			}
		}
		ad.primaryProj = ad.projects[0]
	}

	// Phase 2: RF-02 Triage confirmation
	cp.setPhase(ad, store.PhaseTriaging, false, ad.plan.FormatOneLine())

	// Phase 3: Legacy mapping / Cross shared contract preparation
	if ad.plan.LegacyImpactMap {
		cp.setPhase(ad, store.PhaseMapping, false, "legacy-impact-map active for @"+ad.primaryProj.Alias)
	}

	adapter, err := cp.adapters.Get(ad.demand.Agent)
	if err != nil {
		cp.finishDemand(ad, store.PhaseFailed, err.Error())
		return
	}

	var sharedContract string
	if ad.plan.Lane == router.LaneCross && len(ad.projects) >= 2 {
		cp.setPhase(ad, store.PhaseMapping, false, fmt.Sprintf("generating shared interface contract for %d repositories", len(ad.projects)))
		sharedContract = cp.generateCrossContract(ctx, ad, adapter)
	}

	// Phase 4: Human approval checkpoint for plan/cross lanes when not auto-approved
	if !req.AutoApprove && (ad.plan.Lane == router.LanePlan || ad.plan.Lane == router.LaneCross) {
		cp.setPhase(ad, store.PhaseAwaitingApproval, true, "awaiting plan approval: "+ad.plan.FormatOneLine())
		cp.notify("BitRail Approval Needed", fmt.Sprintf("%s (%s)", ad.primaryProj.Alias, ad.plan.Lane))
		select {
		case approved := <-ad.approvalCh:
			if !approved {
				cp.finishDemand(ad, store.PhaseCancelled, "rejected at approval checkpoint")
				return
			}
		case <-ctx.Done():
			cp.finishDemand(ad, store.PhaseCancelled, "cancelled awaiting approval")
			return
		}
	}

	// Phase 5: RF-03 Git Worktree allocation (single repo or all repos in cross lane)
	for i, tp := range ad.projects {
		if ad.plan.UseWorktree {
			wtID := ad.demand.ID
			if len(ad.projects) > 1 {
				wtID = ad.demand.ID + "-" + tp.Alias
			}
			alloc, err := cp.worktrees.Allocate(ctx, wtID, tp.Path, tp.Config)
			if err != nil {
				cp.finishDemand(ad, store.PhaseFailed, fmt.Sprintf("worktree allocate @%s: %v", tp.Alias, err))
				return
			}
			ad.workDirs[tp.Alias] = alloc.WorktreePath
			if i == 0 {
				ad.demand.WorktreePath = alloc.WorktreePath
				ad.demand.Branch = alloc.Branch
				_ = cp.store.UpdateDemand(context.Background(), ad.demand)
			}
		} else {
			ad.workDirs[tp.Alias] = tp.Path
		}
	}

	// Phase 6: RF-04 Live PTY Execution (single repo or parallel workers in cross lane)
	var sessionsByRepo map[string]*session.ManagedSession
	if ad.plan.Lane == router.LaneCross && len(ad.projects) >= 2 {
		cp.setPhase(ad, store.PhaseExecuting, false, fmt.Sprintf("running %d parallel cross-repo workers", len(ad.projects)))
		sessionsByRepo, err = cp.executeCrossWorkers(ctx, ad, adapter, req, sharedContract)
	} else {
		workDir := ad.workDirs[ad.primaryProj.Alias]
		cp.setPhase(ad, store.PhaseExecuting, false, fmt.Sprintf("running %s in %s", ad.demand.Agent, workDir))
		var sess *session.ManagedSession
		sess, err = cp.executeSingleWorker(ctx, ad, ad.primaryProj, workDir, ad.extraDirs, ad.demand.Prompt, adapter, req)
		if sess != nil {
			sessionsByRepo = map[string]*session.ManagedSession{ad.primaryProj.Alias: sess}
		}
	}
	if err != nil || ctx.Err() != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			cp.finishDemand(ad, store.PhaseCancelled, "cancelled during execution")
			return
		}
		cp.finishDemand(ad, store.PhaseFailed, err.Error())
		return
	}

	// Phase 7: RF-05 Verification Gates with Circuit Breaker + Resume via session_id
	if ad.plan.GatesEnabled {
		for _, tp := range ad.projects {
			if tp.Config == nil || len(tp.Config.Gates.Commands) == 0 {
				continue
			}
			workDir := ad.workDirs[tp.Alias]
			cp.setPhase(ad, store.PhaseVerifying, false, fmt.Sprintf("running %d gate(s) on @%s", len(tp.Config.Gates.Commands), tp.Alias))
			var nativeSID string
			if s := sessionsByRepo[tp.Alias]; s != nil {
				nativeSID = s.NativeSessionID()
			}

			outcome, verr := gates.VerifyAndRetry(ctx, gates.VerifyRequest{
				DemandID:   ad.demand.ID,
				WorkDir:    workDir,
				Commands:   tp.Config.Gates.Commands,
				MaxRetries: tp.Config.Gates.MaxRetries,
				Runner:     cp.gateRunner,
				Store:      cp.store,
				Bus:        cp.bus,
				ResumeFn: func(rctx context.Context, attempt int, failureSummary string) error {
					ad.demand.GateRetries = attempt
					_ = cp.store.UpdateDemand(context.Background(), ad.demand)
					resumeSpec, err := adapter.BuildCommand(adapters.LaunchRequest{
						Role:            router.RoleExecutor,
						TierHint:        ad.plan.RoleTiers[router.RoleExecutor],
						Lane:            ad.plan.Lane,
						WorkDir:         workDir,
						ExtraDirs:       ad.extraDirs,
						Prompt:          failureSummary,
						ResumeSessionID: nativeSID,
						Headless:        true,
					})
					if err != nil {
						return err
					}
					retrySess, err := cp.sessions.Start(rctx, session.StartSpec{
						DemandID:    ad.demand.ID,
						Role:        string(router.RoleExecutor),
						Agent:       ad.demand.Agent,
						Model:       resumeSpec.Model,
						Binary:      resumeSpec.Binary,
						Args:        resumeSpec.Args,
						WorkDir:     workDir,
						AssignedSID: nativeSID,
						Cols:        req.Cols,
						Rows:        req.Rows,
					})
					if err != nil {
						return err
					}
					select {
					case <-retrySess.Done():
						return retrySess.Result()
					case <-rctx.Done():
						// The PTY driver terminates the process group on context cancellation.
						<-retrySess.Done()
						return rctx.Err()
					}
				},
			})
			if ctx.Err() != nil || errors.Is(verr, context.Canceled) {
				cp.finishDemand(ad, store.PhaseCancelled, "cancelled during verification")
				return
			}
			if verr != nil || (outcome != nil && outcome.CircuitBroken) {
				msg := fmt.Sprintf("verification gates on @%s exhausted circuit breaker; awaiting human intervention", tp.Alias)
				if verr != nil {
					msg = fmt.Sprintf("verification gate retry error on @%s: %v", tp.Alias, verr)
				}
				cp.blockDemand(ad, msg)
				return
			}
		}
	}

	// Phase 8: RF-02 Isolated Blind Critic (policy-triggered or diff_lines_threshold)
	if !ad.plan.ReadOnly {
		for _, tp := range ad.projects {
			workDir := ad.workDirs[tp.Alias]
			verdict, cerr := critic.Review(ctx, critic.ReviewRequest{
				WorkDir:   workDir,
				Objective: ad.demand.Prompt,
				Plan:      ad.plan,
				RepoCfg:   tp.Config,
				Adapter:   adapter,
				Runner:    cp.criticRunner,
			})
			if cerr != nil {
				cp.blockDemand(ad, fmt.Sprintf("blind critic error on @%s: %v", tp.Alias, cerr))
				return
			}
			if !verdict.Skipped {
				cp.setPhase(ad, store.PhaseBlindCritic, false, fmt.Sprintf("blind critic @%s: approved=%v (%d lines)", tp.Alias, verdict.Approved, verdict.DiffLines))
				if !verdict.Approved {
					detail := strings.Join(verdict.Findings, "; ")
					if detail == "" {
						detail = verdict.RawOutput
					}
					cp.blockDemand(ad, fmt.Sprintf("blind critic REJECT on @%s: %s", tp.Alias, detail))
					return
				}
			}
		}
	}

	// Phase 9: RF-06 Post-Demand Auto Memory Sync (`librarian` + cross contract propagation)
	if ad.plan.MemorySync && !ad.plan.ReadOnly {
		cp.setPhase(ad, store.PhaseSyncingMemory, false, "evaluating post-demand memory sync")
		if ad.plan.Lane == router.LaneCross && sharedContract != "" {
			cfgs := make(map[string]*repo.RepoConfig, len(ad.projects))
			for _, tp := range ad.projects {
				cfgs[tp.Alias] = tp.Config
			}
			if updated, perr := memory.PropagateCrossContract(ad.workDirs, cfgs, ad.demand.ID, ad.demand.Prompt, sharedContract); perr == nil && len(updated) > 0 {
				cp.publishAndRecord(bus.Event{
					Type:     bus.EventLog,
					DemandID: ad.demand.ID,
					Phase:    string(store.PhaseSyncingMemory),
					Message:  fmt.Sprintf("propagated shared contract to %d repo(s)", len(updated)),
				})
			}
		}
		for _, tp := range ad.projects {
			workDir := ad.workDirs[tp.Alias]
			res, serr := memory.Sync(ctx, memory.SyncRequest{
				DemandID:      ad.demand.ID,
				Objective:     ad.demand.Prompt,
				WorkDir:       workDir,
				RepoCfg:       tp.Config,
				Plan:          ad.plan,
				Adapter:       adapter,
				Runner:        cp.librarianRunner,
				CrossContract: sharedContract,
			})
			if serr != nil {
				cp.publishAndRecord(bus.Event{
					Type:     bus.EventLog,
					DemandID: ad.demand.ID,
					Phase:    string(store.PhaseSyncingMemory),
					Message:  fmt.Sprintf("memory sync warning on @%s: %v", tp.Alias, serr),
				})
			} else if res != nil && !res.Skipped {
				cp.publishAndRecord(bus.Event{
					Type:     bus.EventLog,
					DemandID: ad.demand.ID,
					Phase:    string(store.PhaseSyncingMemory),
					Message:  fmt.Sprintf("librarian updated memory for @%s", tp.Alias),
				})
			}
		}
	}

	cp.finishDemand(ad, store.PhaseDone, "demand completed")
	cp.notify("BitRail Done", fmt.Sprintf("%s (%s) completed", ad.primaryProj.Alias, ad.demand.ID))
}

func (cp *ControlPlane) executeSingleWorker(
	ctx context.Context,
	ad *activeDemand,
	tp router.TargetProject,
	workDir string,
	extraDirs []string,
	prompt string,
	adapter adapters.AgentAdapter,
	req SubmitRequest,
) (*session.ManagedSession, error) {
	assignedSID := uuid.NewString()
	execSpec, err := adapter.BuildCommand(adapters.LaunchRequest{
		Role:      router.RoleExecutor,
		TierHint:  ad.plan.RoleTiers[router.RoleExecutor],
		Lane:      ad.plan.Lane,
		WorkDir:   workDir,
		ExtraDirs: extraDirs,
		Prompt:    prompt,
		ReadOnly:  ad.plan.ReadOnly,
		SessionID: assignedSID,
	})
	if err != nil {
		return nil, fmt.Errorf("build command @%s: %w", tp.Alias, err)
	}

	sess, err := cp.sessions.Start(ctx, session.StartSpec{
		DemandID:    ad.demand.ID,
		Role:        string(router.RoleExecutor),
		Agent:       ad.demand.Agent,
		Model:       execSpec.Model,
		Binary:      execSpec.Binary,
		Args:        execSpec.Args,
		WorkDir:     workDir,
		AssignedSID: execSpec.AssignedSession,
		Cols:        req.Cols,
		Rows:        req.Rows,
	})
	if err != nil {
		return nil, fmt.Errorf("start PTY session @%s: %w", tp.Alias, err)
	}

	select {
	case <-sess.Done():
		return sess, sess.Result()
	case <-ctx.Done():
		<-sess.Done()
		return sess, ctx.Err()
	}
}

func (cp *ControlPlane) executeCrossWorkers(
	ctx context.Context,
	ad *activeDemand,
	adapter adapters.AgentAdapter,
	req SubmitRequest,
	sharedContract string,
) (map[string]*session.ManagedSession, error) {
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		out      = make(map[string]*session.ManagedSession, len(ad.projects))
	)
	for _, tp := range ad.projects {
		tp := tp
		wg.Add(1)
		go func() {
			defer wg.Done()
			workDir := ad.workDirs[tp.Alias]
			workerPrompt := fmt.Sprintf("%s\n\n## Target Repository: @%s\n## Shared Interface Contract\n%s\n",
				ad.demand.Prompt, tp.Alias, sharedContract)
			sess, err := cp.executeSingleWorker(ctx, ad, tp, workDir, nil, workerPrompt, adapter, req)
			mu.Lock()
			if sess != nil {
				out[tp.Alias] = sess
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out, firstErr
}

func (cp *ControlPlane) generateCrossContract(ctx context.Context, ad *activeDemand, adapter adapters.AgentAdapter) string {
	aliases := make([]string, 0, len(ad.projects))
	extraDirs := make([]string, 0, len(ad.projects))
	for i, tp := range ad.projects {
		aliases = append(aliases, "@"+tp.Alias)
		if i > 0 {
			extraDirs = append(extraDirs, tp.Path)
		}
	}
	prompt := fmt.Sprintf(
		"Draft a concise shared interface contract (endpoints, payload schemas, events, invariants) synchronizing %s for demand:\n%s",
		strings.Join(aliases, ", "), ad.demand.Prompt,
	)
	spec, err := adapter.BuildCommand(adapters.LaunchRequest{
		Role:      router.RoleArchitect,
		TierHint:  ad.plan.RoleTiers[router.RoleArchitect],
		Lane:      router.LaneInspect,
		WorkDir:   ad.primaryProj.Path,
		ExtraDirs: extraDirs,
		Prompt:    prompt,
		ReadOnly:  true,
		Headless:  true,
	})
	if err == nil && cp.architectRunner != nil {
		if out, rerr := cp.architectRunner.RunHeadless(ctx, spec); rerr == nil && strings.TrimSpace(out) != "" {
			return strings.TrimSpace(out)
		}
	}
	return fmt.Sprintf("Shared contract for %s: %s", strings.Join(aliases, " + "), strings.TrimSpace(ad.demand.Prompt))
}

func (cp *ControlPlane) blockDemand(ad *activeDemand, msg string) {
	cp.setPhase(ad, store.PhaseBlocked, true, msg)
	cp.publishAndRecord(bus.Event{
		Type:     bus.EventDemandBlocked,
		DemandID: ad.demand.ID,
		Project:  ad.primaryProj.Alias,
		Phase:    string(store.PhaseBlocked),
		Message:  msg,
	})
	cp.notify("BitRail Blocked", fmt.Sprintf("%s (%s): %s", ad.primaryProj.Alias, ad.demand.ID, msg))
}

func (cp *ControlPlane) setPhase(ad *activeDemand, phase store.DemandPhase, needsInput bool, msg string) {
	ad.demand.Phase = phase
	ad.demand.NeedsInput = needsInput
	_ = cp.store.UpdateDemand(context.Background(), ad.demand)
	cp.publishAndRecord(bus.Event{
		Type:     bus.EventDemandPhase,
		DemandID: ad.demand.ID,
		Project:  ad.primaryProj.Alias,
		Phase:    string(phase),
		Message:  msg,
	})
}

func (cp *ControlPlane) finishDemand(ad *activeDemand, phase store.DemandPhase, msg string) {
	now := time.Now().UTC()
	ad.demand.Phase = phase
	ad.demand.NeedsInput = false
	ad.demand.FinishedAt = &now
	if phase == store.PhaseFailed {
		ad.demand.ErrorMsg = msg
	}
	_ = cp.store.UpdateDemand(context.Background(), ad.demand)

	evType := bus.EventDemandDone
	switch phase {
	case store.PhaseFailed:
		evType = bus.EventDemandFailed
	case store.PhaseCancelled:
		evType = bus.EventDemandCancelled
	}
	cp.publishAndRecord(bus.Event{
		Type:     evType,
		DemandID: ad.demand.ID,
		Project:  ad.primaryProj.Alias,
		Phase:    string(phase),
		Message:  msg,
	})
}

func (cp *ControlPlane) publishAndRecord(ev bus.Event) {
	cp.bus.Publish(ev)
	if cp.store != nil {
		var dataJSON string
		if len(ev.Data) > 0 {
			b, _ := json.Marshal(ev.Data)
			dataJSON = string(b)
		}
		_ = cp.store.AppendEvent(context.Background(), &store.EventRecord{
			DemandID: ev.DemandID,
			Type:     string(ev.Type),
			Phase:    ev.Phase,
			Message:  ev.Message,
			DataJSON: dataJSON,
		})
	}
}

func (cp *ControlPlane) notify(title, msg string) {
	cp.bus.Publish(bus.Event{
		Type:    bus.EventNotification,
		Message: title + ": " + msg,
	})
	if cp.notifier != nil {
		cp.notifier.Notify(title, msg)
	}
}

func parseDetachByte(key string) byte {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "ctrl+]":
		return 0x1d
	default:
		return session.DefaultDetachByte // 0x1c = Ctrl+\
	}
}
