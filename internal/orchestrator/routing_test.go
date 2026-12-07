package orchestrator

import (
	"context"
	"testing"
	"time"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/store"
)

func TestFSMPhaseOverridesModelEffortAndTimeout(t *testing.T) {
	var gotReq agents.Request
	runner := &usageRunner{
		inner: &fakeRunner{
			handler: func(idx int, req agents.Request) (string, error) {
				gotReq = req
				return "## Report\nAll good.", nil
			},
		},
		usage: agents.Usage{InputTokens: 50, OutputTokens: 20, Calls: 1},
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	eng.deps.Config.PhaseOverrides = map[string]config.PhaseRouteConfig{
		"inspect": {
			Model:          "gemini-4-neon-low",
			Effort:         "low",
			TimeoutSeconds: 90,
		},
	}

	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@demo check routing",
		Profile: store.ProfileInspect,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	for range sess.Events() {
	}
	res := <-sess.Done()
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("expected DONE, got state=%s err=%v", res.FinalState, res.Err)
	}
	if gotReq.ModelOverride != "gemini-4-neon-low" || gotReq.Effort != "low" || gotReq.Timeout != 90*time.Second || !gotReq.Ephemeral {
		t.Fatalf("unexpected routed request: model=%q effort=%q timeout=%v ephemeral=%v", gotReq.ModelOverride, gotReq.Effort, gotReq.Timeout, gotReq.Ephemeral)
	}
	ledger, err := st.ReadLedger(sess.RunID())
	if err != nil || len(ledger) != 1 || ledger[0].Effort != "low" {
		t.Fatalf("expected ledger entry with effort=low, got %+v err=%v", ledger, err)
	}
}
