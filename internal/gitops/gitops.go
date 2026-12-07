package gitops

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"bitrail/internal/contracts"
)

// ChangedFile represents a single modified, added, deleted, renamed, or untracked path in git.
type ChangedFile struct {
	Path   string
	Status string
}

// CreateWorktree creates an isolated git worktree at worktreePath detached at baseBranch (or HEAD).
func CreateWorktree(ctx context.Context, repoDir, worktreePath, baseBranch string) error {
	if strings.TrimSpace(repoDir) == "" {
		return fmt.Errorf("repoDir is required")
	}
	if strings.TrimSpace(worktreePath) == "" {
		return fmt.Errorf("worktreePath is required")
	}

	if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
		return fmt.Errorf("create worktree parent dir: %w", err)
	}

	// Best-effort prune of stale worktree metadata before adding.
	_, _ = runGit(ctx, repoDir, "worktree", "prune")

	ref := strings.TrimSpace(baseBranch)
	if ref == "" {
		ref = "HEAD"
	} else {
		// Verify ref exists; fall back to HEAD if configured default_branch doesn't exist locally.
		if _, err := runGit(ctx, repoDir, "rev-parse", "--verify", ref); err != nil {
			ref = "HEAD"
		}
	}

	if _, err := runGit(ctx, repoDir, "-c", "core.hooksPath=/dev/null", "worktree", "add", "--detach", worktreePath, ref); err != nil {
		return fmt.Errorf("git worktree add %s (%s): %w", worktreePath, ref, err)
	}
	return nil
}

// RemoveWorktree forcefully removes a git worktree and prunes git metadata.
func RemoveWorktree(ctx context.Context, repoDir, worktreePath string) error {
	if strings.TrimSpace(worktreePath) == "" {
		return nil
	}
	if strings.TrimSpace(repoDir) != "" {
		_, _ = runGit(ctx, repoDir, "worktree", "remove", "--force", worktreePath)
		_, _ = runGit(ctx, repoDir, "worktree", "prune")
	}
	if _, err := os.Stat(worktreePath); err == nil {
		if err := os.RemoveAll(worktreePath); err != nil {
			return fmt.Errorf("remove leftover worktree dir %s: %w", worktreePath, err)
		}
	}
	return nil
}

// CurrentBranch returns the active branch name (or "HEAD" if detached).
func CurrentBranch(ctx context.Context, repoDir string) (string, error) {
	out, err := runGit(ctx, repoDir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ChangedFiles parses `git status --porcelain=v1 -uall` into normalized forward-slash paths.
func ChangedFiles(ctx context.Context, workDir string) ([]ChangedFile, error) {
	out, err := runGit(ctx, workDir, "status", "--porcelain=v1", "-uall")
	if err != nil {
		return nil, fmt.Errorf("git status: %w", err)
	}

	var files []ChangedFile
	for _, line := range strings.Split(out, "\n") {
		if len(line) < 4 {
			continue
		}
		status := strings.TrimSpace(line[:2])
		rawPath := strings.TrimSpace(line[3:])
		// Handle renames: "R  old -> new"
		if idx := strings.Index(rawPath, " -> "); idx >= 0 {
			rawPath = rawPath[idx+4:]
		}
		rawPath = strings.Trim(rawPath, `"`)
		norm := normalizeRelPath(rawPath)
		if norm == "" {
			continue
		}
		files = append(files, ChangedFile{
			Path:   norm,
			Status: status,
		})
	}
	return files, nil
}

// CheckDiffScope validates that every changed file belongs to the approved ChangePlan.
// When allowKodaMemory is false (Execute / Gate 1), changes to .bitrail/ or AGENTS.md are rejected
// unless explicitly listed in allowed.
func CheckDiffScope(project string, changed []ChangedFile, allowed []contracts.FileChange, allowKodaMemory bool) []contracts.ScopeViolation {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, f := range allowed {
		norm := normalizeRelPath(f.Path)
		if norm != "" {
			allowedSet[norm] = struct{}{}
		}
	}

	var violations []contracts.ScopeViolation
	for _, ch := range changed {
		norm := normalizeRelPath(ch.Path)
		if _, ok := allowedSet[norm]; ok {
			continue
		}
		if allowKodaMemory && IsMemoryFile(norm) {
			continue
		}
		violations = append(violations, contracts.ScopeViolation{
			Project: project,
			File:    norm,
			Status:  ch.Status,
		})
	}
	return violations
}

// IsMemoryFile reports whether a repository-relative path belongs to BitRail's living memory.
func IsMemoryFile(relPath string) bool {
	norm := normalizeRelPath(relPath)
	return norm == "AGENTS.md" || norm == ".bitrail" || strings.HasPrefix(norm, ".bitrail/")
}

func normalizeRelPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	clean := filepath.ToSlash(filepath.Clean(trimmed))
	clean = strings.TrimPrefix(clean, "./")
	if clean == "." {
		return ""
	}
	return clean
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout.String())
		}
		return stdout.String(), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, errMsg)
	}
	return stdout.String(), nil
}

// UniqueBranchName returns branch when it is free (or already checked out in worktreeDir,
// i.e. a resumed delivery of the same run); otherwise branch-<suffix>, then -<suffix>-2 …
// Concurrent runs may derive the same slug; callers hold the repository lock.
func UniqueBranchName(ctx context.Context, repoDir, worktreeDir, branch, suffix string) (string, error) {
	if worktreeDir != "" {
		if cur, err := CurrentBranch(ctx, worktreeDir); err == nil && cur == branch {
			return branch, nil
		}
	}
	if suffix = strings.Trim(strings.TrimSpace(suffix), "-"); suffix == "" {
		suffix = "bitrail"
	}
	for i := 0; i < 100; i++ {
		cand := branch
		switch {
		case i == 1:
			cand = branch + "-" + suffix
		case i > 1:
			cand = fmt.Sprintf("%s-%s-%d", branch, suffix, i)
		}
		if _, err := runGit(ctx, repoDir, "rev-parse", "--verify", "--quiet", "refs/heads/"+cand); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return cand, nil
		}
	}
	return "", fmt.Errorf("no free branch name for %s", branch)
}
