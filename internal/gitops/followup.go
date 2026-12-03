package gitops

import (
	"context"
	"fmt"
	"strings"
)

// RefSHA resolves ref to a commit SHA ("" + error when it does not exist).
func RefSHA(ctx context.Context, repoDir, ref string) (string, error) {
	out, err := runGit(ctx, repoDir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("ref %s not found: %w", ref, err)
	}
	return strings.TrimSpace(out), nil
}

// IsAncestor reports whether ancestor is reachable from descendant.
func IsAncestor(ctx context.Context, repoDir, ancestor, descendant string) (bool, error) {
	_, err := runGit(ctx, repoDir, "merge-base", "--is-ancestor", ancestor, descendant)
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	// Exit code 1 = not an ancestor; other failures (unknown object) surface as errors.
	if strings.Contains(err.Error(), "exit status 1") {
		return false, nil
	}
	return false, err
}

// FetchRemoteBranch refreshes refs/remotes/origin/<branch> and returns its SHA. It never
// touches local branches.
func FetchRemoteBranch(ctx context.Context, repoDir, branch string) (string, error) {
	refspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", branch, branch)
	if _, err := runGit(ctx, repoDir, "fetch", "--quiet", "--no-tags", "origin", refspec); err != nil {
		return "", fmt.Errorf("git fetch origin %s: %w", branch, err)
	}
	return RefSHA(ctx, repoDir, "refs/remotes/origin/"+branch)
}

// BranchWorktree returns the worktree path where refs/heads/<branch> is checked out ("" when
// it is not checked out anywhere).
func BranchWorktree(ctx context.Context, repoDir, branch string) (string, error) {
	out, err := runGit(ctx, repoDir, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	var cur string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "worktree "):
			cur = strings.TrimPrefix(line, "worktree ")
		case line == "branch refs/heads/"+branch:
			return cur, nil
		}
	}
	return "", nil
}

// DiffStatRange returns `git diff --stat from^..to` (the parent run's own commits).
func DiffStatRange(ctx context.Context, repoDir, from, to string) (string, error) {
	base := from + "^"
	if _, err := RefSHA(ctx, repoDir, base); err != nil {
		base = from // root commit
	}
	out, err := runGit(ctx, repoDir, "diff", "--stat", base, to)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(out, "\n"), nil
}
