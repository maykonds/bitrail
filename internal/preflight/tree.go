package preflight

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// maxTreeChildrenPerDir bounds how many entries a single directory contributes, so one
	// huge directory (e.g. android/) cannot starve lib/, cmd/ or internal/.
	maxTreeChildrenPerDir = 25
	// maxGitStatusLines bounds the `git status --short` section.
	maxGitStatusLines = 50
	// maxFallbackWalkPaths bounds the non-git fallback walk.
	maxFallbackWalkPaths = 20000
)

type treeNode struct {
	name     string
	dir      bool
	children map[string]*treeNode
	shown    []*treeNode
}

func (n *treeNode) child(name string, dir bool) *treeNode {
	if n.children == nil {
		n.children = make(map[string]*treeNode)
	}
	c, ok := n.children[name]
	if !ok {
		c = &treeNode{name: name, dir: dir}
		n.children[name] = c
	}
	if dir {
		c.dir = true
	}
	return c
}

func (n *treeNode) sortedChildren() []*treeNode {
	out := make([]*treeNode, 0, len(n.children))
	for _, c := range n.children {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// buildLeanTree renders a breadth-first, per-directory-capped tree of the project.
// Files come from `git ls-files --cached --others --exclude-standard` (honours .gitignore),
// falling back to a filesystem walk outside Git. ignore_globs and defaultIgnoreDirs apply
// in both cases; maxDepth and maxEntries keep their meaning.
func buildLeanTree(ctx context.Context, root string, ignoreGlobs []string, maxDepth int, maxEntries int) ([]string, bool, error) {
	tree := &treeNode{dir: true}
	insert := func(relSlash string, isDir bool) {
		parts := strings.Split(relSlash, "/")
		node := tree
		for i, comp := range parts {
			if comp == "" || comp == "." {
				return
			}
			if i+1 > maxDepth {
				return
			}
			compIsDir := isDir || i < len(parts)-1
			if compIsDir {
				if _, ignored := defaultIgnoreDirs[comp]; ignored {
					return
				}
			}
			if matchesAnyGlob(strings.Join(parts[:i+1], "/"), comp, compIsDir, ignoreGlobs) {
				return
			}
			node = node.child(comp, compIsDir)
		}
	}

	if files, ok := gitListFiles(ctx, root); ok {
		for _, f := range files {
			insert(f, false)
		}
	} else if err := walkTreePaths(root, maxDepth, insert); err != nil {
		return nil, false, err
	}

	// Breadth-first selection under the global and per-directory caps.
	count, truncated := 0, false
	queue := []*treeNode{tree}
	for len(queue) > 0 && !truncated {
		n := queue[0]
		queue = queue[1:]
		kids := n.sortedChildren()
		if len(kids) > maxTreeChildrenPerDir {
			kids = kids[:maxTreeChildrenPerDir]
		}
		for _, k := range kids {
			if count >= maxEntries {
				truncated = true
				break
			}
			n.shown = append(n.shown, k)
			count++
			if k.dir {
				queue = append(queue, k)
			}
		}
	}

	var lines []string
	var render func(n *treeNode, depth int)
	render = func(n *treeNode, depth int) {
		indent := strings.Repeat("  ", depth)
		for _, k := range n.shown {
			suffix := ""
			if k.dir {
				suffix = "/"
			}
			lines = append(lines, indent+k.name+suffix)
			if k.dir {
				render(k, depth+1)
			}
		}
		if omitted := len(n.children) - len(n.shown); omitted > 0 && len(n.shown) > 0 {
			lines = append(lines, fmt.Sprintf("%s… (+%d)", indent, omitted))
		}
	}
	render(tree, 0)
	return lines, truncated, nil
}

// gitListFiles lists tracked and untracked-but-not-ignored files relative to root.
func gitListFiles(ctx context.Context, root string) ([]string, bool) {
	gitCtx, cancel := context.WithTimeout(ctx, defaultGitCommandTimout)
	defer cancel()
	cmd := exec.CommandContext(gitCtx, "git", "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	var files []string
	for _, f := range bytes.Split(out, []byte{0}) {
		if len(f) > 0 {
			files = append(files, string(f))
		}
	}
	return files, true
}

// walkTreePaths is the non-git fallback: lexical WalkDir bounded by depth and path count.
func walkTreePaths(root string, maxDepth int, insert func(string, bool)) error {
	seen := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			if _, ignored := defaultIgnoreDirs[d.Name()]; ignored {
				return filepath.SkipDir
			}
			if strings.Count(relSlash, "/")+1 > maxDepth {
				return filepath.SkipDir
			}
		}
		if seen++; seen > maxFallbackWalkPaths {
			return fs.SkipAll
		}
		insert(relSlash, d.IsDir())
		return nil
	})
	if err != nil && err != fs.SkipAll {
		return err
	}
	return nil
}

// capStatusLines keeps the first max lines of `git status --short`.
func capStatusLines(status string, max int) string {
	lines := strings.Split(strings.TrimRight(status, "\n"), "\n")
	if len(lines) <= max {
		return strings.Join(lines, "\n") + "\n"
	}
	return strings.Join(lines[:max], "\n") + fmt.Sprintf("\n… (+%d arquivos)\n", len(lines)-max)
}
