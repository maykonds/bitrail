package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"bitrail/internal/adapters"
	"bitrail/internal/core/bus"
	"bitrail/internal/core/critic"
	"bitrail/internal/core/gates"
	"bitrail/internal/core/memory"
	"bitrail/internal/core/repo"
	"bitrail/internal/core/router"
	"bitrail/internal/core/session"
	"bitrail/internal/store"
)

// verifyAndFinish runs gates, Blind Critic and memory sync after a successful session.
func (cp *ControlPlane) verifyAndFinish(
	ctx context.Context,
	ad *activeDemand,
	adapter adapters.AgentAdapter,
	req SubmitRequest,
	sessionsByRepo map[string]*session.ManagedSession,
	sharedContract string,
) {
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

	base := cp.verification(ad.demand.ID).Base

	// Phase 8: RF-02 Isolated Blind Critic (policy-triggered or diff_lines_threshold)
	if !ad.plan.ReadOnly {
		for _, tp := range ad.projects {
			workDir := ad.workDirs[tp.Alias]
			verdict, cerr := critic.Review(ctx, critic.ReviewRequest{
				WorkDir:   workDir,
				Base:      base[tp.Alias],
				Objective: ad.demand.Prompt,
				Plan:      ad.plan,
				RepoCfg:   tp.Config,
				Adapter:   adapter,
				Runner:    cp.criticRunner,
			})
			if ctx.Err() != nil {
				cp.finishDemand(ad, store.PhaseCancelled, "cancelled during verification")
				return
			}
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
				Base:          base[tp.Alias],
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

	if ctx.Err() != nil {
		cp.finishDemand(ad, store.PhaseCancelled, "cancelled during verification")
		return
	}
	_ = cp.store.SetVerifiedState(context.Background(), ad.demand.ID, cp.fingerprint(ad))
	cp.finishDemand(ad, store.PhaseDone, "demand completed")
	cp.notify("BitRail Done", fmt.Sprintf("%s (%s) completed", ad.primaryProj.Alias, ad.demand.ID))
}
