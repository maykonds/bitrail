package gitops

import (
	"context"
	"path/filepath"
	"testing"
)

func TestUniqueBranchName(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)

	got, err := UniqueBranchName(ctx, repo, "", "feat/bitrail-combos", "02")
	if err != nil || got != "feat/bitrail-combos" {
		t.Fatalf("free branch: got %q err=%v", got, err)
	}

	mustGit(t, repo, "branch", "feat/bitrail-combos")
	if got, _ = UniqueBranchName(ctx, repo, "", "feat/bitrail-combos", "02"); got != "feat/bitrail-combos-02" {
		t.Fatalf("taken branch: got %q", got)
	}
	mustGit(t, repo, "branch", "feat/bitrail-combos-02")
	if got, _ = UniqueBranchName(ctx, repo, "", "feat/bitrail-combos", "02"); got != "feat/bitrail-combos-02-2" {
		t.Fatalf("taken suffix: got %q", got)
	}

	// A resumed delivery whose worktree already sits on the branch keeps it.
	wt := filepath.Join(t.TempDir(), "wt")
	if err := CreateWorktree(ctx, repo, wt, ""); err != nil {
		t.Fatal(err)
	}
	mustGit(t, wt, "checkout", "-B", "feat/bitrail-own")
	if got, _ = UniqueBranchName(ctx, repo, wt, "feat/bitrail-own", "03"); got != "feat/bitrail-own" {
		t.Fatalf("own worktree branch: got %q", got)
	}
}
