package gitops

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"koda/internal/contracts"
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

	if _, err := runGit(ctx, repoDir, "worktree", "add", "--detach", worktreePath, ref); err != nil {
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

// Diff returns the unified git diff against HEAD, plus synthetic diffs for untracked files
// so Blind Critic and Consolidate always inspect newly created files as well.
func Diff(ctx context.Context, workDir string) (string, error) {
	trackedDiff, err := runGit(ctx, workDir, "diff", "HEAD")
	if err != nil {
		// Fallback when repo has no commits yet.
		trackedDiff, err = runGit(ctx, workDir, "diff")
		if err != nil {
			return "", fmt.Errorf("git diff: %w", err)
		}
	}

	untrackedRaw, err := runGit(ctx, workDir, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return trackedDiff, nil
	}

	var b strings.Builder
	b.WriteString(trackedDiff)
	for _, rel := range strings.Split(untrackedRaw, "\n") {
		rel = strings.TrimSpace(rel)
		if rel == "" {
			continue
		}
		full := filepath.Join(workDir, filepath.FromSlash(rel))
		data, readErr := os.ReadFile(full)
		if readErr != nil {
			continue
		}
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		norm := normalizeRelPath(rel)
		fmt.Fprintf(&b, "diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n", norm, norm, norm)
		if bytes.IndexByte(data, 0) >= 0 {
			b.WriteString("Binary files /dev/null and b/" + norm + " differ\n")
			continue
		}
		lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
		for _, l := range lines {
			b.WriteString("+" + l + "\n")
		}
	}
	return b.String(), nil
}

// CheckDiffScope validates that every changed file belongs to the approved ChangePlan.
// When allowKodaMemory is false (Execute / Gate 1), changes to .koda/ or AGENTS.md are rejected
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

// IsMemoryFile reports whether a repository-relative path belongs to KODA's living memory.
func IsMemoryFile(relPath string) bool {
	norm := normalizeRelPath(relPath)
	return norm == "AGENTS.md" || norm == ".koda" || strings.HasPrefix(norm, ".koda/")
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
