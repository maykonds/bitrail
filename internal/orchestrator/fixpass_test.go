package orchestrator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/store"
)

// setupMultiRepoEnv creates one git repo per project id under a temp dir and an Engine over them.
func setupMultiRepoEnv(t *testing.T, runner agents.AgentRunner, checkRunner CheckRunner, ids ...string) (*Engine, *store.Store, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, true); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	parent := t.TempDir()
	makeWritableCleanup(t, parent)
	pf := &config.ProjectsFile{SchemaVersion: 1, Projects: map[string]config.ProjectConfig{}}
	for _, id := range ids {
		repo := filepath.Join(parent, id)
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		mustGit(t, repo, "init", "-b", "main")
		mustGit(t, repo, "config", "user.email", "koda@test.local")
		mustGit(t, repo, "config", "user.name", "BitRail Test")
		mustGit(t, repo, "config", "core.autocrlf", "false")
		if err := os.WriteFile(filepath.Join(repo, id+".go"), []byte("package "+id+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, repo, "add", ".")
		mustGit(t, repo, "commit", "-m", "initial")
		pf.Projects[id] = config.ProjectConfig{DisplayName: id, Path: repo, Stack: "go", DefaultBranch: "main"}
	}
	cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Guardrails.WorktreeBaseDir = filepath.Join(home, "worktrees")
	cfg.Delivery.DefaultStrategy = "commit_only"
	cfg.Delivery.PRProvider = "none"
	st := store.New(home)
	eng, err := NewEngine(Dependencies{Config: cfg, ProjectsFile: pf, Store: st, HomeDir: home, SkillsDir: filepath.Join(home, "skills"), Runner: runner, CheckRunner: checkRunner})
	if err != nil {
		t.Fatal(err)
	}
	return eng, st, home
}

func multiRepoSpec(runID string, ids ...string) contracts.Spec {
	sp := contracts.Spec{SchemaVersion: 1, RunID: runID, Title: "multi", CommitType: "feat", BranchSlug: "multi", Objective: "o", ExecutionOrder: ids}
	for _, id := range ids {
		sp.ChangePlan = append(sp.ChangePlan, contracts.ProjectChangePlan{
			Project:              id,
			Files:                []contracts.FileChange{{Path: id + ".go", Action: "modify", Intent: "edit"}},
			VerificationCommands: []string{"check-" + id},
		})
	}
	return sp
}

// commandCheckRunner fails a command the first N times it runs.
type commandCheckRunner struct {
	mu       sync.Mutex
	failures map[string]int
}

func (c *commandCheckRunner) RunCheck(_ context.Context, _ string, command string) CheckResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failures[command] > 0 {
		c.failures[command]--
		return CheckResult{ExitCode: 1, OutputTail: "FAIL-TAIL-" + command}
	}
	return CheckResult{ExitCode: 0, OutputTail: "OK-TAIL-" + command}
}

func TestFixPassReexecutesOnlyFailingProject(t *testing.T) {
	runID := newRunIDBox()
	var mu sync.Mutex
	executeCalls := map[int][]string{} // pass -> projects
	var betaFixPrompt string
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch {
		case idx == 0:
			return wrapJSON(t, "ok", contracts.QuestionsReport{SchemaVersion: 1, RunID: runID.Get(), Status: "ready_for_spec", AffectedProjects: []string{"alpha", "beta"}, Questions: []contracts.Question{}}), nil
		case idx == 1:
			return wrapJSON(t, "", multiRepoSpec(runID.Get(), "alpha", "beta")), nil
		case req.Mode == agents.ModeExecute:
			proj := filepath.Base(req.WorkDir)
			mu.Lock()
			pass := 1
			if strings.Contains(req.Prompt, "# MODE: FIX_PASS") {
				pass = 2
				if proj == "beta" {
					betaFixPrompt = req.Prompt
				}
			}
			executeCalls[pass] = append(executeCalls[pass], proj)
			mu.Unlock()
			_ = os.WriteFile(filepath.Join(req.WorkDir, proj+".go"), []byte(fmt.Sprintf("package %s\n// pass %d\n", proj, pass)), 0o644)
			return "done", nil
		case strings.Contains(req.Prompt, "REVIEW PASS"):
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 2, Verdict: "approve"}), nil
		default:
			return wrapJSON(t, "", contracts.ConsolidationReport{SchemaVersion: 1, RunID: runID.Get()}), nil
		}
	}
	checks := &commandCheckRunner{failures: map[string]int{"check-beta": 1}}
	eng, _, _ := setupMultiRepoEnv(t, runner, checks, "alpha", "beta")
	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@alpha @beta multi"})
	if err != nil {
		t.Fatal(err)
	}
	runID.Set(sess.RunID())

	var gate1Passes []*contracts.Gate1Report
	for ev := range sess.Events() {
		if ev.Type == EventGate1Result {
			gate1Passes = append(gate1Passes, ev.Gate1)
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

	if got := strings.Join(executeCalls[1], ","); got != "alpha,beta" {
		t.Fatalf("pass 1 execute calls = %q", got)
	}
	if got := strings.Join(executeCalls[2], ","); got != "beta" {
		t.Fatalf("FIX_PASS must re-execute only beta, got %q", got)
	}
	if !strings.Contains(betaFixPrompt, "FAIL-TAIL-check-beta") || !strings.Contains(betaFixPrompt, "`check-beta` (exit 1)") {
		t.Fatalf("beta fix prompt must contain its failed check:\n%s", betaFixPrompt)
	}
	// 05-spec.md legitimately lists every verification command; what must not leak is
	// alpha's check results or a serialized 06-gate1.json / 07-review.json.
	if strings.Contains(betaFixPrompt, "TAIL-check-alpha") || strings.Contains(betaFixPrompt, "## 06-gate1.json") || strings.Contains(betaFixPrompt, "\"project_checks\"") {
		t.Fatalf("beta fix prompt leaked other projects' checks or the full gate report:\n%s", betaFixPrompt)
	}
	if len(gate1Passes) != 2 || len(gate1Passes[1].ProjectChecks) != 2 {
		t.Fatalf("Gate 1 of pass 2 must still cover all projects, got %+v", gate1Passes)
	}
}

func TestBuildFixPlanAttribution(t *testing.T) {
	spec := multiRepoSpec("r", "alpha", "beta")
	order := []string{"alpha", "beta"}
	review := &contracts.ReviewReport{Verdict: "reject", Defects: []contracts.Defect{
		{ID: "D1", Severity: "major", Project: "@beta", File: "x.go"},
		{ID: "D2", Severity: "minor", File: "alpha.go"},
		{ID: "D3", Severity: "blocker", File: "beta/beta.go"},
	}}
	plan := buildFixPlan(&contracts.Gate1Report{Passed: true}, review, &spec, order)
	if plan.runAll() {
		t.Fatal("all defects are attributable")
	}
	if f := plan.failuresFor("alpha"); f == nil || len(f.Defects) != 1 || f.Defects[0].ID != "D2" {
		t.Fatalf("alpha failures = %+v", f)
	}
	if f := plan.failuresFor("beta"); f == nil || len(f.Defects) != 2 {
		t.Fatalf("beta failures = %+v", f)
	}

	review.Defects = append(review.Defects, contracts.Defect{ID: "D4", Severity: "major", File: "shared/unknown.go"})
	plan = buildFixPlan(&contracts.Gate1Report{Passed: true}, review, &spec, order)
	if !plan.runAll() {
		t.Fatal("unattributable defect must fall back to re-executing all projects")
	}
	for _, p := range order {
		f := plan.failuresFor(p)
		if f == nil || f.Defects[len(f.Defects)-1].ID != "D4" {
			t.Fatalf("%s must receive the unattributed defect, got %+v", p, f)
		}
	}
}

func TestFixPromptMinorDefectBudget(t *testing.T) {
	fix := &projectFailures{Defects: []contracts.Defect{{ID: "M", Severity: "major", File: "a.go", Issue: "big"}}}
	for i := 0; i < 100; i++ {
		fix.Defects = append(fix.Defects, contracts.Defect{ID: fmt.Sprintf("m%d", i), Severity: "minor", File: "a.go", Issue: strings.Repeat("x", 60)})
	}
	prompt := buildExecutePrompt("", "", contracts.ProjectChangePlan{Project: "a"}, fix, nil, "", nil)
	if !strings.Contains(prompt, "[major] M") || !strings.Contains(prompt, "minor defect(s) omitted") {
		t.Fatalf("expected major defect kept and minors trimmed:\n%s", prompt)
	}
}

func TestPriorFailurePlanAndResumePrompt(t *testing.T) {
	spec := &contracts.Spec{ExecutionOrder: []string{"a"}}
	failed := &contracts.Gate1Report{Pass: 1, Passed: false, ProjectChecks: []contracts.ProjectCheck{
		{Project: "a", Command: "flutter analyze", ExitCode: 1, OutputTail: "Could not find package vp_ble"},
	}}
	plan := priorFailurePlan(&resumePoint{gate1: failed}, spec, spec.ExecutionOrder, nil)
	if plan == nil || plan.failuresFor("a").empty() {
		t.Fatal("expected prior Gate 1 failures attributed to @a")
	}
	// A stale review (older pass) must not be used once Gate 1 passed in a later pass.
	passed := &contracts.Gate1Report{Pass: 2, Passed: true}
	stale := &contracts.ReviewReport{Pass: 1, Verdict: "reject"}
	if priorFailurePlan(&resumePoint{gate1: passed, review: stale}, spec, spec.ExecutionOrder, nil) != nil {
		t.Fatal("stale review must be ignored")
	}

	rb := &resumeBrief{prior: plan.failuresFor("a")}
	prompt := buildExecutePrompt("", "", contracts.ProjectChangePlan{Project: "a"}, nil, rb, "use absolute path", nil)
	for _, want := range []string{"# PREVIOUS ATTEMPT FAILURES", "flutter analyze", "# OPERATOR INSTRUCTIONS (resume)", "use absolute path"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}
	if strings.Contains(prompt, "# MODE: RESUME") {
		t.Fatal("clean worktree must not get MODE: RESUME")
	}
}

func TestExecutorAllowedCommandsAndSelfVerifyPrompt(t *testing.T) {
	proj := config.ProjectConfig{
		Checks:          map[string]string{"b": "composer test:functional", "a": "composer test:unit"},
		AllowedCommands: []string{"php -l"},
	}
	plan := contracts.ProjectChangePlan{Project: "a", VerificationCommands: []string{"php -l x.php"}}
	got := executorAllowedCommands(plan, proj)
	want := []string{"php -l x.php", "composer test:unit", "composer test:functional", "php -l"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("allowed=%v, want %v", got, want)
	}
	if g := gate1Commands(contracts.ProjectChangePlan{}, proj); !reflect.DeepEqual(g, []string{"composer test:unit", "composer test:functional"}) {
		t.Fatalf("gate1 fallback=%v", g)
	}

	fixPrompt := buildExecutePrompt("", "", plan, &projectFailures{}, nil, "", []string{"composer test:functional"})
	for _, s := range []string{"# SELF-VERIFICATION (Gate 1)", "- `composer test:functional`", "ONLY fix pass"} {
		if !strings.Contains(fixPrompt, s) {
			t.Fatalf("fix prompt missing %q", s)
		}
	}
	if p := buildExecutePrompt("", "", plan, nil, nil, "", nil); strings.Contains(p, "SELF-VERIFICATION") {
		t.Fatal("no commands must not render a self-verification section")
	}
}
