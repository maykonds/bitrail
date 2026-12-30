package memory

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"bitrail/internal/adapters"
	"bitrail/internal/core/repo"
	"bitrail/internal/core/router"
)

type fakeLibrarianRunner struct {
	called   bool
	lastSpec *adapters.ExecSpec
}

func (f *fakeLibrarianRunner) RunLibrarian(_ context.Context, spec *adapters.ExecSpec) (string, error) {
	f.called = true
	f.lastSpec = spec
	return "memory updated", nil
}

func initMemRepo(t *testing.T) string {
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
	run("config", "user.email", "mem@bitrail.dev")
	run("config", "user.name", "BitRail Mem")
	_ = os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\n"), 0o644)
	run("add", "app.go")
	run("commit", "-m", "init")
	return dir
}

func TestMemorySyncSkipsTrivialAndTriggersOnCriticalPath(t *testing.T) {
	dir := initMemRepo(t)
	cfg := repo.DefaultConfig("api", []string{"go"})
	cfg.Project.CriticalPaths = []string{"internal/payments/**"}

	plan := &router.ExecutionPlan{
		Lane:       router.LaneFast,
		MemorySync: true,
		RoleTiers:  map[router.LogicalRole]string{router.RoleLibrarian: "fast"},
	}
	ad := adapters.NewClaudeAdapter(map[string]string{"fast_model": "sonnet"})

	// 1. Trivial 1-file edit outside critical paths -> skipped (0 tokens).
	_ = os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\n// trivial\n"), 0o644)
	r1 := &fakeLibrarianRunner{}
	res1, err := Sync(context.Background(), SyncRequest{
		DemandID: "d-1", Objective: "log line", WorkDir: dir, RepoCfg: cfg, Plan: plan, Adapter: ad, Runner: r1,
	})
	if err != nil {
		t.Fatalf("Sync trivial: %v", err)
	}
	if !res1.Skipped || r1.called {
		t.Fatalf("expected trivial edit to skip librarian, res=%+v called=%v", res1, r1.called)
	}

	// 2. Change inside critical_paths -> invokes librarian with fast model and scoped prompt.
	payDir := filepath.Join(dir, "internal", "payments")
	_ = os.MkdirAll(payDir, 0o755)
	_ = os.WriteFile(filepath.Join(payDir, "charge.go"), []byte("package payments\n"), 0o644)

	r2 := &fakeLibrarianRunner{}
	res2, err := Sync(context.Background(), SyncRequest{
		DemandID: "d-2", Objective: "add charge idempotency", WorkDir: dir, RepoCfg: cfg, Plan: plan, Adapter: ad, Runner: r2,
	})
	if err != nil {
		t.Fatalf("Sync critical: %v", err)
	}
	if res2.Skipped || !r2.called || r2.lastSpec.Model != "sonnet" {
		t.Fatalf("expected librarian triggered on fast model, res=%+v spec=%+v", res2, r2.lastSpec)
	}
}

func TestPropagateCrossContractAcrossAllRepos(t *testing.T) {
	r1 := initMemRepo(t)
	r2 := initMemRepo(t)

	updated, err := PropagateCrossContract(
		map[string]string{"api": r1, "web": r2},
		map[string]*repo.RepoConfig{
			"api": repo.DefaultConfig("api", []string{"go"}),
			"web": repo.DefaultConfig("web", []string{"ts"}),
		},
		"dem-cross-1",
		"sync invoice status",
		"POST /v1/invoices/{id}/status -> { status: 'paid' | 'failed' }",
	)
	if err != nil {
		t.Fatalf("PropagateCrossContract: %v", err)
	}
	if len(updated) != 2 {
		t.Fatalf("expected 2 updated contract files, got %v", updated)
	}
	for _, p := range updated {
		raw, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(raw), "POST /v1/invoices/{id}/status") {
			t.Fatalf("missing propagated contract in %s: %v", p, err)
		}
	}
}
