package engine

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"bitrail/internal/adapters"
	"bitrail/internal/core/bus"
	"bitrail/internal/core/repo"
	"bitrail/internal/store"
)

type scriptHeadlessRunner struct {
	mu    sync.Mutex
	reply string
	calls int
}

func (s *scriptHeadlessRunner) RunHeadless(_ context.Context, _ *adapters.ExecSpec) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return s.reply, nil
}

type scriptLibrarianRunner struct {
	mu    sync.Mutex
	calls int
}

func (s *scriptLibrarianRunner) RunLibrarian(_ context.Context, _ *adapters.ExecSpec) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return "synced", nil
}

// mutatingAdapter writes a tracked file change inside each worker's worktree so
// Blind Critic & Auto Memory Sync observe real git diffs.
type mutatingAdapter struct{}

func (mutatingAdapter) Name() string               { return "fake" }
func (mutatingAdapter) Binary() string             { return "cmd.exe" }
func (mutatingAdapter) CheckBinary() (string, error) { return "ok", nil }
func (mutatingAdapter) BuildCommand(req adapters.LaunchRequest) (*adapters.ExecSpec, error) {
	if runtime.GOOS == "windows" {
		return &adapters.ExecSpec{
			Binary:          "cmd.exe",
			Args:            []string{"/C", "echo // changed >> go.mod"},
			WorkDir:         req.WorkDir,
			Model:           "fake-fast",
			AssignedSession: req.SessionID,
		}, nil
	}
	return &adapters.ExecSpec{
		Binary:          "sh",
		Args:            []string{"-c", "echo '// changed' >> go.mod"},
		WorkDir:         req.WorkDir,
		Model:           "fake-fast",
		AssignedSession: req.SessionID,
	}, nil
}

func TestCrossLaneParallelWorkersBlindCriticAndMemorySync(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	apiRepo := initGitRepo(t)
	webRepo := initGitRepo(t)

	for _, r := range []struct {
		dir  string
		name string
	}{{apiRepo, "api"}, {webRepo, "web"}} {
		cfg := repo.DefaultConfig(r.name, []string{"go"})
		if err := repo.SaveRepoConfig(r.dir, cfg); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(r.dir, "AGENTS.md"), []byte("# "+r.name+"\n"), 0o644)
		_ = os.MkdirAll(filepath.Join(r.dir, ".bitrail", "memory"), 0o755)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "m3.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	wtBase := t.TempDir()
	gcfg, _ := repo.LoadGlobalConfig("/nonexistent")
	gcfg.DefaultAgent = "fake"
	gcfg.Projects["api"] = apiRepo
	gcfg.Projects["web"] = webRepo
	gcfg.WorktreeBase = wtBase

	reg := adapters.NewRegistry(gcfg)
	reg.Register(mutatingAdapter{})

	archRunner := &scriptHeadlessRunner{reply: "POST /v1/orders -> { order_id: string, status: string }"}
	criticRunner := &scriptHeadlessRunner{reply: "Verdict: APPROVE\nNo blocking findings."}
	libRunner := &scriptLibrarianRunner{}

	evBus := bus.New()
	defer evBus.Close()
	evCh, unsub := evBus.Subscribe(128)
	defer unsub()

	cp, err := New(Options{
		GlobalConfig:    gcfg,
		Store:           st,
		Bus:             evBus,
		Adapters:        reg,
		ArchitectRunner: archRunner,
		CriticRunner:    criticRunner,
		LibrarianRunner: libRunner,
		LogsDir:         t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	dem, err := cp.Submit(ctx, SubmitRequest{
		Prompt:        "@api @web sincronizar contrato de pedidos",
		Agent:         "fake",
		AutoBootstrap: true,
		AutoApprove:   true,
	})
	if err != nil {
		t.Fatalf("Submit cross: %v", err)
	}

	done := false
	deadline := time.After(15 * time.Second)
	for !done {
		select {
		case ev := <-evCh:
			if ev.DemandID == dem.ID && (ev.Type == bus.EventDemandDone || ev.Type == bus.EventDemandBlocked || ev.Type == bus.EventDemandFailed) {
				if ev.Type != bus.EventDemandDone {
					t.Fatalf("expected done, got %s: %s", ev.Type, ev.Message)
				}
				done = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for cross demand completion")
		}
	}

	if archRunner.calls != 1 {
		t.Fatalf("expected 1 shared contract architect call, got %d", archRunner.calls)
	}
	if criticRunner.calls != 2 {
		t.Fatalf("expected 2 isolated blind critic calls (1 per repo), got %d", criticRunner.calls)
	}
	if libRunner.calls != 2 {
		t.Fatalf("expected 2 librarian memory sync calls (1 per repo), got %d", libRunner.calls)
	}

	// Verify shared contract propagated to BOTH repos' worktrees (.bitrail/memory/cross-contracts.md).
	for _, alias := range []string{"api", "web"} {
		wtDir := filepath.Join(wtBase, filepath.Base(gcfg.Projects[alias]), dem.ID+"-"+alias)
		contractFile := filepath.Join(wtDir, ".bitrail", "memory", "cross-contracts.md")
		raw, err := os.ReadFile(contractFile)
		if err != nil {
			t.Fatalf("missing propagated cross-contracts.md in @%s (%s): %v", alias, contractFile, err)
		}
		if !strings.Contains(string(raw), "POST /v1/orders") {
			t.Fatalf("expected shared contract payload in @%s, got %q", alias, string(raw))
		}
		_ = cp.Worktrees().SafeRemove(ctx, gcfg.Projects[alias], wtDir, nil, true)
	}
}
