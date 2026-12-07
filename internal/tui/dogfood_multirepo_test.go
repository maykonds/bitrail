package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/orchestrator"
	"bitrail/internal/store"
	"bitrail/internal/tui/panes"
)

func initTempGitRepoFiles(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	repoDir := filepath.Join(root, name)

	runGit := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
		}
	}

	if err := os.MkdirAll(filepath.Join(repoDir, ".bitrail", "specs"), 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	for rel, content := range files {
		p := filepath.Join(repoDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	runGit(repoDir, "init", "-b", "main")
	runGit(repoDir, "config", "core.autocrlf", "false")
	runGit(repoDir, "config", "user.email", "bitrail-test@example.com")
	runGit(repoDir, "config", "user.name", "BitRail Test")
	runGit(repoDir, "add", ".")
	runGit(repoDir, "commit", "-m", "chore: initial commit")

	t.Cleanup(func() {
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err == nil && info != nil {
				_ = os.Chmod(p, 0o777)
			}
			return nil
		})
	})
	return repoDir
}

func buildFakeGHBinary(t *testing.T, logPath string) string {
	t.Helper()
	binDir := t.TempDir()
	srcPath := filepath.Join(binDir, "fake_gh.go")
	binPath := filepath.Join(binDir, "fake-gh")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}

	src := fmt.Sprintf(`package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	var bodyFile, head string
	for i := 0; i < len(os.Args); i++ {
		if os.Args[i] == "--body-file" && i+1 < len(os.Args) {
			bodyFile = os.Args[i+1]
		}
		if os.Args[i] == "--head" && i+1 < len(os.Args) {
			head = os.Args[i+1]
		}
	}
	wd, _ := os.Getwd()
	proj := filepath.Base(wd)
	bodyBytes, _ := os.ReadFile(bodyFile)
	entry := fmt.Sprintf("PROJ=%%s HEAD=%%s ARGS=%%s\nBODY:\n%%s\n---\n", proj, head, strings.Join(os.Args[1:], " "), string(bodyBytes))
	f, err := os.OpenFile(%q, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		_, _ = f.WriteString(entry)
		_ = f.Close()
	}
	fmt.Printf("https://github.com/bitrail-dogfood/%%s/pull/1\n", proj)
}
`, logPath)

	if err := os.WriteFile(srcPath, []byte(src), 0o644); err != nil {
		t.Fatalf("write fake_gh.go: %v", err)
	}
	cmd := exec.Command("go", "build", "-o", binPath, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake-gh: %v\n%s", err, string(out))
	}
	return binPath
}

type multiRepoTUIRunner struct {
	mu    sync.Mutex
	calls int
}

func (f *multiRepoTUIRunner) Name() string                 { return "fake-multi" }
func (f *multiRepoTUIRunner) CheckBinary() (string, error) { return "fake-multi", nil }
func (f *multiRepoTUIRunner) BuildArgs(req agents.Request) ([]string, string, error) {
	return []string{"-p"}, "fake-model", nil
}

func (f *multiRepoTUIRunner) Run(ctx context.Context, req agents.Request) (<-chan agents.StreamEvent, <-chan agents.Result) {
	evCh := make(chan agents.StreamEvent, 4)
	resCh := make(chan agents.Result, 1)

	go func() {
		defer close(evCh)
		defer close(resCh)

		f.mu.Lock()
		f.calls++
		callNum := f.calls
		f.mu.Unlock()

		evCh <- agents.StreamEvent{
			Timestamp: time.Now().UTC(),
			Type:      agents.EventText,
			Text:      fmt.Sprintf("multi-repo step %d (%s/%s)", callNum, req.Role, req.Mode),
		}

		switch callNum {
		case 1: // Discovery
			qr := contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            "run-multi",
				Status:           "needs_clarification",
				AffectedProjects: []string{"api-go", "web-ts"},
				Questions: []contracts.Question{
					{
						ID:           "Q1",
						Project:      "api-go",
						Topic:        "endpoint",
						Question:     "Expor campo status em /health?",
						WhyItMatters: "Define contrato compartilhado entre @api-go e @web-ts",
						Type:         "single_choice",
						Options:      []string{"sim", "nao"},
						Default:      "sim",
						Required:     true,
					},
				},
			}
			resCh <- agents.Result{Output: wrapJSON("## Discovery Multi-Repo\nMapped @api-go and @web-ts.", qr)}

		case 2: // Spec
			sp := contracts.Spec{
				SchemaVersion:  1,
				RunID:          "run-multi",
				Title:          "Adicionar endpoint /health compartilhado",
				CommitType:     "feat",
				BranchSlug:     "health-endpoint",
				Objective:      "Expor /health no @api-go e consumir no @web-ts",
				Priorities:     []string{"Compatibilidade de contrato"},
				Constraints:    []string{"Sem novas dependencias"},
				ExecutionOrder: []string{"api-go", "web-ts"},
				ChangePlan: []contracts.ProjectChangePlan{
					{
						Project: "api-go",
						Files: []contracts.FileChange{
							{Path: "health.go", Action: "modify", Intent: "Retornar status ok"},
						},
						VerificationCommands: []string{"go test ./..."},
					},
					{
						Project: "web-ts",
						Files: []contracts.FileChange{
							{Path: "src/health.ts", Action: "modify", Intent: "Consumir /health"},
						},
						VerificationCommands: []string{"echo ok"},
					},
				},
			}
			resCh <- agents.Result{Output: wrapJSON("", sp)}

		case 3: // Execute @api-go
			if err := os.WriteFile(filepath.Join(req.WorkDir, "health.go"), []byte("package apigo\n\nfunc Health() string { return \"ok\" }\n"), 0o644); err != nil {
				resCh <- agents.Result{Err: err}
				return
			}
			resCh <- agents.Result{Output: "Updated health.go in @api-go"}

		case 4: // Execute @web-ts
			if err := os.WriteFile(filepath.Join(req.WorkDir, "src", "health.ts"), []byte("export const HEALTH_ENDPOINT = '/health';\nexport const EXPECTED_STATUS = 'ok';\n"), 0o644); err != nil {
				resCh <- agents.Result{Err: err}
				return
			}
			resCh <- agents.Result{Output: "Updated src/health.ts in @web-ts"}

		case 5: // Blind Critic
			rv := contracts.ReviewReport{
				SchemaVersion: 1,
				Pass:          1,
				Verdict:       "approve",
				SpecCompliance: contracts.SpecCompliance{
					PrioritiesRespected: true,
				},
			}
			resCh <- agents.Result{Output: wrapJSON("", rv)}

		default: // Consolidate
			cr := contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         "run-multi",
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{
						Project:           "api-go",
						Filename:          ".bitrail/specs/2026-11-28_01-health-endpoint.md",
						IndexEntry:        "| 2026-11-28 | run-multi | Endpoint /health | `health.go` | [spec](2026-11-28_01-health-endpoint.md) |",
						VerifiedContracts: []string{"Health() returns ok"},
					},
					{
						Project:           "web-ts",
						Filename:          ".bitrail/specs/2026-11-28_01-health-endpoint.md",
						IndexEntry:        "| 2026-11-28 | run-multi | Consumir /health | `src/health.ts` | [spec](2026-11-28_01-health-endpoint.md) |",
						VerifiedContracts: []string{"HEALTH_ENDPOINT targets /health"},
					},
				},
			}
			resCh <- agents.Result{Output: wrapJSON("", cr)}
		}
	}()
	return evCh, resCh
}

// TestM5Demand2MultiRepoEndToEndThroughTUI verifies the DONE WHEN acceptance criterion:
// A multi-repo demand (@api-go @web-ts) traverses end-to-end through the Bubble Tea TUI:
// Nova Demanda -> Pre-flight -> Discovery -> Perguntas -> Spec -> Worktree Execute ->
// Gate 1 + Blind Critic -> As-Built & .bitrail/ -> Branch + Commits + Push + PR (with sibling PR link).
func TestM5Demand2MultiRepoEndToEndThroughTUI(t *testing.T) {
	apiRepo := initTempGitRepoFiles(t, "api-go", map[string]string{
		"go.mod":               "module example.com/apigo\n\ngo 1.22\n",
		"health.go":            "package apigo\n\nfunc Health() string { return \"\" }\n",
		"health_test.go":       "package apigo\n\nimport \"testing\"\n\nfunc TestHealth(t *testing.T) { if Health() != \"ok\" { t.Fatal(\"not ok\") } }\n",
		".bitrail/context.md":     "# api-go Context\n",
		".bitrail/specs/INDEX.md": "# Index\n\n| Data | Run ID | Resumo | Arquivos-chave | Spec |\n| :--- | :--- | :--- | :--- | :--- |\n",
	})
	webRepo := initTempGitRepoFiles(t, "web-ts", map[string]string{
		"package.json":         "{\"name\":\"web-ts\",\"version\":\"0.1.0\"}\n",
		"src/health.ts":        "export const HEALTH_ENDPOINT = '';\n",
		".bitrail/context.md":     "# web-ts Context\n",
		".bitrail/specs/INDEX.md": "# Index\n\n| Data | Run ID | Resumo | Arquivos-chave | Spec |\n| :--- | :--- | :--- | :--- | :--- |\n",
	})

	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, true); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	cfg.Guardrails.UseGitWorktree = true
	cfg.Guardrails.WorktreeBaseDir = filepath.Join(home, "worktrees")
	cfg.Delivery.DefaultStrategy = "commit_push_pr"
	cfg.Delivery.PRProvider = "gh"
	if err := config.SaveConfig(filepath.Join(home, "config.yaml"), cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"api-go": {
				DisplayName:   "API Go",
				Path:          apiRepo,
				Stack:         "go",
				DefaultBranch: "main",
				Checks:        map[string]string{"test": "go test ./..."},
			},
			"web-ts": {
				DisplayName:     "Web TS",
				Path:            webRepo,
				Stack:           "typescript",
				DefaultBranch:   "main",
				RelatedProjects: []string{"api-go"},
				Checks:          map[string]string{"test": "echo ok"},
			},
		},
	}
	if err := config.SaveProjects(filepath.Join(home, "projects.yaml"), pf); err != nil {
		t.Fatalf("SaveProjects: %v", err)
	}

	ghLogPath := filepath.Join(t.TempDir(), "gh.log")
	fakeGH := buildFakeGHBinary(t, ghLogPath)

	var pushedMu sync.Mutex
	var pushedBranches []string

	runner := &multiRepoTUIRunner{}
	app := NewApp(Options{
		HomeDir:      home,
		Config:       cfg,
		ProjectsFile: pf,
		Store:        store.New(home),
		RunnerFactory: func(agentName string, agCfg config.AgentConfig) (agents.AgentRunner, error) {
			return runner, nil
		},
		CheckRunner: orchestrator.ShellCheckRunner{}, // REAL go test ./... on @api-go + echo ok on @web-ts
		GHBinary:    fakeGH,
		PushFunc: func(ctx context.Context, workDir, branch string) error {
			pushedMu.Lock()
			pushedBranches = append(pushedBranches, filepath.Base(workDir)+":"+branch)
			pushedMu.Unlock()
			return nil
		},
	})
	app.Update(tea.WindowSizeMsg{Width: 132, Height: 40})
	drv := newTUIDriver(t, app)

	// 1. Open [n] Nova Demanda modal and submit multi-repo prompt `@api-go @web-ts ...`.
	drv.sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	for _, r := range "@api-go @web-ts adicionar endpoint /health" {
		drv.sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	drv.sendKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !app.hasActiveRuns() {
		t.Fatalf("expected active multi-repo session, status=%q", app.statusMsg)
	}

	// 2. Wait for AWAITING_ANSWERS and submit via Ctrl+S.
	drv.waitUntil(func() bool {
		return app.rightPane.QuestionsActive && app.rightPane.ActiveTab == panes.TabQuestions
	})
	drv.sendKey(tea.KeyMsg{Type: tea.KeyCtrlS})

	// 3. Wait for AWAITING_SPEC_APPROVAL and approve via 'a'.
	drv.waitUntil(func() bool {
		return app.rightPane.SpecApprovalActive && app.rightPane.ActiveTab == panes.TabSpec
	})
	drv.sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})

	// 4. Wait for AWAITING_DELIVERY_APPROVAL (default strategy: commit_push_pr) and confirm via Enter.
	drv.waitUntil(func() bool {
		return app.rightPane.DeliveryApprovalActive && app.rightPane.ActiveTab == panes.TabDiffPR
	})
	drv.sendKey(tea.KeyMsg{Type: tea.KeyEnter})

	// 5. Wait for DONE.
	drv.waitUntil(func() bool {
		return !app.hasActiveRuns() && app.demandsPane.Current() != nil && app.demandsPane.Current().State == store.StateDone
	})

	del := app.rightPane.Artifacts.Delivery
	if del == nil || len(del.Repositories) != 2 {
		t.Fatalf("expected 2 delivered repositories, got %+v", del)
	}
	for _, repo := range del.Repositories {
		if repo.Branch != "feat/bitrail-health-endpoint" {
			t.Errorf("@%s: unexpected branch %q", repo.Project, repo.Branch)
		}
		if len(repo.Commits) != 2 {
			t.Errorf("@%s: expected 2 split commits (code + docs(bitrail)), got %+v", repo.Project, repo.Commits)
		}
		if !repo.Pushed {
			t.Errorf("@%s: expected branch to be pushed to origin", repo.Project)
		}
		if !strings.HasPrefix(repo.PRURL, "https://github.com/bitrail-dogfood/") {
			t.Errorf("@%s: expected PR URL from gh pr create, got %q", repo.Project, repo.PRURL)
		}
		if !repo.WorktreeCleaned {
			t.Errorf("@%s: expected worktree cleanup on success", repo.Project)
		}
	}

	// Verify @web-ts PR body cross-linked @api-go's sibling PR URL (0 tokens template rendering).
	ghLogBytes, err := os.ReadFile(ghLogPath)
	if err != nil {
		t.Fatalf("read gh log: %v", err)
	}
	ghLog := string(ghLogBytes)
	if !strings.Contains(ghLog, "https://github.com/bitrail-dogfood/api-go/pull/1") {
		t.Fatalf("expected second PR body to cross-link sibling PR URL, gh log:\n%s", ghLog)
	}
}
