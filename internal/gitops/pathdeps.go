package gitops

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Local path dependencies (`path: ../plugins/x` in pubspec.yaml, `replace m => ../x` in go.mod,
// composer `"type": "path"` repositories) resolve lexically from the manifest's directory. In
// an isolated worktree at <base>/<run_id>/<project> those paths point to non-existent siblings,
// so checks such as `flutter analyze` fail. LinkPathDeps recreates them inside the run
// directory as symlinks (outside every worktree: never committed, never seen by the Diff Scope
// Guard).

// PathDepLink is one symlink created (or skipped) for a local path dependency.
type PathDepLink struct {
	Manifest string // manifest that declared the dependency (relative to the worktree)
	Dep      string // declared relative path
	Link     string // symlink path (inside the run directory); "" when skipped
	Target   string // what the link points to (original dir or another demand worktree)
	Skipped  string // reason when no link was created ("" = linked or already resolvable)
}

var (
	manifestNames   = []string{"pubspec.yaml", "pubspec_overrides.yaml", "go.mod", "composer.json"}
	goReplaceLocalR = regexp.MustCompile(`=>\s*(\.{1,2}/[^\s]*)`)
)

// LinkPathDeps scans the tracked manifests of worktreeDir for relative path dependencies that
// escape the worktree and links each one inside runDir, mirroring how the path resolves from
// repoDir. demandWorktrees maps the original repo dir of every project of the demand to its
// worktree: a dependency on a project of the demand links to that worktree (so checks see the
// demand's changes); any other dependency links to the original directory. Paths that would
// resolve above runDir are skipped (never writes outside the run directory). Existing entries
// are left untouched (resume-safe). Errors on single links are reported in Skipped.
func LinkPathDeps(ctx context.Context, worktreeDir, repoDir, runDir string, demandWorktrees map[string]string) ([]PathDepLink, error) {
	worktreeDir, repoDir, runDir = filepath.Clean(worktreeDir), filepath.Clean(repoDir), filepath.Clean(runDir)
	manifests, err := trackedManifests(ctx, worktreeDir)
	if err != nil {
		return nil, err
	}
	overrides := make(map[string]string, len(demandWorktrees))
	for repo, wt := range demandWorktrees {
		overrides[filepath.Clean(repo)] = filepath.Clean(wt)
	}

	var out []PathDepLink
	seen := map[string]bool{}
	for _, rel := range manifests {
		data, err := os.ReadFile(filepath.Join(worktreeDir, rel))
		if err != nil {
			continue
		}
		dir := filepath.Dir(rel)
		for _, dep := range parseLocalPathDeps(filepath.Base(rel), data) {
			if filepath.IsAbs(dep) {
				continue // absolute paths already resolve from the worktree
			}
			resolved := filepath.Join(worktreeDir, dir, dep)
			if within(resolved, worktreeDir) {
				continue // inside the repo: the worktree already has it
			}
			l := PathDepLink{Manifest: rel, Dep: dep}
			if !within(resolved, runDir) || resolved == runDir {
				l.Skipped = "resolves outside the run directory"
				out = append(out, l)
				continue
			}
			// Topmost escaping entry: its parent is the run dir or an ancestor of the worktree.
			link := resolved
			for p := filepath.Dir(link); !within(worktreeDir, p); p = filepath.Dir(link) {
				link = p
			}
			relLink, err := filepath.Rel(worktreeDir, link)
			if err != nil {
				continue
			}
			if seen[link] {
				continue
			}
			seen[link] = true
			l.Link = link
			l.Target = filepath.Join(repoDir, relLink)
			if _, err := os.Lstat(link); err == nil {
				l.Skipped = "already exists"
				out = append(out, l)
				continue
			}
			if _, err := os.Stat(l.Target); err != nil {
				l.Skipped = fmt.Sprintf("original %s not found", l.Target)
				out = append(out, l)
				continue
			}
			if wt, ok := overrides[l.Target]; ok {
				l.Target = wt
			}
			if err := mirrorLink(link, l.Target, overrides); err != nil {
				l.Skipped = err.Error()
			}
			out = append(out, l)
		}
	}
	return out, nil
}

// mirrorLink makes link resolve to orig. When a demand worktree replaces some directory
// below orig, link becomes a real directory whose entries are linked one by one (recursing
// towards the override) so that project resolves to its worktree instead of the original.
func mirrorLink(link, orig string, overrides map[string]string) error {
	if wt, ok := overrides[orig]; ok {
		return os.Symlink(wt, link)
	}
	nested := false
	for repo := range overrides {
		if repo != orig && within(repo, orig) {
			nested = true
			break
		}
	}
	if !nested {
		return os.Symlink(orig, link)
	}
	if err := os.MkdirAll(link, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(orig)
	if err != nil {
		return err
	}
	for _, e := range entries {
		child := filepath.Join(link, e.Name())
		if _, err := os.Lstat(child); err == nil {
			continue
		}
		if err := mirrorLink(child, filepath.Join(orig, e.Name()), overrides); err != nil {
			return err
		}
	}
	return nil
}

// RemovePathDepLinks deletes the symlinks (and the directories made only of them) that
// LinkPathDeps created directly inside runDir, skipping project worktrees in keep. It never
// follows a symlink and never removes a regular file. runDir itself is removed when empty.
func RemovePathDepLinks(runDir string, keep map[string]bool) {
	entries, err := os.ReadDir(runDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(runDir, e.Name())
		if keep[filepath.Clean(p)] {
			continue
		}
		removeLinkTree(p)
	}
	_ = os.Remove(runDir) // only succeeds when empty
}

// removeLinkTree removes symlinks under p and then p if it became empty.
func removeLinkTree(p string) {
	info, err := os.Lstat(p)
	if err != nil {
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(p)
		return
	}
	if !info.IsDir() {
		return
	}
	if _, err := os.Stat(filepath.Join(p, ".git")); err == nil {
		return // a git worktree / repo: never touch
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return
	}
	for _, e := range entries {
		removeLinkTree(filepath.Join(p, e.Name()))
	}
	_ = os.Remove(p)
}

func trackedManifests(ctx context.Context, dir string) ([]string, error) {
	args := []string{"ls-files", "-z", "--"}
	for _, n := range manifestNames {
		args = append(args, n, "**/"+n)
	}
	out, err := runGit(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f = strings.TrimSpace(f); f != "" {
			files = append(files, filepath.FromSlash(f))
		}
	}
	sort.Strings(files)
	return files, nil
}

// parseLocalPathDeps extracts relative local dependency paths from one manifest.
func parseLocalPathDeps(name string, data []byte) []string {
	var deps []string
	switch name {
	case "pubspec.yaml", "pubspec_overrides.yaml":
		var doc map[string]any
		if yaml.Unmarshal(data, &doc) != nil {
			return nil
		}
		for _, section := range []string{"dependencies", "dev_dependencies", "dependency_overrides"} {
			pkgs, _ := doc[section].(map[string]any)
			for _, spec := range pkgs {
				if m, ok := spec.(map[string]any); ok {
					if p, ok := m["path"].(string); ok && strings.TrimSpace(p) != "" {
						deps = append(deps, strings.TrimSpace(p))
					}
				}
			}
		}
	case "go.mod":
		for _, line := range strings.Split(string(data), "\n") {
			if m := goReplaceLocalR.FindStringSubmatch(line); m != nil {
				deps = append(deps, m[1])
			}
		}
	case "composer.json":
		var doc struct {
			Repositories json.RawMessage `json:"repositories"`
		}
		if json.Unmarshal(data, &doc) != nil {
			return nil
		}
		var list []map[string]any
		if json.Unmarshal(doc.Repositories, &list) != nil {
			var byName map[string]map[string]any // composer also accepts an object
			if json.Unmarshal(doc.Repositories, &byName) != nil {
				return nil
			}
			for _, r := range byName {
				list = append(list, r)
			}
		}
		for _, r := range list {
			if t, _ := r["type"].(string); t == "path" {
				if u, ok := r["url"].(string); ok && !strings.ContainsAny(u, "*?[") {
					deps = append(deps, u)
				}
			}
		}
	}
	for i, d := range deps {
		deps[i] = filepath.FromSlash(d)
	}
	sort.Strings(deps)
	return deps
}

// within reports whether p is base or lies below it (lexically).
func within(p, base string) bool {
	rel, err := filepath.Rel(base, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
