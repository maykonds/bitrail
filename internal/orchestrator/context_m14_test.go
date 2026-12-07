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

func TestCompactGate1ForPromptStripsPassingOutputTail(t *testing.T) {
	g := &contracts.Gate1Report{
		SchemaVersion: 1,
		Pass:          1,
		Passed:        false,
		ProjectChecks: []contracts.ProjectCheck{
			{Project: "a", Command: "composer test:unit", ExitCode: 0, DurationMs: 4000, OutputTail: strings.Repeat("OK dot ", 300)},
			{Project: "b", Command: "flutter test", ExitCode: 1, DurationMs: 1200, OutputTail: "Expected 1, got 2"},
		},
	}
	compacted := compactGate1ForPrompt(g)
	if compacted.ProjectChecks[0].OutputTail != "" {
		t.Fatalf("expected passing check output_tail stripped, got %q", compacted.ProjectChecks[0].OutputTail)
	}
	if compacted.ProjectChecks[1].OutputTail != "Expected 1, got 2" {
		t.Fatalf("expected failing check output_tail preserved, got %q", compacted.ProjectChecks[1].OutputTail)
	}
	// Original report must remain untouched for disk auditability.
	if g.ProjectChecks[0].OutputTail == "" {
		t.Fatal("original Gate1Report must not be mutated")
	}
}

func TestFSMConsolidateAutoSkipsLLMWhenNoArchitecturalTrigger(t *testing.T) {
	runID := newRunIDBox()
	var calls atomic.Int32
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		calls.Add(1)
		switch idx {
		case 0: // Discovery
			return wrapJSON(t, "## Discovery\nMapped @demo.", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            runID.Get(),
				Status:           "ready_for_spec",
				AffectedProjects: []string{"demo"},
				Questions:        []contracts.Question{},
			}), nil
		case 1: // Spec
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2: // Execute modifies only existing app.go (no high-risk, single repo, no scope_ext)
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "done", nil
		case 3: // Critic approves
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		default:
			return "", fmt.Errorf("unexpected call %d (consolidate_mode=auto should skip LLM)", idx)
		}
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	eng.deps.Config.Guardrails.ConsolidateMode = "auto"

	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo simple edit with auto consolidate"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())
	for ev := range sess.Events() {
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingSpecApproval {
			_ = sess.SubmitSpecDecision(SpecDecision{Action: "approve"})
		}
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingDeliveryApproval {
			_ = sess.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"})
		}
	}
	res := <-sess.Done()
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("expected DONE, got state=%s err=%v", res.FinalState, res.Err)
	}
	if calls.Load() != 4 {
		t.Fatalf("expected 4 LLM calls (Discovery+Spec+Execute+Critic, 0 Consolidate), got %d", calls.Load())
	}
	if _, err := st.ReadArtifact(sess.RunID(), "01-context-manifest.json"); err != nil {
		t.Fatalf("expected 01-context-manifest.json: %v", err)
	}
	if _, err := st.ReadArtifact(sess.RunID(), "08-consolidation.json"); err != nil {
		t.Fatalf("expected deterministic 08-consolidation.json: %v", err)
	}
}

func TestApplyConsolidationStampsProvenance(t *testing.T) {
	dir := t.TempDir()
	report := &contracts.ConsolidationReport{
		SchemaVersion: 1,
		RunID:         "2026-11-30_05-prov",
		MemoryUpdates: []contracts.MemoryUpdate{
			{
				Project:     "demo",
				File:        ".bitrail/rules.md",
				Action:      "upsert_section",
				SectionOrID: "## Segurança",
				Content:     "- Sempre validar entrada.",
			},
		},
	}
	if err := ApplyConsolidation(report, "# Spec", map[string]string{"demo": dir}); err != nil {
		t.Fatalf("ApplyConsolidation: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".bitrail", "rules.md"))
	if err != nil {
		t.Fatalf("read rules.md: %v", err)
	}
	if !strings.Contains(string(data), "<!-- source: 2026-11-30_05-prov -->") {
		t.Fatalf("expected provenance comment in rules.md, got:\n%s", data)
	}
}
