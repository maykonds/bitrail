package tui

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

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/orchestrator"
	"bitrail/internal/store"
	"bitrail/internal/tui/panes"
)

type fakeTUIRunner struct {
	mu      sync.Mutex
	calls   int
	onExec  func(workDir string) error
	blockCh chan struct{}
}

func (f *fakeTUIRunner) Name() string                 { return "fake" }
func (f *fakeTUIRunner) CheckBinary() (string, error) { return "fake", nil }
func (f *fakeTUIRunner) BuildArgs(req agents.Request) ([]string, string, error) {
	return []string{"-p"}, "fake-model", nil
}

func (f *fakeTUIRunner) Run(ctx context.Context, req agents.Request) (<-chan agents.StreamEvent, <-chan agents.Result) {
	evCh := make(chan agents.StreamEvent, 4)
	resCh := make(chan agents.Result, 1)

	go func() {
		defer close(evCh)
		defer close(resCh)

		if f.blockCh != nil {
			select {
			case <-f.blockCh:
			case <-ctx.Done():
				resCh <- agents.Result{Cancelled: true, Err: ctx.Err()}
				return
			}
		}

		f.mu.Lock()
		f.calls++
		callNum := f.calls
		f.mu.Unlock()

		evCh <- agents.StreamEvent{
			Timestamp: time.Now().UTC(),
			Type:      agents.EventText,
			Text:      fmt.Sprintf("fake agent step %d (%s/%s)", callNum, req.Role, req.Mode),
		}

		switch {
		case req.Mode == agents.ModeExecute:
			if f.onExec != nil {
				if err := f.onExec(req.WorkDir); err != nil {
					resCh <- agents.Result{Err: err}
					return
				}
			}
			resCh <- agents.Result{Output: "executed change plan", ExitCode: 0}

		case callNum == 1: // Discovery
			qr := contracts.QuestionsReport{
				SchemaVersion:    1,
				RunID:            "run-tui",
				Status:           "needs_clarification",
				AffectedProjects: []string{"demo"},
				Questions: []contracts.Question{
					{
						ID:           "q1",
						Project:      "demo",
						Topic:        "scope",
						Question:     "Qual comportamento esperado?",
						WhyItMatters: "Define o contrato da função",
						Type:         "single_choice",
						Options:      []string{"retornar v2", "manter v1"},
						Default:      "retornar v2",
						Required:     true,
					},
				},
			}
			resCh <- agents.Result{Output: wrapJSON("Discovery notes\n", qr), ExitCode: 0}

		case callNum == 2: // Spec
			sp := contracts.Spec{
				SchemaVersion:  1,
				RunID:          "run-tui",
				Title:          "Ajustar handler demo",
				CommitType:     "feat",
				BranchSlug:     "ajustar-handler-demo",
				Objective:      "Atualizar app.txt no projeto @demo",
				ExecutionOrder: []string{"demo"},
				ChangePlan: []contracts.ProjectChangePlan{
					{
						Project: "demo",
						Files: []contracts.FileChange{
							{Path: "app.txt", Action: "modify", Intent: "Atualizar versão para v2"},
						},
						VerificationCommands: []string{"echo ok"},
					},
				},
			}
			resCh <- agents.Result{Output: wrapJSON("", sp), ExitCode: 0}

		case callNum == 4: // Blind Critic (call 3 is Execute)
			rv := contracts.ReviewReport{
				SchemaVersion: 1,
				Pass:          1,
				Verdict:       "approve",
				SpecCompliance: contracts.SpecCompliance{
					PrioritiesRespected: true,
				},
			}
			resCh <- agents.Result{Output: wrapJSON("", rv), ExitCode: 0}

		default: // Consolidate
			cr := contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         "run-tui",
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{
						Project:    "demo",
						Filename:   ".bitrail/specs/2026-11-28_01-demo.md",
						IndexEntry: "| 2026-11-28 | run-tui | Ajustar handler demo | app.txt | 2026-11-28_01-demo.md |",
					},
				},
			}
			resCh <- agents.Result{Output: wrapJSON("", cr), ExitCode: 0}
		}
	}()

	return evCh, resCh
}

type fakeCheckRunner struct{}

func (fakeCheckRunner) RunCheck(ctx context.Context, workDir, command string) orchestrator.CheckResult {
	return orchestrator.CheckResult{ExitCode: 0, DurationMs: 5, OutputTail: "ok"}
}

func wrapJSON(prefix string, v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return prefix + "\n<<<BITRAIL_JSON_START>>>\n" + string(b) + "\n<<<BITRAIL_JSON_END>>>\n"
}

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo-repo")
	if err := os.MkdirAll(filepath.Join(dir, ".bitrail", "specs"), 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatalf("write app.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".bitrail", "context.md"), []byte("# Context\nDemo\n"), 0o644); err != nil {
		t.Fatalf("write context.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".bitrail", "specs", "INDEX.md"), []byte("# Index\n\n| Data | Run ID | Resumo | Arquivos-chave | Spec |\n| :--- | :--- | :--- | :--- | :--- |\n"), 0o644); err != nil {
		t.Fatalf("write INDEX.md: %v", err)
	}

	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "bitrail-test@example.com")
	runGit("config", "user.name", "BitRail Test")
	runGit("add", ".")
	runGit("commit", "-m", "chore: initial commit")

	t.Cleanup(func() {
		_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
			if err == nil && info != nil {
				_ = os.Chmod(p, 0o777)
			}
			return nil
		})
	})
	return dir
}

func setupTestWorkspace(t *testing.T, repoDir string) (string, *config.Config, *config.ProjectsFile, *store.Store) {
	t.Helper()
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
	cfg.Delivery.DefaultStrategy = "commit_only"
	if err := config.SaveConfig(filepath.Join(home, "config.yaml"), cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"demo": {
				DisplayName:   "Demo Repo",
				Path:          repoDir,
				Stack:         "go",
				DefaultBranch: "main",
				Checks:        map[string]string{"test": "echo ok"},
			},
		},
	}
	if err := config.SaveProjects(filepath.Join(home, "projects.yaml"), pf); err != nil {
		t.Fatalf("SaveProjects: %v", err)
	}
	return home, cfg, pf, store.New(home)
}

// tuiDriver simulates a single Bubble Tea program event loop across multiple interactions.
type tuiDriver struct {
	t     *testing.T
	app   *App
	queue chan tea.Msg
}

func newTUIDriver(t *testing.T, app *App) *tuiDriver {
	t.Helper()
	return &tuiDriver{
		t:     t,
		app:   app,
		queue: make(chan tea.Msg, 512),
	}
}

func (d *tuiDriver) enqueue(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if msg == nil {
			return
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				d.enqueue(sub)
			}
			return
		}
		d.queue <- msg
	}()
}

func (d *tuiDriver) sendKey(msg tea.KeyMsg) {
	_, cmd := d.app.Update(msg)
	d.enqueue(cmd)
}

func (d *tuiDriver) waitUntil(stop func() bool) {
	d.t.Helper()
	deadline := time.After(15 * time.Second)
	for !stop() {
		select {
		case msg := <-d.queue:
			_, nextCmd := d.app.Update(msg)
			d.enqueue(nextCmd)
		case <-deadline:
			d.t.Fatalf("timeout waiting for TUI state; current status=%q activeSession=%v", d.app.statusMsg, d.app.hasActiveRuns())
		}
	}
}

func TestTUILayoutAndAgentSwitch(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)

	app := NewApp(Options{
		HomeDir:      home,
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
	})

	for _, sz := range []tea.WindowSizeMsg{{Width: 120, Height: 36}, {Width: 80, Height: 24}, {Width: 160, Height: 50}} {
		app.Update(sz)
		view := app.View()
		for _, expected := range []string{"[1] Demandas", "[2] Projetos", "[3] Agentes", "Resumo", "Perguntas", "Spec", "Logs -p", "Diff & PR"} {
			if !strings.Contains(view, expected) {
				t.Fatalf("size %dx%d: expected view to contain %q", sz.Width, sz.Height, expected)
			}
		}
	}

	// Focus [3] Agentes & Modelos and switch active agent
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'3'}})
	app.Update(tea.KeyMsg{Type: tea.KeyEnter})

	reloaded, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig after agent switch: %v", err)
	}
	if reloaded.ActiveAgent != app.agentsPane.ActiveAgent {
		t.Fatalf("expected persisted active_agent %q, got %q", app.agentsPane.ActiveAgent, reloaded.ActiveAgent)
	}
}

func TestTUIFullLifecycleEndToEnd(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)

	runner := &fakeTUIRunner{
		onExec: func(workDir string) error {
			return os.WriteFile(filepath.Join(workDir, "app.txt"), []byte("v2\n"), 0o644)
		},
	}

	app := NewApp(Options{
		HomeDir:      home,
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
		RunnerFactory: func(agentName string, agCfg config.AgentConfig) (agents.AgentRunner, error) {
			return runner, nil
		},
		CheckRunner: fakeCheckRunner{},
	})
	app.Update(tea.WindowSizeMsg{Width: 130, Height: 40})
	drv := newTUIDriver(t, app)

	// 1. Open [n] Nova Demanda modal, use @ autocomplete + Tab, type prompt, and submit.
	drv.sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if !app.newModal.Open {
		t.Fatalf("expected modal to open on 'n'")
	}
	for _, r := range "@de" {
		drv.sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	drv.sendKey(tea.KeyMsg{Type: tea.KeyTab})
	for _, r := range "atualizar app para v2" {
		drv.sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	drv.sendKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !app.hasActiveRuns() {
		t.Fatalf("expected active FSM session after modal submit, status=%q", app.statusMsg)
	}

	// 2. Drive until AWAITING_ANSWERS (Questions tab activates automatically).
	drv.waitUntil(func() bool {
		return app.rightPane.QuestionsActive && app.rightPane.ActiveTab == panes.TabQuestions
	})

	// 3. Submit answers with Ctrl+S and drive until AWAITING_SPEC_APPROVAL.
	drv.sendKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	drv.waitUntil(func() bool {
		return app.rightPane.SpecApprovalActive && app.rightPane.ActiveTab == panes.TabSpec
	})

	// Verify Spec tab renders markdown cleanly.
	if view := app.View(); !strings.Contains(view, "Aprovar Spec") {
		t.Fatalf("expected Spec approval bar in view")
	}

	// 4. Approve Spec with 'a' and drive until AWAITING_DELIVERY_APPROVAL.
	drv.sendKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	drv.waitUntil(func() bool {
		return app.rightPane.DeliveryApprovalActive && app.rightPane.ActiveTab == panes.TabDiffPR
	})

	// 5. Confirm delivery strategy (commit_only default) with Enter and drive until DONE.
	drv.sendKey(tea.KeyMsg{Type: tea.KeyEnter})
	drv.waitUntil(func() bool {
		return !app.hasActiveRuns() && app.demandsPane.Current() != nil && app.demandsPane.Current().State == store.StateDone
	})

	cur := app.demandsPane.Current()
	if cur == nil || cur.State != store.StateDone {
		t.Fatalf("expected final run state DONE, got %+v", cur)
	}
	if app.rightPane.Artifacts.Delivery == nil || len(app.rightPane.Artifacts.Delivery.Repositories) != 1 {
		t.Fatalf("expected delivery report with 1 repository, got %+v", app.rightPane.Artifacts.Delivery)
	}
	if len(app.rightPane.Artifacts.Delivery.Repositories[0].Commits) == 0 {
		t.Fatalf("expected deterministic git commit to be created")
	}
}

func TestTUISafeCtrlCCancel(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)

	runner := &fakeTUIRunner{blockCh: make(chan struct{})}
	app := NewApp(Options{
		HomeDir:      home,
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
		RunnerFactory: func(agentName string, agCfg config.AgentConfig) (agents.AgentRunner, error) {
			return runner, nil
		},
	})
	drv := newTUIDriver(t, app)

	startCmd := app.startDemand("@demo testar cancelamento", "")
	if !app.hasActiveRuns() {
		t.Fatalf("expected active session")
	}
	drv.enqueue(startCmd)

	// First Ctrl+C cancels FSM without quitting TUI immediately.
	_, cmd1 := app.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd1 != nil {
		t.Fatalf("expected first Ctrl+C during active run not to quit immediately")
	}
	if s := app.selectedSlot(); s == nil || !s.cancelRequested {
		t.Fatalf("expected the selected run to be cancelled after first Ctrl+C")
	}

	// Drain until FSM reaches CANCELLED and clears its run slot.
	drv.waitUntil(func() bool {
		return !app.hasActiveRuns()
	})

	// Now idle Ctrl+C quits cleanly.
	_, cmd2 := app.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd2 == nil {
		t.Fatalf("expected tea.Quit cmd on Ctrl+C when idle")
	}
	if _, ok := cmd2().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg")
	}
}

func TestTUIProjectCRUDLifecycle(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)

	extraRoot := t.TempDir()
	extraDir := filepath.Join(extraRoot, "service-api")
	if err := os.MkdirAll(extraDir, 0o755); err != nil {
		t.Fatalf("mkdir extraDir: %v", err)
	}

	app := NewApp(Options{
		HomeDir:      home,
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

	// 1. Focus [2] Projetos (@) and check contextual footer hints.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	if view := app.View(); !strings.Contains(view, "Novo Projeto") || !strings.Contains(view, "Editar") || !strings.Contains(view, "Excluir") {
		t.Fatalf("expected project CRUD footer hints when FocusProjects is active")
	}

	// 2. Create project with 'a' using directory autocomplete + Tab + Ctrl+S.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if !app.projectModal.Open {
		t.Fatalf("expected project modal to open on 'a'")
	}
	for _, r := range "api" {
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	app.Update(tea.KeyMsg{Type: tea.KeyEnter}) // move to directory field
	for _, r := range filepath.Join(extraRoot, "serv") {
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	app.Update(tea.KeyMsg{Type: tea.KeyTab})   // autocomplete service-api
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlS}) // save

	if app.projectModal.Open {
		t.Fatalf("expected project modal to close after save, err=%q", app.projectModal.ErrorMsg)
	}

	// Verify persisted to projects.yaml on disk.
	reloaded, err := config.LoadProjects(filepath.Join(home, "projects.yaml"))
	if err != nil {
		t.Fatalf("LoadProjects after create: %v", err)
	}
	created, ok := reloaded.Projects["api"]
	if !ok || created.Path != extraDir {
		t.Fatalf("expected @api persisted with path %q, got %+v", extraDir, reloaded.Projects)
	}
	if cur := app.projectsPane.Current(); cur == nil || cur.ID != "api" {
		t.Fatalf("expected newly created @api to be selected, got %+v", cur)
	}

	// 3. Edit selected project (@api -> @api-v2, stack=go) with 'e'.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if !app.projectModal.Open {
		t.Fatalf("expected project modal to open in edit mode on 'e'")
	}
	app.projectModal.IDInput.SetValue("api-v2")
	app.projectModal.StackInput.SetValue("go")
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlS})

	reloaded, err = config.LoadProjects(filepath.Join(home, "projects.yaml"))
	if err != nil {
		t.Fatalf("LoadProjects after edit: %v", err)
	}
	if _, oldExists := reloaded.Projects["api"]; oldExists {
		t.Fatalf("expected old project ID @api to be removed after rename")
	}
	if edited, ok := reloaded.Projects["api-v2"]; !ok || edited.Stack != "go" {
		t.Fatalf("expected @api-v2 with stack 'go', got %+v", reloaded.Projects)
	}

	// 4. Delete selected project (@api-v2): first cancel with 'n', then confirm with 'y'.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if !app.deleteModal.Open {
		t.Fatalf("expected delete confirmation modal to open on 'd'")
	}
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if app.deleteModal.Open {
		t.Fatalf("expected delete modal to close on 'n'")
	}
	if _, stillThere := app.opts.ProjectsFile.Projects["api-v2"]; !stillThere {
		t.Fatalf("expected @api-v2 to remain after cancelling delete")
	}

	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})

	reloaded, err = config.LoadProjects(filepath.Join(home, "projects.yaml"))
	if err != nil {
		t.Fatalf("LoadProjects after delete: %v", err)
	}
	if _, exists := reloaded.Projects["api-v2"]; exists {
		t.Fatalf("expected @api-v2 to be deleted from projects.yaml")
	}
	if _, demoExists := reloaded.Projects["demo"]; !demoExists {
		t.Fatalf("expected @demo to remain intact")
	}
}

func TestTUICommandPaletteAndAtelierNoirPipeline(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)

	app := NewApp(Options{
		HomeDir:      home,
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
	})
	app.Update(tea.WindowSizeMsg{Width: 132, Height: 38})

	view := app.View()
	for _, expected := range []string{"◆ BitRail", "READ-ONLY", "Pre", "Disc", "Spec", "Exec", "Gates", "Ship"} {
		if !strings.Contains(view, expected) {
			t.Fatalf("expected Atelier Noir view to contain %q", expected)
		}
	}

	// Open Command Palette via Ctrl+K, filter for "diff", and execute to switch to Diff & PR tab.
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	if !app.cmdPalette.Open {
		t.Fatal("expected Command Palette to open on Ctrl+K")
	}
	for _, r := range "diff" {
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if app.cmdPalette.Open {
		t.Fatal("expected Command Palette to close after Enter")
	}
	if app.rightPane.ActiveTab != panes.TabDiffPR {
		t.Fatalf("expected active tab TabDiffPR after palette command, got %v", app.rightPane.ActiveTab)
	}
}
