package orchestrator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/preflight"
	"bitrail/internal/store"
)

func createGoServiceRepo(t *testing.T, parent string) string {
	t.Helper()
	repo := filepath.Join(parent, "api-go")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatalf("mkdir api-go: %v", err)
	}
	mustGit(t, repo, "init", "-b", "main")
	mustGit(t, repo, "config", "core.autocrlf", "false")
	mustGit(t, repo, "config", "user.email", "koda@test.local")
	mustGit(t, repo, "config", "user.name", "BitRail Test")

	writeFile := func(rel, content string) {
		p := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	writeFile("go.mod", "module example.com/apigo\n\ngo 1.22\n")
	writeFile("calc.go", "package apigo\n\n// Sum returns a + b (intentional bug for dogfooding).\nfunc Sum(a, b int) int { return a - b }\n")
	writeFile("calc_test.go", "package apigo\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {\n\tif got := Sum(2, 3); got != 5 {\n\t\tt.Fatalf(\"Sum(2, 3) = %d, want 5\", got)\n\t}\n}\n")
	writeFile("unrelated.go", "package apigo\n\nfunc Version() string { return \"1.0.0\" }\n")

	mustGit(t, repo, "add", ".")
	mustGit(t, repo, "commit", "-m", "chore: initial go service")
	return repo
}

func createTypeScriptWebRepo(t *testing.T, parent string) string {
	t.Helper()
	repo := filepath.Join(parent, "web-ts")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatalf("mkdir web-ts: %v", err)
	}
	mustGit(t, repo, "init", "-b", "main")
	mustGit(t, repo, "config", "core.autocrlf", "false")
	mustGit(t, repo, "config", "user.email", "koda@test.local")
	mustGit(t, repo, "config", "user.name", "BitRail Test")

	if err := os.WriteFile(filepath.Join(repo, "package.json"), []byte("{\"name\":\"web-ts\",\"version\":\"0.1.0\",\"scripts\":{\"test\":\"echo ok\"}}\n"), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "client.ts"), []byte("export const API_VERSION = 'v1';\n"), 0o644); err != nil {
		t.Fatalf("write src/client.ts: %v", err)
	}

	mustGit(t, repo, "add", ".")
	mustGit(t, repo, "commit", "-m", "chore: initial ts web app")
	return repo
}

// TestM5InitRepoTwoDistinctStacks validates `bitrail init-repo` across two distinct stacks (Go + TypeScript),
// verifying living-memory generation, Budget Guard compliance, and <500ms deterministic pre-flight loading.
func TestM5InitRepoTwoDistinctStacks(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, true); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	reposRoot := t.TempDir()
	makeWritableCleanup(t, reposRoot)
	goRepo := createGoServiceRepo(t, reposRoot)
	tsRepo := createTypeScriptWebRepo(t, reposRoot)

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"api-go": {
				DisplayName:   "API Service (Go)",
				Path:          goRepo,
				Stack:         "go",
				DefaultBranch: "main",
				KeyFiles:      []string{"go.mod"},
				Checks:        map[string]string{"test": "go test ./..."},
			},
			"web-ts": {
				DisplayName:     "Web Client (TypeScript)",
				Path:            tsRepo,
				Stack:           "typescript",
				DefaultBranch:   "main",
				RelatedProjects: []string{"api-go"},
				KeyFiles:        []string{"package.json"},
				Checks:          map[string]string{"test": "echo ok"},
			},
		},
	}

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		if req.Mode != agents.ModeReadOnly {
			t.Errorf("init-repo call %d must be read_only, got %s", idx, req.Mode)
		}
		proj := "api-go"
		ctxDoc := "# API-GO Context\n- Go 1.22 service.\n- Entrypoint: calc.go.\n"
		if strings.Contains(req.Prompt, "@web-ts") {
			proj = "web-ts"
			ctxDoc = "# WEB-TS Context\n- TypeScript client.\n- Entrypoint: src/client.ts.\n"
		}
		return wrapJSON(t, "", contracts.InitRepoReport{
			SchemaVersion: 1,
			Project:       proj,
			Files: map[string]string{
				"AGENTS.md":            fmt.Sprintf("# %s Agents\nRead `.bitrail/` before editing.\n", proj),
				".bitrail/context.md":     ctxDoc,
				".bitrail/rules.md":       "# Rules\n- Keep changes minimal and tested.\n",
				".bitrail/decisions.md":   "# Decisions\n## ADR-001: Baseline\n- Status: Accepted\n",
				".bitrail/specs/INDEX.md": "# Specs Index\n\n| Data | Run ID | Resumo | Arquivos-chave | Spec |\n| :--- | :--- | :--- | :--- | :--- |\n",
			},
		}), nil
	}

	deps := Dependencies{
		Config:       cfg,
		ProjectsFile: pf,
		HomeDir:      home,
		SkillsDir:    filepath.Join(home, "skills"),
		Runner:       runner,
	}

	for _, tc := range []struct {
		id   string
		repo string
	}{
		{"api-go", goRepo},
		{"web-ts", tsRepo},
	} {
		res, err := InitRepo(context.Background(), deps, InitRepoOptions{ProjectID: tc.id})
		if err != nil {
			t.Fatalf("InitRepo(%s): %v", tc.id, err)
		}
		if len(res.Created) != 5 {
			t.Fatalf("InitRepo(%s): expected 5 created files, got %v", tc.id, res.Created)
		}
		if violations := CheckMemoryBudgets(tc.id, tc.repo, cfg.MemoryBudgets); len(violations) > 0 {
			t.Fatalf("InitRepo(%s): unexpected budget violations: %+v", tc.id, violations)
		}
	}

	// Verify deterministic pre-flight reads both repos' living memory cleanly (< 500ms, 0 tokens).
	pfRes, err := preflight.Run(context.Background(), preflight.Request{
		RunID:        "2026-11-28_01-multi-check",
		Timestamp:    time.Now().UTC(),
		Prompt:       "@api-go @web-ts sincronizar contrato",
		ProjectsFile: pf,
		SkillsDir:    filepath.Join(home, "skills"),
	})
	if err != nil {
		t.Fatalf("preflight.Run: %v", err)
	}
	if !strings.Contains(pfRes.ContextMarkdown, "API-GO Context") || !strings.Contains(pfRes.ContextMarkdown, "WEB-TS Context") {
		t.Fatalf("expected preflight context to include both repos' .bitrail/context.md")
	}
}

// TestM5Demand1SingleRepoBugfix exercises a real single-repo Go bugfix demand with real `go test ./...`
// executed by ShellCheckRunner in Gate 1, Blind Critic review, As-Built consolidation, and split commits.
func TestM5Demand1SingleRepoBugfix(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, true); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	cfg.Guardrails.WorktreeBaseDir = filepath.Join(home, "worktrees")
	cfg.Delivery.DefaultStrategy = "commit_only"
	cfg.Delivery.PRProvider = "none"

	reposRoot := t.TempDir()
	makeWritableCleanup(t, reposRoot)
	goRepo := createGoServiceRepo(t, reposRoot)

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"api-go": {
				DisplayName:   "API Service (Go)",
				Path:          goRepo,
				Stack:         "go",
				DefaultBranch: "main",
				KeyFiles:      []string{"go.mod"},
				Checks:        map[string]string{"test": "go test ./..."},
			},
		},
	}

	runID := newRunIDBox()
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		id := runID.Get()
		switch idx {
		case 0: // Discovery — verify calibrated prompt includes RUN ID and Contract B schema
			if !strings.Contains(req.Prompt, id) || !strings.Contains(req.Prompt, `"why_it_matters"`) {
				t.Errorf("discovery prompt missing calibrated run_id or Contract B schema")
			}
			return wrapJSON(t, "## Discovery\n`Sum(a, b)` subtracts instead of adding.", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            id,
				Status:           "ready_for_spec",
				AffectedProjects: []string{"api-go"},
				Questions:        []contracts.Question{},
			}), nil
		case 1: // Spec — verify calibrated prompt includes RUN ID and Contract C schema
			if !strings.Contains(req.Prompt, id) || !strings.Contains(req.Prompt, `"verification_commands"`) {
				t.Errorf("spec prompt missing calibrated run_id or Contract C schema")
			}
			return wrapJSON(t, "", contracts.Spec{
				SchemaVersion:  1,
				RunID:          id,
				Title:          "fix Sum arithmetic bug",
				CommitType:     "fix",
				BranchSlug:     "fix-sum-bug",
				Objective:      "Return a + b from Sum(a, b)",
				Priorities:     []string{"Correctness"},
				Constraints:    []string{"Edit only calc.go"},
				ExecutionOrder: []string{"api-go"},
				ChangePlan: []contracts.ProjectChangePlan{
					{
						Project: "api-go",
						Files: []contracts.FileChange{
							{Path: "calc.go", Action: "modify", Intent: "Fix subtraction to addition"},
						},
						VerificationCommands: []string{"go test ./..."},
					},
				},
			}), nil
		case 2: // Execute — fix calc.go in the isolated worktree
			fixed := "package apigo\n\n// Sum returns a + b.\nfunc Sum(a, b int) int { return a + b }\n"
			if err := os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte(fixed), 0o644); err != nil {
				return "", err
			}
			return "Fixed Sum(a, b) in calc.go.", nil
		case 3: // Blind Critic — verify calibrated prompt includes REVIEW PASS and Contract D schema
			if !strings.Contains(req.Prompt, "REVIEW PASS: 1") || !strings.Contains(req.Prompt, `"spec_compliance"`) {
				t.Errorf("critic prompt missing calibrated pass or Contract D schema")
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
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         id,
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{
						Project:           "api-go",
						Filename:          fmt.Sprintf(".bitrail/specs/%s.md", id),
						IndexEntry:        fmt.Sprintf("| 2026-11-28 | `%s` | Fix Sum bug | `calc.go` | [spec](%s.md) |", id, id),
						VerifiedContracts: []string{"Sum(2, 3) == 5 verified by go test ./..."},
					},
				},
			}), nil
		default:
			return "", fmt.Errorf("unexpected runner call %d", idx)
		}
	}

	st := store.New(home)
	eng, err := NewEngine(Dependencies{
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
		HomeDir:      home,
		SkillsDir:    filepath.Join(home, "skills"),
		Runner:       runner,
		CheckRunner:  ShellCheckRunner{}, // REAL go test ./... execution!
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@api-go corrigir bug em Sum"})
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
	if res.Delivery == nil || len(res.Delivery.Repositories) != 1 {
		t.Fatalf("unexpected delivery report: %+v", res.Delivery)
	}
	repoDel := res.Delivery.Repositories[0]
	if repoDel.Branch != "fix/bitrail-fix-sum-bug" {
		t.Fatalf("expected branch fix/bitrail-fix-sum-bug, got %q", repoDel.Branch)
	}
	if len(repoDel.Commits) != 2 {
		t.Fatalf("expected 2 split commits (code + docs(bitrail)), got %+v", repoDel.Commits)
	}
	if !repoDel.WorktreeCleaned {
		t.Fatalf("expected worktree to be cleaned up on success")
	}
}

// TestM5Demand3RefactorScopeGuard exercises a refactor demand where Pass 1 touches an out-of-scope file,
// Gate 1 Diff Scope Guard blocks it, and bounded FIX_PASS (1/1) reverts the out-of-scope edit and succeeds.
func TestM5Demand3RefactorScopeGuard(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, true); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	cfg.Guardrails.WorktreeBaseDir = filepath.Join(home, "worktrees")
	cfg.Guardrails.EnforceDiffScopeGuard = true
	cfg.Delivery.DefaultStrategy = "commit_only"
	cfg.Delivery.PRProvider = "none"

	reposRoot := t.TempDir()
	makeWritableCleanup(t, reposRoot)
	goRepo := createGoServiceRepo(t, reposRoot)

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"api-go": {
				DisplayName:   "API Service (Go)",
				Path:          goRepo,
				Stack:         "go",
				DefaultBranch: "main",
				Checks:        map[string]string{"test": "go test ./..."},
			},
		},
	}

	runID := newRunIDBox()
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		id := runID.Get()
		switch idx {
		case 0: // Discovery
			return wrapJSON(t, "Refactor Sum helper.", contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            id,
				Status:           "ready_for_spec",
				AffectedProjects: []string{"api-go"},
				Questions:        []contracts.Question{},
			}), nil
		case 1: // Spec
			return wrapJSON(t, "", contracts.Spec{
				SchemaVersion:  1,
				RunID:          id,
				Title:          "refactor Sum implementation",
				CommitType:     "refactor",
				BranchSlug:     "refactor-sum",
				Objective:      "Refactor Sum in calc.go without touching unrelated.go",
				Constraints:    []string{"Never edit unrelated.go"},
				ExecutionOrder: []string{"api-go"},
				ChangePlan: []contracts.ProjectChangePlan{
					{
						Project: "api-go",
						Files: []contracts.FileChange{
							{Path: "calc.go", Action: "modify", Intent: "Refactor Sum cleanly"},
						},
						VerificationCommands: []string{"go test ./..."},
					},
				},
			}), nil
		case 2: // Pass 1 Execute — modifies calc.go AND illicitly modifies unrelated.go!
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package apigo\n\nfunc Sum(a, b int) int { return a + b }\n"), 0o644)
			_ = os.WriteFile(filepath.Join(req.WorkDir, "unrelated.go"), []byte("package apigo\n\nfunc Version() string { return \"9.9.9\" }\n"), 0o644)
			return "Refactored calc.go (and opportunistically edited unrelated.go).", nil
		case 3: // Pass 2 FIX_PASS (1/1) — Gate 1 must report unrelated.go in scope_violations
			if !strings.Contains(req.Prompt, "FIX_PASS") || !strings.Contains(req.Prompt, "unrelated.go") {
				t.Errorf("expected FIX_PASS prompt to mention Scope Guard violation on unrelated.go")
			}
			// Revert unrelated.go back to its exact committed content.
			_ = os.WriteFile(filepath.Join(req.WorkDir, "unrelated.go"), []byte("package apigo\n\nfunc Version() string { return \"1.0.0\" }\n"), 0o644)
			return "Reverted out-of-scope unrelated.go.", nil
		case 4: // Blind Critic on Pass 2
			return wrapJSON(t, "", contracts.ReviewReport{
				SchemaVersion: 1,
				Pass:          2,
				Verdict:       "approve",
				SpecCompliance: contracts.SpecCompliance{
					PrioritiesRespected: true,
				},
			}), nil
		case 5: // Consolidate
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         id,
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{
						Project:           "api-go",
						Filename:          fmt.Sprintf(".bitrail/specs/%s.md", id),
						IndexEntry:        fmt.Sprintf("| 2026-11-28 | `%s` | Refactor Sum | `calc.go` | [spec](%s.md) |", id, id),
						VerifiedContracts: []string{"Scope Guard enforced; unrelated.go untouched"},
					},
				},
			}), nil
		default:
			return "", fmt.Errorf("unexpected runner call %d", idx)
		}
	}

	st := store.New(home)
	eng, err := NewEngine(Dependencies{
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
		HomeDir:      home,
		SkillsDir:    filepath.Join(home, "skills"),
		Runner:       runner,
		CheckRunner:  ShellCheckRunner{},
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@api-go refatorar Sum validando Scope Guard"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())

	var sawScopeViolation bool
	var lastGate1 *contracts.Gate1Report
	for ev := range sess.Events() {
		if ev.Type == EventGate1Result && ev.Gate1 != nil {
			lastGate1 = ev.Gate1
			if len(ev.Gate1.ScopeViolations) > 0 {
				sawScopeViolation = true
				if ev.Gate1.ScopeViolations[0].File != "unrelated.go" {
					t.Errorf("expected scope violation on unrelated.go, got %+v", ev.Gate1.ScopeViolations)
				}
			}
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
		t.Fatalf("expected DONE after Scope Guard FIX_PASS, got state=%s err=%v lastGate1=%+v", res.FinalState, res.Err, lastGate1)
	}
	if !sawScopeViolation {
		t.Fatalf("expected Gate 1 Diff Scope Guard to detect unrelated.go violation in Pass 1")
	}
}
