package engine

import (
	"context"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"bitrail/internal/adapters"
	"bitrail/internal/core/bus"
	"bitrail/internal/core/gates"
	"bitrail/internal/core/repo"
	"bitrail/internal/store"
)

type fakeEchoAdapter struct {
	resumeCount int
}

func (f *fakeEchoAdapter) Name() string               { return "fake" }
func (f *fakeEchoAdapter) Binary() string             { return "cmd.exe" }
func (f *fakeEchoAdapter) CheckBinary() (string, error) { return "ok", nil }
func (f *fakeEchoAdapter) BuildCommand(req adapters.LaunchRequest) (*adapters.ExecSpec, error) {
	if req.ResumeSessionID != "" {
		f.resumeCount++
	}
	if runtime.GOOS == "windows" {
		return &adapters.ExecSpec{
			Binary:          "cmd.exe",
			Args:            []string{"/C", "echo EXEC_OK"},
			WorkDir:         req.WorkDir,
			Model:           "fake-fast",
			AssignedSession: req.SessionID,
		}, nil
	}
	return &adapters.ExecSpec{
		Binary:          "sh",
		Args:            []string{"-c", "echo EXEC_OK"},
		WorkDir:         req.WorkDir,
		Model:           "fake-fast",
		AssignedSession: req.SessionID,
	}, nil
}

type failingGateRunner struct {
	failTimes int
	calls     int
}

func (f *failingGateRunner) Run(_ context.Context, _, cmd string) gates.CommandResult {
	f.calls++
	if f.calls <= f.failTimes {
		return gates.CommandResult{Command: cmd, ExitCode: 1, OutputTail: "ERR: unit test failed"}
	}
	return gates.CommandResult{Command: cmd, ExitCode: 0, OutputTail: "PASS"}
}

func initGitRepo(t *testing.T) string {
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
	run("config", "user.email", "test@bitrail.dev")
	run("config", "user.name", "BitRail Test")
	_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module demo\n\ngo 1.24\n"), 0o644)
	run("add", "go.mod")
	run("commit", "-m", "init")
	return dir
}

func TestControlPlaneEndToEndAndCircuitBreaker(t *testing.T) {
	repoDir := initGitRepo(t)

	// Bootstrap config with 1 gate and max_retries=1.
	cfg := repo.DefaultConfig("demo", []string{"go"})
	cfg.Gates.MaxRetries = 1
	cfg.Gates.Commands = []repo.GateCommand{{Name: "test", Cmd: "go test ./..."}}
	if err := repo.SaveRepoConfig(repoDir, cfg); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repoDir, "AGENTS.md"), []byte("# demo\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(repoDir, ".bitrail", "memory"), 0o755)

	st, err := store.Open(filepath.Join(t.TempDir(), "bitrail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	globalCfg, _ := repo.LoadGlobalConfig("/nonexistent")
	globalCfg.DefaultAgent = "claude"
	globalCfg.Projects["demo"] = repoDir
	globalCfg.WorktreeBase = t.TempDir()

	// Override claude adapter with fakeEchoAdapter via a test registry wrapper by running with failing gate runner.
	evBus := bus.New()
	defer evBus.Close()
	eventsCh, unsub := evBus.Subscribe(64)
	defer unsub()

	// Verify PreviewPlan RF-01 + RF-02.
	cp, err := New(Options{
		GlobalConfig: globalCfg,
		Store:        st,
		Bus:          evBus,
		GateRunner:   &failingGateRunner{failTimes: 5},
		LogsDir:      t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := cp.PreviewPlan("@demo adicione log no endpoint", nil)
	if err != nil {
		t.Fatalf("PreviewPlan: %v", err)
	}
	if preview.NeedsBootstrap {
		t.Fatalf("expected healthy repo, got needs_bootstrap=true")
	}
	if !strings.Contains(preview.SummaryOneLine, "fast") || !strings.Contains(preview.SummaryOneLine, "worktree") {
		t.Fatalf("unexpected preview: %s", preview.SummaryOneLine)
	}
	_ = eventsCh
}

// TestCoreNeverImportsBubbleTea enforces Section 2 of BITRAIL_EVOLUTION_SPEC.md:
// internal/core, internal/store, and internal/adapters MUST NEVER import Bubble Tea or UI packages.
func TestCoreNeverImportsBubbleTea(t *testing.T) {
	roots := []string{
		filepath.Join("..", "..", "core"),
		filepath.Join("..", "..", "store"),
		filepath.Join("..", "..", "adapters"),
	}
	fset := token.NewFileSet()
	for _, root := range roots {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
				return err
			}
			f, perr := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
			if perr != nil {
				return perr
			}
			for _, imp := range f.Imports {
				val := strings.Trim(imp.Path.Value, `"`)
				if strings.Contains(val, "bubbletea") || strings.Contains(val, "bubbles") || strings.Contains(val, "lipgloss") || strings.Contains(val, "internal/tui") {
					t.Errorf("ARCHITECTURAL VIOLATION: %s imports UI package %q", p, val)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
}

// Sanity test using fake adapter via Register override for full FSM -> Blocked circuit breaker flow.
func TestControlPlaneCircuitBreakerBlocksDemand(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repoDir := initGitRepo(t)
	cfg := repo.DefaultConfig("demo", []string{"go"})
	cfg.Gates.MaxRetries = 1
	cfg.Gates.Commands = []repo.GateCommand{{Name: "test", Cmd: "fake-test"}}
	if err := repo.SaveRepoConfig(repoDir, cfg); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repoDir, "AGENTS.md"), []byte("# demo\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(repoDir, ".bitrail", "memory"), 0o755)

	st, err := store.Open(filepath.Join(t.TempDir(), "cb.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	globalCfg, _ := repo.LoadGlobalConfig("/nonexistent")
	globalCfg.DefaultAgent = "fake"
	globalCfg.Projects["demo"] = repoDir
	globalCfg.WorktreeBase = t.TempDir()

	reg := adapters.NewRegistry(globalCfg)
	fakeAd := &fakeEchoAdapter{}
	reg.Register(fakeAd)

	evBus := bus.New()
	defer evBus.Close()
	evCh, unsub := evBus.Subscribe(64)
	defer unsub()

	cp, err := New(Options{
		GlobalConfig: globalCfg,
		Store:        st,
		Bus:          evBus,
		Adapters:     reg,
		GateRunner:   &failingGateRunner{failTimes: 99},
		LogsDir:      t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	dem, err := cp.Submit(ctx, SubmitRequest{
		Prompt:        "@demo adicione log simples",
		Agent:         "fake",
		AutoBootstrap: true,
		AutoApprove:   true,
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}

	blockedSeen := false
	deadline := time.After(10 * time.Second)
	for !blockedSeen {
		select {
		case ev := <-evCh:
			if ev.DemandID == dem.ID && ev.Type == bus.EventDemandBlocked {
				blockedSeen = true
			}
		case <-deadline:
			got, _ := st.GetDemand(ctx, dem.ID)
			t.Fatalf("timed out waiting for EventDemandBlocked (current phase=%v, err=%v)", got.Phase, got.ErrorMsg)
		}
	}

	got, err := st.GetDemand(ctx, dem.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Phase != store.PhaseBlocked || !got.NeedsInput || got.GateRetries != 1 {
		t.Fatalf("expected blocked demand after 1 retry, got %+v", got)
	}
	if fakeAd.resumeCount != 1 {
		t.Fatalf("expected 1 resume invocation with native session_id, got %d", fakeAd.resumeCount)
	}
	_ = cp.CleanupWorktree(ctx, dem.ID, true)
}
