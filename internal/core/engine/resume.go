package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"bitrail/internal/adapters"
	"bitrail/internal/core/proc"
	"bitrail/internal/core/repo"
	"bitrail/internal/core/router"
	"bitrail/internal/core/session"
	"bitrail/internal/core/worktree"
	"bitrail/internal/store"
)

// ErrRunningElsewhere is returned for operations on a demand another instance is running.
var ErrRunningElsewhere = errors.New("demanda em execução em outra janela do BitRail")

// RunsElsewhere reports whether another live BitRail instance is running the demand.
func (cp *ControlPlane) RunsElsewhere(demandID string) bool {
	ctx := context.Background()
	d, err := cp.store.GetDemand(ctx, demandID)
	if err != nil || !store.RunningPhase(d.Phase) {
		return false
	}
	owner, err := cp.store.Owner(ctx, demandID)
	return err == nil && owner != cp.self && proc.Alive(owner)
}

// ReconcileOrphans releases demands whose owning instance has died.
func (cp *ControlPlane) ReconcileOrphans() {
	_, _ = cp.store.ReconcileOrphanedDemands(context.Background(), "")
}

// resumedDemand rebuilds, from the persisted row, what verification needs.
func (cp *ControlPlane) resumedDemand(d *store.Demand, workDir string, cancel context.CancelFunc) *activeDemand {
	ad := &activeDemand{demand: d, cancel: cancel, workDirs: map[string]string{}}
	_ = json.Unmarshal([]byte(d.PlanJSON), &ad.plan)
	if ad.plan == nil {
		ad.plan = &router.ExecutionPlan{Lane: router.Lane(d.Lane), ReadOnly: router.Lane(d.Lane) == router.LaneInspect}
	}
	for i, alias := range d.Projects {
		path, cfg := cp.projectRepo(alias, workDir)
		ad.projects = append(ad.projects, router.TargetProject{Alias: alias, Path: path, Config: cfg})
		switch {
		case i == 0:
			ad.workDirs[alias] = workDir
		case ad.plan.UseWorktree:
			ad.workDirs[alias] = cp.worktrees.Path(path, d.ID+"-"+alias)
		default:
			ad.workDirs[alias] = path
		}
	}
	if len(ad.projects) == 0 {
		_, cfg := cp.projectRepo("", workDir)
		ad.projects = []router.TargetProject{{Alias: "repo", Path: workDir, Config: cfg}}
		ad.workDirs["repo"] = workDir
	}
	ad.primaryProj = ad.projects[0]
	for _, tp := range ad.projects[1:] {
		ad.extraDirs = append(ad.extraDirs, tp.Path)
	}
	return ad
}

// projectRepo locates the main checkout and config of a project. Unregistered
// projects are found through the worktree, and a missing config is detected as on
// the first run instead of disabling the gates.
func (cp *ControlPlane) projectRepo(alias, workDir string) (string, *repo.RepoConfig) {
	ctx := context.Background()
	_, path, ok := cp.cfg.ResolveProject(alias)
	if !ok {
		path = workDir
		if main, err := worktree.MainRepo(ctx, workDir); err == nil {
			path = main
		}
	}
	cfg, _, _ := repo.LoadRepoConfig(path)
	if cfg == nil {
		cfg = repo.DetectConfig(ctx, path)
	}
	return path, cfg
}

// verifyResumed verifies a successfully resumed session only when there is something
// new to check: the demand was blocked, or the code changed since the last verification.
func (cp *ControlPlane) verifyResumed(
	ctx context.Context,
	ad *activeDemand,
	adapter adapters.AgentAdapter,
	sess *session.ManagedSession,
	req SubmitRequest,
	wasBlocked bool,
) {
	if ad.plan.ReadOnly || (!wasBlocked && !cp.codeChanged(ctx, ad)) {
		cp.finishDemand(ad, store.PhaseDone, "resumed session exited")
		return
	}
	select {
	case cp.sem <- struct{}{}:
		defer func() { <-cp.sem }()
	case <-ctx.Done():
		cp.finishDemand(ad, store.PhaseCancelled, "cancelled while queued for verification")
		return
	}
	cp.verifyAndFinish(ctx, ad, adapter, req,
		map[string]*session.ManagedSession{ad.primaryProj.Alias: sess}, "")
}

// recordBase remembers the commit each project started from, so later checks also
// see work the agent has already committed.
func (cp *ControlPlane) recordBase(ctx context.Context, ad *activeDemand) {
	base := make(map[string]string, len(ad.projects))
	for _, tp := range ad.projects {
		if head, err := worktree.Head(ctx, ad.workDirs[tp.Alias]); err == nil {
			base[tp.Alias] = head
		}
	}
	_ = cp.store.SetBase(context.Background(), ad.demand.ID, base)
}

// verification returns the stored verification data, deriving the base of demands
// created before it was recorded.
func (cp *ControlPlane) verification(demandID string) store.Verification {
	ctx := context.Background()
	v, _ := cp.store.GetVerification(ctx, demandID)
	if len(v.Base) > 0 {
		return v
	}
	d, err := cp.store.GetDemand(ctx, demandID)
	if err != nil || d.WorktreePath == "" || len(d.Projects) == 0 {
		return v
	}
	if _, cfg := cp.projectRepo(d.Projects[0], d.WorktreePath); cfg != nil && strings.TrimSpace(cfg.Project.DefaultBranch) != "" {
		if base, err := worktree.MergeBase(ctx, d.WorktreePath, strings.TrimSpace(cfg.Project.DefaultBranch)); err == nil {
			v.Base = map[string]string{d.Projects[0]: base}
		}
	}
	return v
}

// fingerprint summarizes the code of every project of the demand ("" if unknown).
func (cp *ControlPlane) fingerprint(ad *activeDemand) string {
	parts := make([]string, 0, len(ad.projects))
	for _, tp := range ad.projects {
		var exempt []string
		if tp.Config != nil {
			exempt = tp.Config.Worktree.ScopeExempt
		}
		fp, err := worktree.Fingerprint(context.Background(), ad.workDirs[tp.Alias], exempt)
		if err != nil {
			return ""
		}
		parts = append(parts, fp)
	}
	return strings.Join(parts, ",")
}

// codeChanged compares against the last verification, or against the starting commit
// when the demand was never verified. When neither is known it reports true.
func (cp *ControlPlane) codeChanged(ctx context.Context, ad *activeDemand) bool {
	v := cp.verification(ad.demand.ID)
	if v.State != "" {
		return cp.fingerprint(ad) != v.State
	}
	for _, tp := range ad.projects {
		var exempt []string
		if tp.Config != nil {
			exempt = tp.Config.Worktree.ScopeExempt
		}
		base := v.Base[tp.Alias]
		if base == "" {
			return true
		}
		changed, err := worktree.ChangesSince(ctx, ad.workDirs[tp.Alias], base)
		if err != nil {
			return true
		}
		if kept, _ := worktree.SplitScopeExempt(changed, exempt); len(kept) > 0 {
			return true
		}
	}
	return false
}

// PendingShip describes work in the demand's worktree that br-ship has not published
// yet ("" when there is none). It never changes anything.
func (cp *ControlPlane) PendingShip(demandID string) string {
	ctx := context.Background()
	d, err := cp.store.GetDemand(ctx, demandID)
	if err != nil || d.WorktreePath == "" || !dirExists(d.WorktreePath) || len(d.Projects) == 0 {
		return ""
	}
	ad := cp.resumedDemand(d, d.WorktreePath, nil)
	base := cp.verification(demandID).Base
	var files, commits int
	for _, tp := range ad.projects {
		var exempt []string
		if tp.Config != nil {
			exempt = tp.Config.Worktree.ScopeExempt
		}
		f, c := worktree.Unpublished(ctx, ad.workDirs[tp.Alias], base[tp.Alias], exempt)
		files, commits = files+f, commits+c
	}
	var pending []string
	if files > 0 {
		pending = append(pending, fmt.Sprintf("%d arquivo(s) sem commit", files))
	}
	if commits > 0 {
		pending = append(pending, fmt.Sprintf("%d commit(s) sem push", commits))
	}
	return strings.Join(pending, " e ")
}

func (cp *ControlPlane) shipHint(demandID string) string {
	if pending := cp.PendingShip(demandID); pending != "" {
		return " · " + pending + " (rode /br-ship)"
	}
	return ""
}
