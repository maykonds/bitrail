package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"bitrail/internal/core/repo"
)

// ErrWorktreeDirty is returned by SafeRemove when uncommitted intentional changes exist.
var ErrWorktreeDirty = errors.New("worktree has uncommitted changes")

// Allocation represents an active isolated git worktree + dedicated branch for a demand.
type Allocation struct {
	DemandID     string   `json:"demand_id"`
	RepoDir      string   `json:"repo_dir"`
	WorktreePath string   `json:"worktree_path"`
	Branch       string   `json:"branch"`
	Warnings     []string `json:"warnings,omitempty"`
}

// ChangedFile represents a single path from `git status --porcelain=v1 -uall`.
type ChangedFile struct {
	Path   string
	Status string
}

// Manager coordinates concurrent git worktrees safely across repositories (RF-03).
type Manager struct {
	baseDir string // optional central worktree dir; if empty uses <repo>/.bitrail/worktrees/<demand-id>
	locks   *KeyedLocks
}

// NewManager creates a WorktreeManager. Pass baseDir="" to store worktrees inside <repo>/.bitrail/worktrees/.
func NewManager(baseDir string, locks *KeyedLocks) *Manager {
	if locks == nil {
		locks = NewKeyedLocks()
	}
	return &Manager{baseDir: strings.TrimSpace(baseDir), locks: locks}
}

// Allocate creates a dedicated branch (bitrail/<demandID>) and isolated git worktree,
// then provisions any repo-declared gitignored links/dirs (with NTFS Junctions on Windows).
func (m *Manager) Allocate(ctx context.Context, demandID, repoDir string, cfg *repo.RepoConfig) (*Allocation, error) {
	if strings.TrimSpace(demandID) == "" {
		return nil, errors.New("demandID is required")
	}
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return nil, err
	}

	unlock, err := m.locks.Lock(ctx, repoLockKey(absRepo))
	if err != nil {
		return nil, err
	}
	defer unlock()

	// Best-effort prune stale metadata before creating.
	_, _ = runGit(ctx, absRepo, "worktree", "prune")

	wtPath := m.resolveWorktreePath(absRepo, demandID)
	if err := os.MkdirAll(filepath.Dir(wtPath), 0o755); err != nil {
		return nil, fmt.Errorf("create worktree parent: %w", err)
	}

	baseRef := "HEAD"
	if cfg != nil && strings.TrimSpace(cfg.Project.DefaultBranch) != "" {
		cand := strings.TrimSpace(cfg.Project.DefaultBranch)
		if _, err := runGit(ctx, absRepo, "rev-parse", "--verify", cand); err == nil {
			baseRef = cand
		}
	}

	branch, err := uniqueBranchName(ctx, absRepo, "bitrail/"+sanitizeBranchSlug(demandID))
	if err != nil {
		return nil, err
	}

	if _, err := runGit(ctx, absRepo, "-c", "core.hooksPath=/dev/null", "worktree", "add", "-b", branch, wtPath, baseRef); err != nil {
		return nil, fmt.Errorf("git worktree add %s (%s): %w", wtPath, branch, err)
	}

	alloc := &Allocation{
		DemandID:     demandID,
		RepoDir:      absRepo,
		WorktreePath: wtPath,
		Branch:       branch,
	}

	if cfg != nil {
		alloc.Warnings = append(alloc.Warnings, linkWorktreeExtras(wtPath, absRepo, cfg.Worktree.Links)...)
		alloc.Warnings = append(alloc.Warnings, ensureWorktreeDirs(wtPath, cfg.Worktree.Dirs)...)
	}
	return alloc, nil
}

// SafeRemove removes a worktree ONLY if it has no intentional uncommitted changes (excluding scopeExempt),
// unless force=true. This prevents silent loss of work done during interactive PTY attach (Risco 2).
func (m *Manager) SafeRemove(ctx context.Context, repoDir, worktreePath string, scopeExempt []string, force bool) error {
	if strings.TrimSpace(worktreePath) == "" {
		return nil
	}
	absRepo, _ := filepath.Abs(repoDir)
	unlock, err := m.locks.Lock(ctx, repoLockKey(absRepo))
	if err != nil {
		return err
	}
	defer unlock()

	if !force {
		if _, statErr := os.Stat(worktreePath); statErr == nil {
			changed, err := ChangedFiles(ctx, worktreePath)
			if err != nil {
				return fmt.Errorf("inspect worktree status before cleanup: %w", err)
			}
			kept, _ := SplitScopeExempt(changed, scopeExempt)
			if len(kept) > 0 {
				var names []string
				for _, c := range kept {
					names = append(names, c.Path)
				}
				return fmt.Errorf("%w (%d file(s): %s)", ErrWorktreeDirty, len(kept), strings.Join(names, ", "))
			}
		}
	}

	if absRepo != "" {
		_, _ = runGit(ctx, absRepo, "worktree", "remove", "--force", worktreePath)
		_, _ = runGit(ctx, absRepo, "worktree", "prune")
	}
	if _, err := os.Stat(worktreePath); err == nil {
		if err := os.RemoveAll(worktreePath); err != nil {
			return fmt.Errorf("remove leftover worktree dir %s: %w", worktreePath, err)
		}
	}
	return nil
}

// ChangedFiles parses `git status --porcelain=v1 -uall`.
func ChangedFiles(ctx context.Context, workDir string) ([]ChangedFile, error) {
	out, err := runGit(ctx, workDir, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		return nil, err
	}
	var outFiles []ChangedFile
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		line := entries[i]
		if len(line) < 4 {
			continue
		}
		if strings.ContainsAny(line[:2], "RC") {
			i++ // the next entry is the original path
		}
		if norm := normalizeRel(line[3:]); norm != "" {
			outFiles = append(outFiles, ChangedFile{Path: norm, Status: strings.TrimSpace(line[:2])})
		}
	}
	return outFiles, nil
}

// SplitScopeExempt separates known SDK/toolchain noise (e.g. android/local.properties) from real edits.
func SplitScopeExempt(changed []ChangedFile, globs []string) (kept, exempt []ChangedFile) {
	if len(globs) == 0 {
		return changed, nil
	}
	for _, c := range changed {
		if matchAnyGlob(c.Path, globs) {
			exempt = append(exempt, c)
		} else {
			kept = append(kept, c)
		}
	}
	return kept, exempt
}

// DiffStat returns `git diff --stat HEAD` for memory sync / critic summaries.
func DiffStat(ctx context.Context, workDir, base string) (string, error) {
	if base == "" {
		base = "HEAD"
	}
	return runGit(ctx, workDir, "diff", "--stat", base)
}

func (m *Manager) resolveWorktreePath(absRepo, demandID string) string {
	slug := sanitizeBranchSlug(demandID)
	if m.baseDir != "" {
		repoName := filepath.Base(absRepo)
		return filepath.Join(m.baseDir, repoName, slug)
	}
	return filepath.Join(absRepo, ".bitrail", "worktrees", slug)
}

func uniqueBranchName(ctx context.Context, repoDir, desired string) (string, error) {
	cand := desired
	for i := 1; i <= 50; i++ {
		if _, err := runGit(ctx, repoDir, "show-ref", "--verify", "--quiet", "refs/heads/"+cand); err != nil {
			return cand, nil
		}
		cand = fmt.Sprintf("%s-%d", desired, i+1)
	}
	return "", fmt.Errorf("could not allocate unique branch name from %q", desired)
}

func linkWorktreeExtras(worktreeDir, repoDir string, links map[string]string) []string {
	if len(links) == 0 {
		return nil
	}
	keys := make([]string, 0, len(links))
	for k := range links {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var warnings []string
	for _, raw := range keys {
		rel := normalizeRel(raw)
		if !isSafeRel(rel) {
			warnings = append(warnings, fmt.Sprintf("skipped unsafe worktree link %q", raw))
			continue
		}
		target := strings.TrimSpace(links[raw])
		switch {
		case target == "":
			target = filepath.Join(repoDir, filepath.FromSlash(rel))
		case !filepath.IsAbs(target):
			target = filepath.Join(repoDir, target)
		}
		target = filepath.Clean(target)
		dst := filepath.Join(worktreeDir, filepath.FromSlash(rel))
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if _, err := os.Stat(target); err != nil {
			warnings = append(warnings, fmt.Sprintf("worktree link target missing: %s", target))
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			warnings = append(warnings, fmt.Sprintf("mkdir for %s: %v", rel, err))
			continue
		}
		if err := createPlatformLink(target, dst); err != nil {
			warnings = append(warnings, fmt.Sprintf("link %s -> %s: %v", rel, target, err))
		}
	}
	return warnings
}

func ensureWorktreeDirs(worktreeDir string, dirs []string) []string {
	var warnings []string
	for _, raw := range dirs {
		rel := normalizeRel(raw)
		if !isSafeRel(rel) {
			warnings = append(warnings, fmt.Sprintf("skipped unsafe worktree dir %q", raw))
			continue
		}
		dst := filepath.Join(worktreeDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(dst, 0o755); err != nil {
			warnings = append(warnings, fmt.Sprintf("mkdir %s: %v", rel, err))
		}
	}
	return warnings
}

func sanitizeBranchSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "demand"
	}
	return res
}

func normalizeRel(p string) string {
	c := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
	c = strings.TrimPrefix(c, "./")
	if c == "." {
		return ""
	}
	return c
}

func isSafeRel(rel string) bool {
	return rel != "" && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, "../") && rel != ".git" && !strings.HasPrefix(rel, ".git/")
}

func matchAnyGlob(target string, globs []string) bool {
	for _, g := range globs {
		norm := normalizeRel(g)
		if strings.HasSuffix(norm, "/**") {
			base := strings.TrimSuffix(norm, "/**")
			if target == base || strings.HasPrefix(target, base+"/") {
				return true
			}
		}
		if ok, err := path.Match(norm, target); err == nil && ok {
			return true
		}
	}
	return false
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return stdout.String(), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, msg)
	}
	return stdout.String(), nil
}
