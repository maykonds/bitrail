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

func TestFSMResumeAfterCriticErrorSkipsExecute(t *testing.T) {
	runID := newRunIDBox()
	var execCalls atomic.Int32
	var criticCalls atomic.Int32

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0: // Discovery
			return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            runID.Get(),
				Status:           "ready_for_spec",
				AffectedProjects: []string{"demo"},
				Questions:        []contracts.Question{},
			}), nil
		case 1: // Spec
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2: // Execute Pass 1
			execCalls.Add(1)
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "done", nil
		case 3: // Critic Pass 1 fails with transient CLI error
			criticCalls.Add(1)
			return "", fmt.Errorf("exit status 1")
		case 4: // Resumed Critic Pass 1 (Execute must be skipped!)
			criticCalls.Add(1)
			if len(req.AddDirs) == 0 {
				return "", fmt.Errorf("expected AddDirs on Blind Critic request")
			}
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		case 5: // Consolidate
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         runID.Get(),
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{Project: "demo", Filename: ".bitrail/specs/" + runID.Get() + ".md", IndexEntry: "| 2026-11-30 | " + runID.Get() + " | ok | app.go | spec |"},
				},
			}), nil
		default:
			return "", fmt.Errorf("unexpected runner call %d (Execute should not have re-run on resume)", idx)
		}
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess1, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo critic fails once"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess1.RunID())
	for ev := range sess1.Events() {
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingSpecApproval {
			_ = sess1.SubmitSpecDecision(SpecDecision{Action: "approve"})
		}
	}
	res1 := <-sess1.Done()
	if res1.FinalState != store.StateError {
		t.Fatalf("expected ERROR after critic failure, got %s (err=%v)", res1.FinalState, res1.Err)
	}

	sess2, err := eng.Resume(context.Background(), ResumeOptions{RunID: runID.Get()})
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	for ev := range sess2.Events() {
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingDeliveryApproval {
			_ = sess2.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"})
		}
	}
	res2 := <-sess2.Done()
	if res2.Err != nil || res2.FinalState != store.StateDone {
		t.Fatalf("expected DONE on resume, got %s (err=%v)", res2.FinalState, res2.Err)
	}
	if got := execCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 execute call across both sessions, got %d", got)
	}
	if got := criticCalls.Load(); got != 2 {
		t.Fatalf("expected 2 critic calls (1 failed + 1 resumed), got %d", got)
	}
}

func TestFSMResumeFromEscalatedRevalidatesGate1First(t *testing.T) {
	runID := newRunIDBox()
	var execCalls atomic.Int32

	// Pass 1 fails, FIX_PASS fails -> ESCALATED; Resume re-checks Gate 1 -> passes (3rd result).
	checks := &fakeCheckRunner{
		results: []CheckResult{
			{ExitCode: 1, OutputTail: "env issue"},
			{ExitCode: 1, OutputTail: "env issue"},
			{ExitCode: 0, OutputTail: "ok"},
		},
	}

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0: // Discovery
			return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            runID.Get(),
				Status:           "ready_for_spec",
				AffectedProjects: []string{"demo"},
				Questions:        []contracts.Question{},
			}), nil
		case 1: // Spec
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2, 3: // Pass 1 + FIX_PASS 1/1
			execCalls.Add(1)
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "done", nil
		case 4: // After external fix, Resume re-runs Gate 1 -> passes -> straight to Critic!
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 2, Verdict: "approve"}), nil
		case 5: // Consolidate
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         runID.Get(),
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{Project: "demo", Filename: ".bitrail/specs/" + runID.Get() + ".md", IndexEntry: "| 2026-11-30 | " + runID.Get() + " | ok | app.go | spec |"},
				},
			}), nil
		default:
			return "", fmt.Errorf("unexpected runner call %d (Execute should not run when Gate 1 now passes)", idx)
		}
	}

	eng, _, _, _ := setupTestEnv(t, runner, checks)
	sess1, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo escalate then pass"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess1.RunID())
	for ev := range sess1.Events() {
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingSpecApproval {
			_ = sess1.SubmitSpecDecision(SpecDecision{Action: "approve"})
		}
	}
	res1 := <-sess1.Done()
	if res1.FinalState != store.StateEscalated {
		t.Fatalf("expected ESCALATED, got %s (err=%v)", res1.FinalState, res1.Err)
	}

	// On resume, the 3rd check result passes (simulating external fix by operator).
	sess2, err := eng.Resume(context.Background(), ResumeOptions{RunID: runID.Get()})
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	for ev := range sess2.Events() {
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingDeliveryApproval {
			_ = sess2.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"})
		}
	}
	res2 := <-sess2.Done()
	if res2.Err != nil || res2.FinalState != store.StateDone {
		t.Fatalf("expected DONE on resume, got %s (err=%v)", res2.FinalState, res2.Err)
	}
	if got := execCalls.Load(); got != 2 {
		t.Fatalf("expected 0 extra execute calls on resume (total 2), got %d", got)
	}
}

func TestFSMBlindCriticReadOnlyMutationBlocked(t *testing.T) {
	runID := newRunIDBox()
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0:
			return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            runID.Get(),
				Status:           "ready_for_spec",
				AffectedProjects: []string{"demo"},
				Questions:        []contracts.Question{},
			}), nil
		case 1:
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2:
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "done", nil
		case 3: // Rogue Blind Critic mutates a file during read-only review!
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"tampered\" }\n"), 0o644)
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo rogue critic"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())
	for ev := range sess.Events() {
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingSpecApproval {
			_ = sess.SubmitSpecDecision(SpecDecision{Action: "approve"})
		}
	}
	res := <-sess.Done()
	if res.FinalState != store.StateError || res.Err == nil || !strings.Contains(res.Err.Error(), "read-only violation") {
		t.Fatalf("expected read-only violation error, got state=%s err=%v", res.FinalState, res.Err)
	}
}
