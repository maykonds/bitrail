package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bitrail/internal/agents"
	"bitrail/internal/contracts"
	"bitrail/internal/store"
)

func TestFSMRecordsUsagePerPhase(t *testing.T) {
	runID := newRunIDBox()
	runner := &fakeRunner{usage: &agents.Usage{InputTokens: 100, OutputTokens: 10, CostUSD: 0.01, NumTurns: 1, Calls: 1}}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0:
			return wrapJSON(t, "ok", contracts.QuestionsReport{SchemaVersion: 1, RunID: runID.Get(), Status: "ready_for_spec", AffectedProjects: []string{"demo"}, Questions: []contracts.Question{}}), nil
		case 1:
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2:
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "done", nil
		case 3:
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		case 4:
			return wrapJSON(t, "", contracts.ConsolidationReport{SchemaVersion: 1, RunID: runID.Get()}), nil
		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	eng.deps.Config.Guardrails.ConsolidateMode = "always_llm"
	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo usage"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())

	var lastTotal *store.PhaseUsage
	usageEvents := 0
	for ev := range sess.Events() {
		if ev.Type == EventUsage {
			usageEvents++
			lastTotal = ev.Usage
		}
		if ev.Type == EventAwaitingHuman {
			switch ev.State {
			case store.StateAwaitingSpecApproval:
				_ = sess.SubmitSpecDecision(SpecDecision{Action: "approve"})
			case store.StateAwaitingDeliveryApproval:
				_ = sess.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"})
			}
		}
	}
	if res := <-sess.Done(); res.FinalState != store.StateDone {
		t.Fatalf("expected DONE, got %s (%v)", res.FinalState, res.Err)
	}

	if usageEvents != 5 || lastTotal == nil || lastTotal.InputTokens != 500 || lastTotal.Calls != 5 {
		t.Fatalf("unexpected usage events=%d total=%+v", usageEvents, lastTotal)
	}
	meta, err := st.LoadMeta(sess.RunID())
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	for _, phase := range []string{"discovery", "spec", "execute", "critic", "consolidate"} {
		u, ok := meta.Usage[phase]
		if !ok || u.InputTokens != 100 || u.OutputTokens != 10 || u.Calls != 1 {
			t.Fatalf("phase %s usage = %+v (present=%v)", phase, u, ok)
		}
	}
	if _, ok := meta.Usage["repair"]; ok {
		t.Fatal("no repair call happened; repair usage must be absent")
	}
}

func TestRecordUsageSplitsRepairShare(t *testing.T) {
	runner := &fakeRunner{handler: func(int, agents.Request) (string, error) { return "", nil }}
	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	meta, err := st.CreateRun("@demo x", []string{"demo"}, "fake", "o", "e")
	if err != nil {
		t.Fatal(err)
	}
	s := &RunSession{engine: eng, ctx: context.Background(), runID: meta.RunID, meta: meta, events: make(chan Event, 8)}
	s.recordUsage("spec", agents.Result{
		Usage:       agents.Usage{InputTokens: 300, Calls: 3, CostUSD: 0.3},
		RepairUsage: agents.Usage{InputTokens: 200, Calls: 2, CostUSD: 0.2},
	})
	loaded, err := st.LoadMeta(meta.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Usage["spec"]; got.InputTokens != 100 || got.Calls != 1 {
		t.Fatalf("spec usage = %+v", got)
	}
	if got := loaded.Usage["repair"]; got.InputTokens != 200 || got.Calls != 2 {
		t.Fatalf("repair usage = %+v", got)
	}
}

func TestLegacyMetaWithoutUsageLoads(t *testing.T) {
	runner := &fakeRunner{handler: func(int, agents.Request) (string, error) { return "", nil }}
	_, st, home, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	meta, err := st.CreateRun("@demo legacy", []string{"demo"}, "fake", "o", "e")
	if err != nil {
		t.Fatal(err)
	}
	legacy := map[string]any{
		"schema_version": 1, "run_id": meta.RunID, "prompt": "@demo legacy", "state": "DONE",
		"projects": []string{"demo"}, "created_at": "2026-11-01T10:00:00Z", "updated_at": "2026-11-01T10:00:00Z",
	}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(home, "runs", meta.RunID, "meta.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := st.LoadMeta(meta.RunID)
	if err != nil {
		t.Fatalf("legacy meta.json must load: %v", err)
	}
	if loaded.Usage != nil || loaded.TotalUsage().TotalTokens() != 0 {
		t.Fatalf("legacy meta must have empty usage, got %+v", loaded.Usage)
	}
}

func TestDiscoveryAndSpecPromptsCarryEachSkillOnce(t *testing.T) {
	runID := newRunIDBox()
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0:
			return wrapJSON(t, "ok", contracts.QuestionsReport{SchemaVersion: 1, RunID: runID.Get(), Status: "ready_for_spec", AffectedProjects: []string{"demo"}, Questions: []contracts.Question{}}), nil
		case 1:
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		default:
			return "", fmt.Errorf("stop after spec")
		}
	}
	eng, _, home, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	// Stack and project skills so every layer is exercised.
	for rel, body := range map[string]string{
		"stacks/go.md":     "# Stack Go\nSTACK_SKILL_SENTINEL",
		"projects/demo.md": "# Project demo\nPROJECT_SKILL_SENTINEL",
	} {
		full := filepath.Join(home, "skills", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo skills once"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())
	for ev := range sess.Events() {
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingSpecApproval {
			sess.Cancel()
		}
	}
	<-sess.Done()

	calls := runner.Calls()
	if len(calls) < 2 {
		t.Fatalf("expected discovery and spec calls, got %d", len(calls))
	}
	for i, phase := range []string{"discovery", "spec"} {
		prompt := calls[i].Req.Prompt
		for _, needle := range []string{"<!-- skill:global (global/base.md) -->", "STACK_SKILL_SENTINEL", "PROJECT_SKILL_SENTINEL", "<!-- skill:phase (phases/" + phase + ".md) -->"} {
			if n := strings.Count(prompt, needle); n != 1 {
				t.Fatalf("%s prompt contains %q %d times, want exactly 1", phase, needle, n)
			}
		}
	}
}
