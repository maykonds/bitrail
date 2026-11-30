package gitops

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SplitScopeExempt separates changes matching the project's scope_exempt globs (toolchain side
// effects such as android/local.properties rewritten by `flutter pub get`) from the rest. Exempt
// changes are neither Diff Scope violations nor delivered (never staged or committed).
func SplitScopeExempt(changed []ChangedFile, globs []string) (kept, exempt []ChangedFile) {
	if len(globs) == 0 {
		return changed, nil
	}
	for _, ch := range changed {
		if MatchGlob(ch.Path, globs) != "" {
			exempt = append(exempt, ch)
		} else {
			kept = append(kept, ch)
		}
	}
	return kept, exempt
}

// WorktreeLink is one symlink created (or skipped) by LinkWorktreeFiles.
type WorktreeLink struct {
	Path    string // repo-relative path inside the worktree
	Target  string // absolute symlink target
	Skipped string // reason when no link was created ("" = linked)
}

// LinkWorktreeFiles recreates files a fresh `git worktree add` lacks (gitignored symlinks or
// directories such as library/Zend) as symlinks inside worktreeDir. links maps a repo-relative
// path to its target: an absolute path, a path relative to repoDir, or "" for the same path in
// repoDir. Paths escaping the worktree are rejected; existing entries are left untouched
// (resume-safe). Missing targets are reported in Skipped and never fail the run.
func LinkWorktreeFiles(worktreeDir, repoDir string, links map[string]string) []WorktreeLink {
	worktreeDir, repoDir = filepath.Clean(worktreeDir), filepath.Clean(repoDir)
	keys := make([]string, 0, len(links))
	for k := range links {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var out []WorktreeLink
	for _, raw := range keys {
		rel := normalizeRelPath(raw)
		target := strings.TrimSpace(links[raw])
		l := WorktreeLink{Path: rel}
		if !isInsideRel(rel) {
			l.Path, l.Skipped = raw, "path must be relative and inside the worktree"
			out = append(out, l)
			continue
		}
		switch {
		case target == "":
			target = filepath.Join(repoDir, filepath.FromSlash(rel))
		case !filepath.IsAbs(target):
			target = filepath.Join(repoDir, target)
		}
		l.Target = filepath.Clean(target)

		linkPath := filepath.Join(worktreeDir, filepath.FromSlash(rel))
		if _, err := os.Lstat(linkPath); err == nil {
			l.Skipped = "already exists"
			out = append(out, l)
			continue
		}
		if _, err := os.Stat(l.Target); err != nil {
			l.Skipped = fmt.Sprintf("target not found: %s", l.Target)
			out = append(out, l)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
			l.Skipped = fmt.Sprintf("mkdir: %v", err)
			out = append(out, l)
			continue
		}
		if err := os.Symlink(l.Target, linkPath); err != nil {
			l.Skipped = fmt.Sprintf("symlink: %v", err)
		}
		out = append(out, l)
	}
	return out
}

// EnsureWorktreeDirs creates directories a fresh git worktree lacks (untracked runtime dirs such
// as public/tmp that the app or its tests write to). Paths escaping the worktree are skipped.
func EnsureWorktreeDirs(worktreeDir string, dirs []string) []WorktreeLink {
	worktreeDir = filepath.Clean(worktreeDir)
	var out []WorktreeLink
	for _, raw := range dirs {
		rel := normalizeRelPath(raw)
		l := WorktreeLink{Path: rel}
		if !isInsideRel(rel) {
			l.Path, l.Skipped = raw, "path must be relative and inside the worktree"
			out = append(out, l)
			continue
		}
		dir := filepath.Join(worktreeDir, filepath.FromSlash(rel))
		l.Target = dir
		if _, err := os.Lstat(dir); err == nil {
			l.Skipped = "already exists"
		} else if err := os.MkdirAll(dir, 0o755); err != nil {
			l.Skipped = fmt.Sprintf("mkdir: %v", err)
		}
		out = append(out, l)
	}
	return out
}

// isInsideRel reports whether a normalized relative path stays inside the worktree (and out of .git).
func isInsideRel(rel string) bool {
	return rel != "" && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, "../") && rel != ".git" && !strings.HasPrefix(rel, ".git/")
}
