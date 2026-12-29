package tui

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/adapters"
	"bitrail/internal/core/bus"
	"bitrail/internal/core/engine"
	"bitrail/internal/core/repo"
	"bitrail/internal/core/session"
	"bitrail/internal/store"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type liveInteractiveAdapter struct{}

func (liveInteractiveAdapter) Name() string               { return "claude" }
func (liveInteractiveAdapter) Binary() string             { return "cmd.exe" }
func (liveInteractiveAdapter) CheckBinary() (string, error) { return "ok", nil }
func (liveInteractiveAdapter) BuildCommand(req adapters.LaunchRequest) (*adapters.ExecSpec, error) {
	if runtime.GOOS == "windows" {
		return &adapters.ExecSpec{
			Binary:          "python",
			Args:            []string{"-c", "import time; print('TUI_LIVE_BANNER', flush=True); time.sleep(1.5); print('TUI_LIVE_DONE', flush=True)"},
			WorkDir:         req.WorkDir,
			Model:           "sonnet",
			AssignedSession: req.SessionID,
		}, nil
	}
	return &adapters.ExecSpec{
		Binary:          "sh",
		Args:            []string{"-c", "echo TUI_LIVE_BANNER; sleep 1.5; echo TUI_LIVE_DONE"},
		WorkDir:         req.WorkDir,
		Model:           "sonnet",
		AssignedSession: req.SessionID,
	}, nil
}

func initInteractiveGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				_ = os.Chmod(p, 0o644)
			}
			return nil
		})
	})
	run := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "tui@bitrail.dev")
	run("config", "user.name", "BitRail TUI")
	_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module demo\n\ngo 1.24\n"), 0o644)
	run("add", "go.mod")
	run("commit", "-m", "initial")
	return dir
}

// TestInteractiveTUIMissionControlAndAttachDetach drives a real tea.Program end-to-end:
// typing prompt -> auto-triage preview -> 1-key Ctrl+L override -> Enter submits real demand
// -> real worktree + ConPTY/PTY session -> live tail rendered in TUI -> interactive Attach/Detach
// via ptyAttachCommand with Ctrl+\ (0x1c) leaving child alive -> clean quit.
func TestInteractiveTUIMissionControlAndAttachDetach(t *testing.T) {
	repoDir := initInteractiveGitRepo(t)
	cfg := repo.DefaultConfig("billing", []string{"go"})
	cfg.Project.Legacy = true
	if err := repo.SaveRepoConfig(repoDir, cfg); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repoDir, "AGENTS.md"), []byte("# billing\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(repoDir, ".bitrail", "memory"), 0o755)

	st, err := store.Open(filepath.Join(t.TempDir(), "interactive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	gcfg, _ := repo.LoadGlobalConfig("/nonexistent")
	gcfg.DefaultAgent = "claude"
	gcfg.Projects["billing"] = repoDir
	gcfg.WorktreeBase = t.TempDir()

	reg := adapters.NewRegistry(gcfg)
	reg.Register(liveInteractiveAdapter{})

	evBus := bus.New()
	defer evBus.Close()

	cp, err := engine.New(engine.Options{
		GlobalConfig: gcfg,
		Store:        st,
		Bus:          evBus,
		Adapters:     reg,
		LogsDir:      t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	app := NewApp(cp)
	defer app.unsub()

	inR, inW := io.Pipe()
	out := &lockedBuffer{}
	prog := tea.NewProgram(app, tea.WithInput(inR), tea.WithOutput(out), tea.WithoutRenderer())

	progDone := make(chan error, 1)
	go func() {
		_, perr := prog.Run()
		progDone <- perr
	}()

	// Wait for Bubble Tea program loop to boot.
	time.Sleep(150 * time.Millisecond)

	// 1. Type prompt interactively (legacy repo triggers plan + legacy-map + blind-critic).
	prog.Send(tea.WindowSizeMsg{Width: 110, Height: 34})
	for _, r := range "@billing ajuste log de erro" {
		prog.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	time.Sleep(80 * time.Millisecond)

	// 2. 1-key override: Ctrl+L forces fast lane (skips awaiting_approval, launches PTY immediately).
	prog.Send(tea.KeyMsg{Type: tea.KeyCtrlL})
	time.Sleep(50 * time.Millisecond)

	// 3. Enter submits the demand live from the TUI.
	prog.Send(tea.KeyMsg{Type: tea.KeyEnter})

	// 4. Wait until the demand is executing and has a live PTY session.
	var demandID string
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		demands, _ := cp.ListDemands(context.Background(), 5)
		if len(demands) > 0 {
			demandID = demands[0].ID
			if _, ok := cp.Sessions().LatestForDemand(demandID); ok {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if demandID == "" {
		t.Fatal("TUI Enter did not create a demand in ControlPlane")
	}

	// 5. Verify live Attach & instant Detach via ptyAttachCommand using Ctrl+\ (0x1c).
	attachInR, attachInW := io.Pipe()
	defer attachInR.Close()
	defer attachInW.Close()
	var attachOut bytes.Buffer
	attachCmd := &ptyAttachCommand{cp: cp, demandID: demandID}
	attachCmd.SetStdin(attachInR)
	attachCmd.SetStdout(&attachOut)

	attachErrCh := make(chan error, 1)
	go func() {
		attachErrCh <- attachCmd.Run()
	}()
	time.Sleep(150 * time.Millisecond)
	go func() {
		_, _ = attachInW.Write([]byte{session.DefaultDetachByte})
		_ = attachInW.Close()
	}()

	select {
	case aerr := <-attachErrCh:
		if aerr != nil {
			t.Fatalf("ptyAttachCommand.Run failed: %v", aerr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ptyAttachCommand did not detach cleanly on Ctrl+\\")
	}
	if !strings.Contains(attachOut.String(), "[BitRail Attached:") || !strings.Contains(attachOut.String(), session.SafeTerminalReset) {
		t.Fatalf("expected attach banner and safe ANSI reset, got %q", attachOut.String())
	}

	// 6. Wait for background session to finish on its own after detach and verify Live Tail + Done phase.
	doneDeadline := time.Now().Add(8 * time.Second)
	var finalDemand *store.Demand
	for time.Now().Before(doneDeadline) {
		d, _ := cp.GetDemand(context.Background(), demandID)
		if d != nil && d.Phase == store.PhaseDone {
			finalDemand = d
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if finalDemand == nil {
		d, _ := cp.GetDemand(context.Background(), demandID)
		t.Fatalf("demand did not reach done after detach (current=%+v)", d)
	}
	tail := strings.Join(cp.TailDemand(demandID, 20), "\n")
	if !strings.Contains(tail, "TUI_LIVE_BANNER") || !strings.Contains(tail, "TUI_LIVE_DONE") {
		t.Fatalf("expected live tail output from background PTY, got %q", tail)
	}

	// 7. Quit TUI cleanly with Ctrl+C and verify zero error.
	prog.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	_ = inW.Close()

	select {
	case perr := <-progDone:
		if perr != nil {
			t.Fatalf("tea.Program exited with error: %v", perr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("tea.Program did not quit cleanly")
	}

	// Clean up allocated worktree.
	_ = cp.CleanupWorktree(context.Background(), demandID, true)
}
