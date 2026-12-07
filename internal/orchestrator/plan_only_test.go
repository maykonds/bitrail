package orchestrator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"bitrail/internal/agents"
	"bitrail/internal/contracts"
	"bitrail/internal/store"
)

func TestPlanOnlyStopsAfterSpecApprovalWithZeroWorktrees(t *testing.T) {
	runID := newRunIDBox()
	var calls atomic.Int32

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		calls.Add(1)
		if req.Mode != agents.ModeReadOnly || req.Role != agents.RoleOrchestrator {
			return "", fmt.Errorf("PlanOnly call %d must be read_only/orchestrator, got %s/%s", idx, req.Mode, req.Role)
		}
		switch idx {
		case 0:
			return wrapJSON(t, "## Discovery Notes\nAnalisado app.go.", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            runID.Get(),
				Status:           "ready_for_spec",
				AffectedProjects: []string{"demo"},
			}), nil
		case 1:
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		default:
			return "", fmt.Errorf("unexpected LLM call %d (Executor/Critic/Consolidate must not run in PlanOnly)", idx)
		}
	}

	eng, st, home, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:   "@demo planejar retorno v2 de Hello",
		PlanOnly: true,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())

	var states []store.RunState
	var sawSpecApproval bool
	for ev := range sess.Events() {
		if ev.Type == EventStateChanged {
			states = append(states, ev.State)
		}
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingSpecApproval {
			sawSpecApproval = true
			if err := sess.SubmitSpecDecision(SpecDecision{Action: "approve", Approved: true}); err != nil {
				t.Fatalf("SubmitSpecDecision: %v", err)
			}
		}
	}

	res := <-sess.Done()
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("expected DONE without error, got state=%s err=%v", res.FinalState, res.Err)
	}
	if !sawSpecApproval {
		t.Fatal("expected AWAITING_SPEC_APPROVAL checkpoint")
	}
	if res.Delivery != nil {
		t.Fatalf("expected nil Delivery in PlanOnly mode, got %+v", res.Delivery)
	}
	if len(res.Worktrees) != 0 {
		t.Fatalf("expected 0 worktrees in PlanOnly mode, got %v", res.Worktrees)
	}
	if _, err := os.Stat(filepath.Join(home, "worktrees", sess.RunID())); !os.IsNotExist(err) {
		t.Fatalf("worktree directory must not be created in PlanOnly mode, stat err=%v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected exactly 2 LLM calls (Discovery + Spec), got %d", calls.Load())
	}

	for _, forbidden := range []store.RunState{
		store.StateExecute,
		store.StateGate1,
		store.StateCritic,
		store.StateConsolidate,
		store.StateAwaitingDeliveryApproval,
		store.StateDelivery,
	} {
		for _, got := range states {
			if got == forbidden {
				t.Fatalf("PlanOnly must not enter state %s; states=%v", forbidden, states)
			}
		}
	}

	meta, err := st.LoadMeta(sess.RunID())
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	if !meta.PlanOnly || meta.State != store.StateDone {
		t.Fatalf("expected meta.PlanOnly=true and State=DONE, got planOnly=%v state=%s", meta.PlanOnly, meta.State)
	}

	for _, art := range []string{"05-spec.json", "05-spec.md"} {
		b, err := st.ReadArtifact(sess.RunID(), art)
		if err != nil || len(b) == 0 {
			t.Fatalf("expected non-empty %s, err=%v", art, err)
		}
	}
	for _, absent := range []string{"06-execution.log", "06-gate1.json", "07-review.json", "08-consolidation.json", "09-delivery.json"} {
		if _, err := st.ReadArtifact(sess.RunID(), absent); err == nil {
			t.Fatalf("artifact %s must not exist in PlanOnly mode", absent)
		}
	}
}

func TestPlanOnlyPromotesFastProfileToStandard(t *testing.T) {
	runID := newRunIDBox()
	var calls atomic.Int32

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		calls.Add(1)
		if req.Mode != agents.ModeReadOnly || req.Role != agents.RoleOrchestrator {
			return "", fmt.Errorf("call %d must be read_only/orchestrator, got %s/%s", idx, req.Mode, req.Role)
		}
		switch idx {
		case 0:
			return wrapJSON(t, "## Discovery Notes\nFound app.go.", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            runID.Get(),
				Status:           "ready_for_spec",
				AffectedProjects: []string{"demo"},
			}), nil
		case 1:
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:   "@demo planejar com fast",
		Profile:  store.ProfileFast,
		PlanOnly: true,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())

	var sawPromotionLog bool
	for ev := range sess.Events() {
		if ev.Type == EventLog && strings.Contains(ev.Message, "Plan-only: promoting fast to standard to generate a formal Spec") {
			sawPromotionLog = true
		}
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingSpecApproval {
			if err := sess.SubmitSpecDecision(SpecDecision{Action: "approve", Approved: true}); err != nil {
				t.Fatalf("SubmitSpecDecision: %v", err)
			}
		}
	}

	res := <-sess.Done()
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("expected DONE, got state=%s err=%v", res.FinalState, res.Err)
	}
	if !sawPromotionLog {
		t.Fatal("expected promotion log message for PlanOnly + fast profile")
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 LLM calls (Discovery + Spec), got %d", calls.Load())
	}
	if len(res.Worktrees) != 0 {
		t.Fatalf("expected 0 worktrees, got %v", res.Worktrees)
	}
	if _, err := st.ReadArtifact(sess.RunID(), "05-spec.md"); err != nil {
		t.Fatalf("expected 05-spec.md: %v", err)
	}
}

func TestPlanOnlyWithInspectProfileRunsInspect(t *testing.T) {
	var calls atomic.Int32
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		calls.Add(1)
		if req.Mode != agents.ModeReadOnly {
			return "", fmt.Errorf("INSPECT must run in read_only mode")
		}
		return "## Inspection Report\nOK.", nil
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:   "@demo inspecionar Hello",
		Profile:  store.ProfileInspect,
		PlanOnly: true,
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
	if calls.Load() != 1 {
		t.Fatalf("expected 1 LLM call for INSPECT, got %d", calls.Load())
	}
	if _, err := st.ReadArtifact(sess.RunID(), "02-report.md"); err != nil {
		t.Fatalf("expected 02-report.md: %v", err)
	}
}
