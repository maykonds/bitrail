package worktree

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Path returns where the worktree of demandID lives for repoDir.
func (m *Manager) Path(repoDir, demandID string) string {
	abs, err := filepath.Abs(repoDir)
	if err != nil {
		abs = repoDir
	}
	return m.resolveWorktreePath(abs, demandID)
}

// MainRepo returns the main checkout that the worktree dir belongs to.
func MainRepo(ctx context.Context, dir string) (string, error) {
	out, err := runGit(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.Dir(filepath.FromSlash(strings.TrimSpace(out))), nil
}

// Head returns the current commit of dir.
func Head(ctx context.Context, dir string) (string, error) {
	out, err := runGit(ctx, dir, "rev-parse", "HEAD")
	return strings.TrimSpace(out), err
}

// MergeBase returns the common ancestor of HEAD and ref.
func MergeBase(ctx context.Context, dir, ref string) (string, error) {
	out, err := runGit(ctx, dir, "merge-base", "HEAD", ref)
	return strings.TrimSpace(out), err
}

// ChangesSince lists committed and uncommitted changes of dir relative to base
// (only uncommitted ones when base is empty).
func ChangesSince(ctx context.Context, dir, base string) ([]ChangedFile, error) {
	pending, err := ChangedFiles(ctx, dir)
	if err != nil || base == "" {
		return pending, err
	}
	out, err := runGit(ctx, dir, "diff", "--name-status", "--no-renames", "-z", base)
	if err != nil {
		return nil, err
	}
	var all []ChangedFile
	seen := map[string]bool{}
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		all = append(all, ChangedFile{Status: strings.TrimSpace(fields[i]), Path: fields[i+1]})
		seen[fields[i+1]] = true
	}
	for _, f := range pending {
		if f.Status == "??" && !seen[f.Path] {
			all = append(all, f)
		}
	}
	return all, nil
}

// Fingerprint identifies the code in dir: it changes on any commit or file edit
// outside exempt.
func Fingerprint(ctx context.Context, dir string, exempt []string) (string, error) {
	head, err := Head(ctx, dir)
	if err != nil {
		return "", err
	}
	changed, err := ChangedFiles(ctx, dir)
	if err != nil {
		return "", err
	}
	kept, _ := SplitScopeExempt(changed, exempt)
	parts := []string{head}
	for _, f := range kept {
		content := ""
		if info, serr := os.Stat(filepath.Join(dir, f.Path)); serr == nil {
			if info.IsDir() {
				content = strconv.FormatInt(info.ModTime().UnixNano(), 10)
			} else if raw, rerr := os.ReadFile(filepath.Join(dir, f.Path)); rerr == nil {
				sum := sha256.Sum256(raw)
				content = hex.EncodeToString(sum[:])
			}
		}
		parts = append(parts, f.Status+" "+f.Path+" "+content)
	}
	sort.Strings(parts[1:])
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:]), nil
}

// Unpublished counts uncommitted files and the commits since base that no remote has.
func Unpublished(ctx context.Context, dir, base string, exempt []string) (files, commits int) {
	if changed, err := ChangedFiles(ctx, dir); err == nil {
		kept, _ := SplitScopeExempt(changed, exempt)
		files = len(kept)
	}
	if base != "" {
		if out, err := runGit(ctx, dir, "rev-list", "--count", base+"..HEAD", "--not", "--remotes"); err == nil {
			commits, _ = strconv.Atoi(strings.TrimSpace(out))
		}
	}
	return files, commits
}
