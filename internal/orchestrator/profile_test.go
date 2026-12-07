package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"bitrail/internal/agents"
	"bitrail/internal/contracts"
	"bitrail/internal/gitops"
	"bitrail/internal/store"
)

func TestFSMInspectProfile(t *testing.T) {
	var calls atomic.Int32
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		calls.Add(1)
		if req.Mode != agents.ModeReadOnly {
			return "", fmt.Errorf("INSPECT must run in read_only mode, got %q", req.Mode)
		}
		if !strings.Contains(req.Prompt, "# MODE: INSPECT") {
			return "", fmt.Errorf("expected INSPECT prompt header")
		}
		if !reflect.DeepEqual(req.AllowedCommands, inspectReadOnlyCommands) {
			return "", fmt.Errorf("INSPECT must pre-authorize read-only commands, got %v", req.AllowedCommands)
		}
		if !strings.Contains(req.Prompt, "## Allowed shell commands") || !strings.Contains(req.Prompt, "- `git grep`") {
			return "", fmt.Errorf("INSPECT prompt must list allowed shell commands")
		}
		for _, c := range req.AllowedCommands {
			if c == "find" || c == "sed" || c == "awk" || c == "xargs" || strings.HasPrefix(c, "git checkout") {
				return "", fmt.Errorf("mutating command %q must not be pre-authorized", c)
			}
		}
		return "## Inspection Report\n`app.go:3` returns `\"v1\"`.", nil
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@demo qual o retorno de Hello()?",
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
		t.Fatalf("expected exactly 1 LLM call for INSPECT, got %d", calls.Load())
	}
	report, err := st.ReadArtifact(sess.RunID(), "02-report.md")
	if err != nil || !strings.Contains(string(report), "Inspection Report") {
		t.Fatalf("expected 02-report.md with report content, got %q err=%v", report, err)
	}
	if len(res.Worktrees) != 0 {
		t.Fatalf("INSPECT must not create worktrees, got %v", res.Worktrees)
	}
}

func TestFSMInspectProfileBlocksMutation(t *testing.T) {
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		_ = os.WriteFile(filepath.Join(req.WorkDir, "rogue.txt"), []byte("bad"), 0o644)
		return "done", nil
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@demo audit",
		Profile: store.ProfileInspect,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	for range sess.Events() {
	}
	res := <-sess.Done()
	if res.FinalState != store.StateError || res.Err == nil || !strings.Contains(res.Err.Error(), "read-only violation") {
		t.Fatalf("expected read-only violation, got state=%s err=%v", res.FinalState, res.Err)
	}
}

func TestFSMInspectProfileEmptyReportFails(t *testing.T) {
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		return "   \n", nil
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@demo audit",
		Profile: store.ProfileInspect,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	for range sess.Events() {
	}
	res := <-sess.Done()
	if res.FinalState != store.StateError || res.Err == nil || !strings.Contains(res.Err.Error(), "empty report") {
		t.Fatalf("expected ERROR on empty inspect report, got state=%s err=%v", res.FinalState, res.Err)
	}
	if _, err := st.ReadArtifact(sess.RunID(), "02-report.md"); err == nil {
		t.Fatalf("02-report.md must not be written when the report is empty")
	}
}

func TestFSMFastProfileSingleCallAndDeterministicConsolidate(t *testing.T) {
	var calls atomic.Int32
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		calls.Add(1)
		if idx != 0 {
			return "", fmt.Errorf("FAST low-risk run must make only 1 LLM call (Execute), got call %d", idx)
		}
		if req.Mode != agents.ModeExecute || req.Role != agents.RoleExecutor {
			return "", fmt.Errorf("expected execute mode/role, got %s/%s", req.Mode, req.Role)
		}
		if !strings.Contains(req.Prompt, "# MODE: FAST EXECUTE") {
			return "", fmt.Errorf("expected FAST EXECUTE prompt")
		}
		_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"fast\" }\n"), 0o644)
		return "updated app.go", nil
	}

	eng, st, _, repo := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@demo ajustar retorno de Hello para fast",
		Profile: store.ProfileFast,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	for ev := range sess.Events() {
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingDeliveryApproval {
			_ = sess.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"})
		}
	}
	res := <-sess.Done()
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("expected DONE for FAST run, got state=%s err=%v", res.FinalState, res.Err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected exactly 1 LLM call for FAST low-risk run, got %d", calls.Load())
	}
	consBytes, err := st.ReadArtifact(sess.RunID(), "08-consolidation.json")
	if err != nil {
		t.Fatalf("expected deterministic 08-consolidation.json: %v", err)
	}
	var cons contracts.ConsolidationReport
	if err := json.Unmarshal(consBytes, &cons); err != nil {
		t.Fatalf("unmarshal 08-consolidation.json: %v", err)
	}
	if len(cons.AsBuiltSpecs) != 0 {
		t.Fatalf("expected empty AsBuiltSpecs for unpromoted FAST run, got %+v", cons.AsBuiltSpecs)
	}
	if res.Delivery != nil && len(res.Delivery.Repositories) > 0 {
		branch := res.Delivery.Repositories[0].Branch
		out, err := exec.Command("git", "-C", repo, "show", branch+":.bitrail/specs/INDEX.md").CombinedOutput()
		if err != nil {
			t.Fatalf("git show INDEX.md on %s: %v (%s)", branch, err, out)
		}
		if strings.Contains(string(out), sess.RunID()) {
			t.Fatalf("unpromoted FAST run %s must not append to INDEX.md, got:\n%s", sess.RunID(), out)
		}
		if err := exec.Command("git", "-C", repo, "cat-file", "-e", branch+":.bitrail/specs/"+sess.RunID()+".md").Run(); err == nil {
			t.Fatalf("unpromoted FAST run %s must not generate .bitrail/specs/%s.md", sess.RunID(), sess.RunID())
		}
	}
	if _, err := st.ReadArtifact(sess.RunID(), "07-review.json"); err == nil {
		t.Fatal("expected Blind Critic to be skipped for low-risk FAST run")
	}
}

func TestFSMFastProfilePromotesOnHighRiskPath(t *testing.T) {
	runID := newRunIDBox()
	var calls atomic.Int32
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		calls.Add(1)
		switch idx {
		case 0: // FAST Execute touches go.mod (high-risk glob!)
			_ = os.WriteFile(filepath.Join(req.WorkDir, "go.mod"), []byte("module demo\n\ngo 1.24.0\n"), 0o644)
			return "edited go.mod", nil
		case 1: // Promoted to STANDARD -> Blind Critic MUST run!
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		case 2: // Promoted to STANDARD -> Consolidate runs
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         runID.Get(),
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{Project: "demo", Filename: ".bitrail/specs/" + runID.Get() + ".md", IndexEntry: "| 2026-11-30 | " + runID.Get() + " | promoted | go.mod | spec |"},
				},
			}), nil
		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@demo atualizar go.mod",
		Profile: store.ProfileFast,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())
	var sawPromotion bool
	for ev := range sess.Events() {
		if ev.Type == EventLog && strings.Contains(ev.Message, "FAST -> STANDARD promoted") {
			sawPromotion = true
		}
		if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingDeliveryApproval {
			_ = sess.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"})
		}
	}
	res := <-sess.Done()
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("expected DONE after promotion, got state=%s err=%v", res.FinalState, res.Err)
	}
	if !sawPromotion {
		t.Fatal("expected FAST -> STANDARD promotion log event")
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 3 calls after promotion (Execute + Critic + Consolidate), got %d", calls.Load())
	}
	if _, err := st.ReadArtifact(sess.RunID(), "07-review.json"); err != nil {
		t.Fatalf("expected 07-review.json after promotion: %v", err)
	}
}

func TestFSMFastProfileForbidsMemoryEdit(t *testing.T) {
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		_ = os.WriteFile(filepath.Join(req.WorkDir, "AGENTS.md"), []byte("tampered"), 0o644)
		return "edited AGENTS.md", nil
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@demo tentar editar memoria",
		Profile: store.ProfileFast,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	for range sess.Events() {
	}
	res := <-sess.Done()
	if res.FinalState != store.StateEscalated {
		t.Fatalf("expected ESCALATED when FAST executor edits AGENTS.md, got state=%s err=%v", res.FinalState, res.Err)
	}
}

func TestBuildDeterministicConsolidationAsBuiltFlag(t *testing.T) {
	spec := sampleSpec("2026-12-07_01-fast")
	gate1 := &contracts.Gate1Report{
		SchemaVersion: 1,
		Pass:          1,
		Passed:        true,
		ProjectChecks: []contracts.ProjectCheck{{Project: "demo", Command: "go test ./...", ExitCode: 0}},
	}
	changed := map[string][]gitops.ChangedFile{
		"demo": {{Status: "M", Path: "app.go"}},
	}

	fastRep := buildDeterministicConsolidation("2026-12-07_01-fast", &spec, gate1, changed, false)
	if len(fastRep.AsBuiltSpecs) != 0 {
		t.Fatalf("expected empty AsBuiltSpecs when includeAsBuilt=false, got %+v", fastRep.AsBuiltSpecs)
	}
	if err := fastRep.Validate(); err != nil {
		t.Fatalf("fast consolidation report must validate: %v", err)
	}

	stdRep := buildDeterministicConsolidation("2026-12-07_02-std", &spec, gate1, changed, true)
	if len(stdRep.AsBuiltSpecs) != 1 || stdRep.AsBuiltSpecs[0].Project != "demo" {
		t.Fatalf("expected 1 AsBuiltSpec when includeAsBuilt=true, got %+v", stdRep.AsBuiltSpecs)
	}
}
