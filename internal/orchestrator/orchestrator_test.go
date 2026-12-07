package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/store"
)

type fakeRunnerCall struct {
	Req agents.Request
}

type fakeRunner struct {
	mu      sync.Mutex
	calls   []fakeRunnerCall
	handler func(idx int, req agents.Request) (string, error)
	// usage, when set, is reported on every Result (opt-in telemetry for A6 tests).
	usage *agents.Usage
}

func (f *fakeRunner) Name() string                 { return "fake" }
func (f *fakeRunner) CheckBinary() (string, error) { return "/usr/bin/fake", nil }
func (f *fakeRunner) BuildArgs(req agents.Request) ([]string, string, error) {
	return []string{"-p"}, "fake-model", nil
}

func (f *fakeRunner) Run(ctx context.Context, req agents.Request) (<-chan agents.StreamEvent, <-chan agents.Result) {
	evCh := make(chan agents.StreamEvent, 4)
	resCh := make(chan agents.Result, 1)

	f.mu.Lock()
	idx := len(f.calls)
	f.calls = append(f.calls, fakeRunnerCall{Req: req})
	f.mu.Unlock()

	go func() {
		defer close(resCh)
		out, err := f.handler(idx, req)
		evCh <- agents.StreamEvent{
			Timestamp: time.Now().UTC(),
			Type:      agents.EventText,
			Text:      out,
			Raw:       out,
		}
		close(evCh)
		res := agents.Result{
			Output:    out,
			RawOutput: out,
			Model:     "fake-model",
			Err:       err,
		}
		if f.usage != nil {
			res.Usage = *f.usage
		}
		resCh <- res
	}()
	return evCh, resCh
}

func (f *fakeRunner) Calls() []fakeRunnerCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]fakeRunnerCall, len(f.calls))
	copy(cp, f.calls)
	return cp
}

type fakeCheckRunner struct {
	mu      sync.Mutex
	results []CheckResult
	idx     int
}

func (c *fakeCheckRunner) RunCheck(_ context.Context, _ string, _ string) CheckResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.idx < len(c.results) {
		r := c.results[c.idx]
		c.idx++
		return r
	}
	return CheckResult{ExitCode: 0, DurationMs: 5, OutputTail: "ok"}
}

func wrapJSON(t *testing.T, prefix string, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal fake JSON: %v", err)
	}
	if prefix != "" {
		return prefix + "\n" + contracts.JSONStartMarker + "\n" + string(b) + "\n" + contracts.JSONEndMarker
	}
	return contracts.JSONStartMarker + "\n" + string(b) + "\n" + contracts.JSONEndMarker
}

func makeWritableCleanup(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				_ = os.Chmod(p, 0o666)
			}
			return nil
		})
	})
}

func setupTestEnv(t *testing.T, runner agents.AgentRunner, checkRunner CheckRunner) (*Engine, *store.Store, string, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, true); err != nil {
		t.Fatalf("InitHome: %v", err)
	}

	repoParent := t.TempDir()
	makeWritableCleanup(t, repoParent)
	repo := filepath.Join(repoParent, "demo-repo")
	if err := os.MkdirAll(filepath.Join(repo, ".bitrail", "specs"), 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	mustGit(t, repo, "init", "-b", "main")
	mustGit(t, repo, "config", "user.email", "koda@test.local")
	mustGit(t, repo, "config", "user.name", "BitRail Test")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v1\" }\n"), 0o644); err != nil {
		t.Fatalf("write app.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".bitrail", "rules.md"), []byte("# Rules\n- Keep simple.\n"), 0o644); err != nil {
		t.Fatalf("write rules.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".bitrail", "specs", "INDEX.md"), []byte("# Index\n\n| Data | Run ID | Resumo | Arquivos-chave | Spec |\n| :--- | :--- | :--- | :--- | :--- |\n"), 0o644); err != nil {
		t.Fatalf("write INDEX.md: %v", err)
	}
	mustGit(t, repo, "add", ".")
	mustGit(t, repo, "commit", "-m", "initial")

	cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	cfg.Guardrails.WorktreeBaseDir = filepath.Join(home, "worktrees")
	cfg.Delivery.DefaultStrategy = "commit_only"
	cfg.Delivery.PRProvider = "none"

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"demo": {
				DisplayName:   "Demo App",
				Path:          repo,
				Stack:         "go",
				DefaultBranch: "main",
				Checks:        map[string]string{"test": "go test ./..."},
			},
		},
	}

	st := store.New(home)
	eng, err := NewEngine(Dependencies{
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
		HomeDir:      home,
		SkillsDir:    filepath.Join(home, "skills"),
		Runner:       runner,
		CheckRunner:  checkRunner,
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	return eng, st, home, repo
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, string(out))
	}
}

func sampleSpec(runID string) contracts.Spec {
	return contracts.Spec{
		SchemaVersion:  1,
		RunID:          runID,
		Title:          "update hello greeting",
		CommitType:     "feat",
		BranchSlug:     "hello-v2",
		Objective:      "Return v2 from Hello()",
		Priorities:     []string{"Simplicity"},
		Constraints:    []string{"Only touch app.go"},
		ExecutionOrder: []string{"demo"},
		ChangePlan: []contracts.ProjectChangePlan{
			{
				Project: "demo",
				Files: []contracts.FileChange{
					{Path: "app.go", Action: "modify", Intent: "Return v2"},
				},
				VerificationCommands: []string{"go test ./..."},
			},
		},
	}
}

type runIDBox struct {
	mu    sync.RWMutex
	id    string
	ready chan struct{}
	once  sync.Once
}

func newRunIDBox() *runIDBox {
	return &runIDBox{ready: make(chan struct{})}
}

func (b *runIDBox) Set(id string) {
	b.mu.Lock()
	b.id = id
	b.mu.Unlock()
	b.once.Do(func() { close(b.ready) })
}

func (b *runIDBox) Get() string {
	<-b.ready
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.id
}

func TestFSMHappyPathWithAnswersAndDelivery(t *testing.T) {
	runID := newRunIDBox()
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0: // Discovery
			if req.Mode != agents.ModeReadOnly {
				t.Errorf("discovery must be read_only, got %s", req.Mode)
			}
			return wrapJSON(t, "## Discovery Notes\nFound app.go.", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            runID.Get(),
				Status:           "needs_clarification",
				AffectedProjects: []string{"demo"},
				Questions: []contracts.Question{
					{
						ID:           "Q1",
						Project:      "demo",
						Topic:        "greeting",
						Question:     "Which greeting?",
						WhyItMatters: "Changes return value",
						Type:         "single_choice",
						Options:      []string{"v2", "v3"},
						Default:      "v2",
						Required:     true,
					},
				},
			}), nil
		case 1: // Spec
			if req.Mode != agents.ModeReadOnly {
				t.Errorf("spec must be read_only, got %s", req.Mode)
			}
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2: // Execute
			if req.Mode != agents.ModeExecute || req.Role != agents.RoleExecutor {
				t.Errorf("execute must use executor/execute, got %s/%s", req.Role, req.Mode)
			}
			// Simulate editing app.go in the isolated worktree.
			if err := os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644); err != nil {
				return "", err
			}
			return "EXECUTOR_SECRET_LOG_LINE: updated app.go", nil
		case 3: // Blind Critic
			if req.Mode != agents.ModeReadOnly {
				t.Errorf("critic must be read_only, got %s", req.Mode)
			}
			// Verify ADR-003 strict blindness: no execution log or discovery notes leaked.
			if strings.Contains(req.Prompt, "EXECUTOR_SECRET_LOG_LINE") {
				t.Errorf("Blind Critic prompt leaked 06-execution.log!")
			}
			if strings.Contains(req.Prompt, "Discovery Notes") {
				t.Errorf("Blind Critic prompt leaked 02-discovery.md!")
			}
			return wrapJSON(t, "", contracts.ReviewReport{
				SchemaVersion: 1,
				Pass:          1,
				Verdict:       "approve",
				SpecCompliance: contracts.SpecCompliance{
					PrioritiesRespected: true,
				},
			}), nil
		case 4: // Consolidate
			id := runID.Get()
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         id,
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{
						Project:           "demo",
						Filename:          fmt.Sprintf(".bitrail/specs/%s.md", id),
						IndexEntry:        fmt.Sprintf("| 2026-11-28 | `%s` | Hello v2 | `app.go` | [spec](%s.md) |", id, id),
						VerifiedContracts: []string{"Hello() returns v2"},
					},
				},
				MemoryUpdates: []contracts.MemoryUpdate{
					{Project: "demo", File: ".bitrail/rules.md", Action: "noop", Reason: "trivial change"},
				},
			}), nil
		default:
			return "", fmt.Errorf("unexpected runner call %d", idx)
		}
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo update hello greeting"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	id := sess.RunID()
	runID.Set(id)

	var states []store.RunState
	for ev := range sess.Events() {
		if ev.Type == EventStateChanged {
			states = append(states, ev.State)
		}
		if ev.Type == EventAwaitingHuman {
			switch ev.State {
			case store.StateAwaitingAnswers:
				if err := sess.SubmitAnswers(&contracts.AnswersReport{
					SchemaVersion: 1,
					RunID:         id,
					AnsweredAt:    time.Now().UTC().Format(time.RFC3339),
					Answers:       []contracts.Answer{{QuestionID: "Q1", SelectedOptions: []string{"v2"}}},
				}); err != nil {
					t.Fatalf("SubmitAnswers: %v", err)
				}
			case store.StateAwaitingSpecApproval:
				if err := sess.SubmitSpecDecision(SpecDecision{Action: "approve"}); err != nil {
					t.Fatalf("SubmitSpecDecision: %v", err)
				}
			case store.StateAwaitingDeliveryApproval:
				if err := sess.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"}); err != nil {
					t.Fatalf("SubmitDeliveryDecision: %v", err)
				}
			}
		}
	}

	res := <-sess.Done()
	if res.Err != nil {
		t.Fatalf("run failed: %v", res.Err)
	}
	if res.FinalState != store.StateDone {
		t.Fatalf("expected DONE, got %s", res.FinalState)
	}
	if res.Delivery == nil || len(res.Delivery.Repositories) != 1 || len(res.Delivery.Repositories[0].Commits) != 2 {
		t.Fatalf("expected 2 split commits (code + docs(bitrail)), got %+v", res.Delivery)
	}

	// Verify all expected artifacts exist in ~/.bitrail/runs/<run_id>/.
	for _, artifact := range []string{
		"01-context.md", "02-discovery.md", "03-questions.json", "04-answers.json",
		"05-spec.json", "05-spec.md", "06-execution.log", "06-gate1.json",
		"07-review.json", "08-consolidation.json", "09-delivery.json",
	} {
		if _, err := st.ReadArtifact(id, artifact); err != nil {
			t.Errorf("missing expected artifact %s: %v", artifact, err)
		}
	}

	// Verify expected FSM state sequence.
	expectedPrefix := []store.RunState{
		store.StateDiscovery,
		store.StateAwaitingAnswers,
		store.StateSpec,
		store.StateAwaitingSpecApproval,
		store.StateExecute,
		store.StateGate1,
		store.StateCritic,
		store.StateConsolidate,
		store.StateAwaitingDeliveryApproval,
		store.StateDelivery,
		store.StateDone,
	}
	if len(states) != len(expectedPrefix) {
		t.Fatalf("unexpected state transitions:\ngot:  %v\nwant: %v", states, expectedPrefix)
	}
	for i := range expectedPrefix {
		if states[i] != expectedPrefix[i] {
			t.Fatalf("state[%d]: got %s, want %s", i, states[i], expectedPrefix[i])
		}
	}
}

func TestFSMFastPathSkipsAwaitingAnswers(t *testing.T) {
	runID := newRunIDBox()
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0: // Discovery returns ready_for_spec
			return wrapJSON(t, "Clear requirements.", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            runID.Get(),
				Status:           "ready_for_spec",
				AffectedProjects: []string{"demo"},
				Questions:        []contracts.Question{},
			}), nil
		case 1: // Spec
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2: // Execute
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "done", nil
		case 3: // Critic
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		case 4: // Consolidate
			return wrapJSON(t, "", contracts.ConsolidationReport{SchemaVersion: 1, RunID: runID.Get()}), nil
		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo fast path"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())

	for ev := range sess.Events() {
		if ev.State == store.StateAwaitingAnswers {
			t.Fatalf("fast-path should skip AWAITING_ANSWERS")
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

	res := <-sess.Done()
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("expected DONE, got state=%s err=%v", res.FinalState, res.Err)
	}
}

func TestFSMFixPass1xRecoversFromGate1Failure(t *testing.T) {
	runID := newRunIDBox()
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0:
			return wrapJSON(t, "", contracts.QuestionsReport{SchemaVersion: 1, RunID: runID.Get(), Status: "ready_for_spec", Questions: []contracts.Question{}}), nil
		case 1:
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2: // Pass 1 Execute
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"bug\" }\n"), 0o644)
			return "pass 1", nil
		case 3: // FIX_PASS (Pass 2 Execute)
			if !strings.Contains(req.Prompt, "FIX_PASS") {
				t.Errorf("expected FIX_PASS marker in pass 2 prompt")
			}
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "pass 2 fixed", nil
		case 4: // Critic
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 2, Verdict: "approve"}), nil
		case 5: // Consolidate
			return wrapJSON(t, "", contracts.ConsolidationReport{SchemaVersion: 1, RunID: runID.Get()}), nil
		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	checks := &fakeCheckRunner{
		results: []CheckResult{
			{ExitCode: 1, DurationMs: 10, OutputTail: "FAIL TestHello"}, // Pass 1 fails
			{ExitCode: 0, DurationMs: 10, OutputTail: "PASS"},           // Pass 2 passes
		},
	}

	eng, _, _, _ := setupTestEnv(t, runner, checks)
	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo fix pass test"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())

	executeCount := 0
	for ev := range sess.Events() {
		if ev.Type == EventStateChanged && ev.State == store.StateExecute {
			executeCount++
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

	res := <-sess.Done()
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("expected DONE after 1 fix pass, got state=%s err=%v", res.FinalState, res.Err)
	}
	if executeCount != 2 {
		t.Fatalf("expected exactly 2 EXECUTE passes (Pass 1 + 1 FIX_PASS), got %d", executeCount)
	}
}

func TestFSMEscalatesAfterMaxFixPasses(t *testing.T) {
	runID := newRunIDBox()
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0:
			return wrapJSON(t, "", contracts.QuestionsReport{SchemaVersion: 1, RunID: runID.Get(), Status: "ready_for_spec", Questions: []contracts.Question{}}), nil
		case 1:
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2, 4: // Pass 1 & Pass 2 Execute
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"bad\" }\n"), 0o644)
			return "edited", nil
		case 3, 5: // Blind Critic rejects both passes (even if it tried to say approve, blocker forces reject)
			return wrapJSON(t, "", contracts.ReviewReport{
				SchemaVersion: 1,
				Pass:          1,
				Verdict:       "approve", // Go invariant forces reject because of blocker!
				Defects: []contracts.Defect{
					{ID: "D1", Severity: "blocker", Project: "demo", File: "app.go", Issue: "still returns bad"},
				},
			}), nil
		default:
			return "", fmt.Errorf("circuit breaker breached: unexpected call %d", idx)
		}
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo escalate test"})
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
	if res.Err != nil {
		t.Fatalf("expected clean escalation without system error, got %v", res.Err)
	}
	if res.FinalState != store.StateEscalated {
		t.Fatalf("expected ESCALATED, got %s", res.FinalState)
	}
	if wt := res.Worktrees["demo"]; wt == "" {
		t.Fatalf("expected worktree path to be preserved on ESCALATED")
	} else if _, err := os.Stat(wt); err != nil {
		t.Fatalf("expected preserved worktree to exist on disk: %v", err)
	}
}

func TestFSMBudgetGuardTriggersSingleCompactionPass(t *testing.T) {
	runID := newRunIDBox()
	compactionCalled := 0
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0:
			return wrapJSON(t, "", contracts.QuestionsReport{SchemaVersion: 1, RunID: runID.Get(), Status: "ready_for_spec", Questions: []contracts.Question{}}), nil
		case 1:
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2:
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "edited", nil
		case 3:
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		case 4: // Consolidate writes > 150 lines into .bitrail/rules.md to trigger Budget Guard!
			bloated := make([]string, 170)
			for i := range bloated {
				bloated[i] = fmt.Sprintf("- Rule line %d", i+1)
			}
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         runID.Get(),
				MemoryUpdates: []contracts.MemoryUpdate{
					{
						Project:     "demo",
						File:        ".bitrail/rules.md",
						Action:      "upsert_section",
						SectionOrID: "## Bloated",
						Content:     "## Bloated\n" + strings.Join(bloated, "\n"),
						Reason:      "test budget guard",
					},
				},
			}), nil
		case 5: // Budget Guard COMPACT_REQUIRED pass (1/1)
			compactionCalled++
			if !strings.Contains(req.Prompt, "COMPACT_REQUIRED") {
				t.Errorf("expected COMPACT_REQUIRED prompt")
			}
			return wrapJSON(t, "", contracts.CompactionReport{
				SchemaVersion: 1,
				Files: map[string]string{
					".bitrail/rules.md": "# Rules\n- Compacted rule 1.\n- Compacted rule 2.\n",
				},
			}), nil
		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	eng.deps.Config.Guardrails.ConsolidateMode = "always_llm"
	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo budget guard"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())

	for ev := range sess.Events() {
		if ev.Type == EventAwaitingHuman {
			switch ev.State {
			case store.StateAwaitingSpecApproval:
				_ = sess.SubmitSpecDecision(SpecDecision{Action: "approve"})
			case store.StateAwaitingDeliveryApproval:
				_ = sess.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"})
			}
		}
	}

	res := <-sess.Done()
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("expected DONE, got state=%s err=%v", res.FinalState, res.Err)
	}
	if compactionCalled != 1 {
		t.Fatalf("expected exactly 1 compaction pass, got %d", compactionCalled)
	}
}

func TestInitRepoCreatesBaselineAndPreservesExisting(t *testing.T) {
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		if req.Mode != agents.ModeReadOnly {
			t.Errorf("init-repo must run in read_only mode, got %s", req.Mode)
		}
		return wrapJSON(t, "", contracts.InitRepoReport{
			SchemaVersion: 1,
			Project:       "demo",
			Files: map[string]string{
				"AGENTS.md":            "# Demo Agents\n",
				".bitrail/context.md":     "# Context\n",
				".bitrail/rules.md":       "# New Rules\n",
				".bitrail/decisions.md":   "# Decisions\n",
				".bitrail/specs/INDEX.md": "# Index\n",
			},
		}), nil
	}

	eng, _, home, repo := setupTestEnv(t, runner, &fakeCheckRunner{})
	deps := Dependencies{
		Config:       eng.deps.Config,
		ProjectsFile: eng.deps.ProjectsFile,
		HomeDir:      home,
		SkillsDir:    filepath.Join(home, "skills"),
		Runner:       runner,
	}

	// .bitrail/rules.md and .bitrail/specs/INDEX.md already exist in setupTestEnv -> should be skipped when Force=false.
	res, err := InitRepo(context.Background(), deps, InitRepoOptions{ProjectID: "@demo", Force: false})
	if err != nil {
		t.Fatalf("InitRepo: %v", err)
	}
	if len(res.Created) != 3 || len(res.Skipped) != 2 {
		t.Fatalf("expected 3 created and 2 skipped, got created=%v skipped=%v", res.Created, res.Skipped)
	}
	if _, err := os.Stat(filepath.Join(repo, "AGENTS.md")); err != nil {
		t.Fatalf("expected AGENTS.md to be created: %v", err)
	}
}

func TestFSMResumeAfterExecuteTimeoutReusesWorktreeAndArtifacts(t *testing.T) {
	runID := newRunIDBox()
	var sawResumePrompt bool
	var sawExistingPartialEdit bool
	var sawOperatorNotes bool
	resumedCalls := 0

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		switch idx {
		case 0: // Initial Discovery
			return wrapJSON(t, "## Discovery\nMapped @demo.", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            runID.Get(),
				Status:           "ready_for_spec",
				AffectedProjects: []string{"demo"},
				Questions:        []contracts.Question{},
			}), nil
		case 1: // Initial Spec
			return wrapJSON(t, "", sampleSpec(runID.Get())), nil
		case 2: // Initial Execute writes partial code then times out
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"partial\" }\n"), 0o644)
			return "", fmt.Errorf("agent timed out: %w", context.DeadlineExceeded)
		case 3: // Resumed Execute — must skip Discovery/Spec and reuse dirty worktree!
			resumedCalls++
			if strings.Contains(req.Prompt, "# MODE: RESUME") {
				sawResumePrompt = true
			}
			if strings.Contains(req.Prompt, "# OPERATOR INSTRUCTIONS (resume)") && strings.Contains(req.Prompt, "use absolute plugin path") {
				sawOperatorNotes = true
			}
			if data, err := os.ReadFile(filepath.Join(req.WorkDir, "app.go")); err == nil && strings.Contains(string(data), "partial") {
				sawExistingPartialEdit = true
			}
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "completed resumed execute", nil
		case 4: // Blind Critic
			resumedCalls++
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		case 5: // Consolidate
			resumedCalls++
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         runID.Get(),
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{
						Project:    "demo",
						Filename:   ".bitrail/specs/" + runID.Get() + ".md",
						IndexEntry: "| 2026-11-30 | " + runID.Get() + " | Resumed run | app.go | spec.md |",
					},
				},
			}), nil
		default:
			return "", fmt.Errorf("unexpected runner call %d (Discovery/Spec should not re-run on resume)", idx)
		}
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	eng.deps.Config.Guardrails.ConsolidateMode = "always_llm"
	sess1, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo resume after timeout"})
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
	if res1.FinalState != store.StateError || res1.Err == nil {
		t.Fatalf("expected ERROR after simulated timeout, got state=%s err=%v", res1.FinalState, res1.Err)
	}

	// Resume the failed run
	sess2, err := eng.Resume(context.Background(), ResumeOptions{RunID: runID.Get(), Instructions: "  use absolute plugin path  "})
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
		t.Fatalf("expected resumed run to reach DONE, got state=%s err=%v", res2.FinalState, res2.Err)
	}
	if !sawResumePrompt {
		t.Fatal("expected resumed Execute prompt to contain '# MODE: RESUME'")
	}
	if !sawOperatorNotes {
		t.Fatal("expected resumed Execute prompt to carry the operator instructions")
	}
	if notes, err := st.ReadArtifact(runID.Get(), resumeNotesArtifact); err != nil || !strings.Contains(string(notes), "use absolute plugin path") {
		t.Fatalf("expected resume-notes.md with the instructions, got %q err=%v", notes, err)
	}
	if !sawExistingPartialEdit {
		t.Fatal("expected resumed Execute to reuse existing dirty worktree with partial edit")
	}
	if resumedCalls != 3 {
		t.Fatalf("expected exactly 3 LLM calls on resume (Execute + Critic + Consolidate), got %d", resumedCalls)
	}
	meta, err := st.LoadMeta(runID.Get())
	if err != nil || meta.State != store.StateDone || meta.Error != "" {
		t.Fatalf("expected clean DONE meta after resume, got meta=%+v err=%v", meta, err)
	}
}
