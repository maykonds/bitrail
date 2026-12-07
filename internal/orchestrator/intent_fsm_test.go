package orchestrator

import (
	"context"
	"encoding/json"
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

func TestFSMIntentDirectZeroExtraCallsAndPersistsArtifacts(t *testing.T) {
	var calls atomic.Int32
	runner := &fakeRunner{
		handler: func(idx int, req agents.Request) (string, error) {
			calls.Add(1)
			return "## Report\nDirect mode inspect.", nil
		},
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@demo direct intent check",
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
	if calls.Load() != 1 {
		t.Fatalf("DIRECT mode must not add any extra LLM calls (expected 1, got %d)", calls.Load())
	}
	if _, err := st.ReadArtifact(sess.RunID(), "00-intent.json"); err != nil {
		t.Fatalf("expected 00-intent.json: %v", err)
	}
	if _, err := st.ReadArtifact(sess.RunID(), "00-policy.json"); err != nil {
		t.Fatalf("expected 00-policy.json: %v", err)
	}
}

func TestFSMIntentCompileProjectsToDiscoveryAndBlocksDowngrade(t *testing.T) {
	runID := newRunIDBox()
	var sawDiscoveryProjection bool
	var sawSpecProjection bool
	var calls atomic.Int32

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		calls.Add(1)
		switch idx {
		case 0: // Intent COMPILE (attempts to alter original_request & downgrade strict -> fast!)
			if req.Mode != agents.ModeReadOnly {
				return "", fmt.Errorf("intent compilation must be read_only")
			}
			return wrapJSON(t, "", contracts.IntentIR{
				SchemaVersion:      1,
				CompilationMode:    contracts.IntentModeCompile,
				OriginalRequest:    "ALTERED BY MODEL",
				Objective:          "Diagnose performance bottleneck before adopting cache",
				Hypotheses:         []string{"N+1 query in catalog"},
				Constraints:        []string{"Preserve payment integrity"},
				AcceptanceCriteria: []string{"Baseline measured"},
				RecommendedProfile: store.ProfileFast, // must be blocked because user asked strict!
			}), nil
		case 1: // Discovery must receive Intent Projection
			if strings.Contains(req.Prompt, "Hypotheses to Verify") && strings.Contains(req.Prompt, "N+1 query in catalog") {
				sawDiscoveryProjection = true
			}
			return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            runID.Get(),
				Status:           "ready_for_spec",
				AffectedProjects: []string{"demo"},
				ImpactMap:        &contracts.DiscoveryImpactMap{},
				Questions:        []contracts.Question{},
			}), nil
		case 2: // Spec must receive Spec Intent Projection
			if strings.Contains(req.Prompt, "Acceptance Criteria") && strings.Contains(req.Prompt, "Baseline measured") {
				sawSpecProjection = true
			}
			sp := sampleSpec(runID.Get())
			sp.ContractsAndBehavior.EdgeCases = []string{"Timeout or cache unavailable fallback"}
			return wrapJSON(t, "", sp), nil
		case 3: // Execute
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "done", nil
		case 4: // Critic (runs because strict downgrade was blocked!)
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		case 5: // Consolidate (runs in strict profile)
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         runID.Get(),
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{Project: "demo", Filename: ".bitrail/specs/" + runID.Get() + ".md", IndexEntry: "| 2026-11-30 | " + runID.Get() + " | ok | app.go | spec |"},
				},
			}), nil
		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:     "@demo aplicação lenta, implemente Redis",
		Profile:    store.ProfileStrict,
		IntentMode: contracts.IntentModeCompile,
	})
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
	if !sawDiscoveryProjection || !sawSpecProjection {
		t.Fatalf("expected focused intent projections in Discovery (%v) and Spec (%v)", sawDiscoveryProjection, sawSpecProjection)
	}

	// Verify OriginalRequest was preserved verbatim in 00-intent.json despite model attempt to alter it.
	rawIR, err := st.ReadArtifact(sess.RunID(), "00-intent.json")
	if err != nil {
		t.Fatalf("read 00-intent.json: %v", err)
	}
	var savedIR contracts.IntentIR
	if err := json.Unmarshal(rawIR, &savedIR); err != nil {
		t.Fatalf("unmarshal 00-intent.json: %v", err)
	}
	if savedIR.OriginalRequest != "@demo aplicação lenta, implemente Redis" {
		t.Fatalf("OriginalRequest was not preserved: got %q", savedIR.OriginalRequest)
	}

	// Verify Policy Engine blocked strict -> fast downgrade.
	rawPol, err := st.ReadArtifact(sess.RunID(), "00-policy.json")
	if err != nil {
		t.Fatalf("read 00-policy.json: %v", err)
	}
	var savedPol EffectivePolicy
	if err := json.Unmarshal(rawPol, &savedPol); err != nil {
		t.Fatalf("unmarshal 00-policy.json: %v", err)
	}
	if savedPol.EffectiveProfile != store.ProfileStrict || !savedPol.DowngradeBlocked {
		t.Fatalf("expected strict downgrade blocked, got %+v", savedPol)
	}
}
