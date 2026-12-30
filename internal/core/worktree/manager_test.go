package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"bitrail/internal/core/repo"
)

func initTestGitRepo(t *testing.T) string {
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
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@bitrail.dev")
	run("config", "user.name", "BitRail Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-m", "initial")
	return dir
}

func TestWorktreeAllocateConcurrentAndSafeRemove(t *testing.T) {
	ctx := context.Background()
	repoDir := initTestGitRepo(t)
	baseDir := t.TempDir()
	mgr := NewManager(baseDir, nil)

	cfg := repo.DefaultConfig("demo", []string{"go"})
	cfg.Worktree.ScopeExempt = []string{"android/local.properties"}

	// Allocate 3 concurrent worktrees on the same repository (RF-03).
	var wg sync.WaitGroup
	allocs := make([]*Allocation, 3)
	errs := make([]error, 3)
	ids := []string{"dem-a", "dem-b", "dem-c"}
	for i, id := range ids {
		wg.Add(1)
		go func(idx int, demID string) {
			defer wg.Done()
			allocs[idx], errs[idx] = mgr.Allocate(ctx, demID, repoDir, cfg)
		}(i, id)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("Allocate[%d]: %v", i, err)
		}
		if allocs[i].Branch == "" || allocs[i].WorktreePath == "" {
			t.Fatalf("invalid allocation[%d]: %+v", i, allocs[i])
		}
	}

	// Dirty intentional file must block SafeRemove(force=false).
	if err := os.WriteFile(filepath.Join(allocs[0].WorktreePath, "feature.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := mgr.SafeRemove(ctx, repoDir, allocs[0].WorktreePath, cfg.Worktree.ScopeExempt, false)
	if !errors.Is(err, ErrWorktreeDirty) {
		t.Fatalf("expected ErrWorktreeDirty, got %v", err)
	}

	// Scope-exempt SDK noise alone must NOT block SafeRemove(force=false).
	androidDir := filepath.Join(allocs[1].WorktreePath, "android")
	if err := os.MkdirAll(androidDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(androidDir, "local.properties"), []byte("sdk.dir=/tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SafeRemove(ctx, repoDir, allocs[1].WorktreePath, cfg.Worktree.ScopeExempt, false); err != nil {
		t.Fatalf("expected scope-exempt worktree to clean safely, got %v", err)
	}

	// Force cleanup for dirty worktree 0 and clean worktree 2.
	if err := mgr.SafeRemove(ctx, repoDir, allocs[0].WorktreePath, cfg.Worktree.ScopeExempt, true); err != nil {
		t.Fatalf("force remove failed: %v", err)
	}
	if err := mgr.SafeRemove(ctx, repoDir, allocs[2].WorktreePath, cfg.Worktree.ScopeExempt, false); err != nil {
		t.Fatalf("clean remove failed: %v", err)
	}
}
