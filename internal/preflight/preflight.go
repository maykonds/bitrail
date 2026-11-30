package preflight

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"koda/internal/config"
	"koda/internal/skills"
)

const (
	DefaultMaxTreeDepth     = 4
	DefaultMaxTreeEntries   = 200
	DefaultMaxKeyFileBytes  = 8192
	defaultGitCommandTimout = 3 * time.Second
)

var (
	// mentionRegex matches @project tokens at the start of string or after whitespace,
	// avoiding false positives on email addresses like user@domain.
	mentionRegex = regexp.MustCompile(`(?:^|\s)@([a-zA-Z0-9_-]+)`)

	defaultIgnoreDirs = map[string]struct{}{
		".git":         {},
		"node_modules": {},
		".idea":        {},
		".vscode":      {},
		".dart_tool":   {},
	}
)

// Request configures a deterministic pre-flight collection run (0 tokens).
type Request struct {
	RunID           string
	Timestamp       time.Time
	Prompt          string
	ProjectsFile    *config.ProjectsFile
	SkillsDir       string
	MaxTreeDepth    int
	MaxTreeEntries  int
	MaxKeyFileBytes int
}

// Result contains the rendered 01-context.md (Contract A) and metadata.
type Result struct {
	RunID           string
	Projects        []string
	ContextMarkdown string
	Duration        time.Duration
}

// ParseProjectMentions extracts unique @project IDs in order of appearance.
func ParseProjectMentions(prompt string) []string {
	matches := mentionRegex.FindAllStringSubmatch(prompt, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		id := m[1]
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// Run executes deterministic pre-flight collection and renders Contract A (01-context.md).
func Run(ctx context.Context, req Request) (*Result, error) {
	start := time.Now()
	if req.ProjectsFile == nil {
		return nil, fmt.Errorf("projects file is required")
	}

	mentions := ParseProjectMentions(req.Prompt)
	if len(mentions) == 0 {
		return nil, fmt.Errorf("no @project mentioned in prompt (use @project-id)")
	}

	resolved := make([]resolvedProject, 0, len(mentions))
	stacks := make([]string, 0, len(mentions))
	for _, id := range mentions {
		proj, ok := req.ProjectsFile.Projects[id]
		if !ok {
			return nil, fmt.Errorf("unknown project @%s (not found in projects.yaml)", id)
		}
		expandedPath, err := config.ExpandPath(proj.Path)
		if err != nil {
			return nil, fmt.Errorf("expand path for @%s: %w", id, err)
		}
		info, err := os.Stat(expandedPath)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("project @%s path does not exist or is not a directory: %s", id, expandedPath)
		}
		resolved = append(resolved, resolvedProject{
			ID:           id,
			Config:       proj,
			ExpandedPath: expandedPath,
		})
		if proj.Stack != "" {
			stacks = append(stacks, proj.Stack)
		}
	}

	maxDepth := req.MaxTreeDepth
	if maxDepth <= 0 {
		maxDepth = DefaultMaxTreeDepth
	}
	maxEntries := req.MaxTreeEntries
	if maxEntries <= 0 {
		maxEntries = DefaultMaxTreeEntries
	}
	maxKeyBytes := req.MaxKeyFileBytes
	if maxKeyBytes <= 0 {
		maxKeyBytes = DefaultMaxKeyFileBytes
	}

	ts := req.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	composer := skills.New(req.SkillsDir)
	globalAndStackSkills, err := composer.Compose(skills.ComposeOptions{
		Stacks: stacks,
	})
	if err != nil {
		return nil, fmt.Errorf("compose global/stack skills: %w", err)
	}

	var b strings.Builder

	// Section 1: # DEMANDA
	b.WriteString("# DEMANDA\n\n")
	fmt.Fprintf(&b, "- **Run ID:** `%s`\n", req.RunID)
	fmt.Fprintf(&b, "- **Timestamp:** `%s`\n", ts.Format(time.RFC3339))
	fmt.Fprintf(&b, "- **Projetos resolvidos:** %s\n\n", formatMentionList(mentions))
	b.WriteString("## Prompt\n\n")
	b.WriteString(strings.TrimSpace(req.Prompt) + "\n\n")

	// Section 2: # REGRAS GLOBAIS E DE STACK
	b.WriteString("# REGRAS GLOBAIS E DE STACK\n\n")
	if rendered := strings.TrimSpace(globalAndStackSkills.Render()); rendered != "" {
		b.WriteString(rendered + "\n\n")
	} else {
		b.WriteString("_Nenhuma skill global ou de stack encontrada._\n\n")
	}

	// Section 3: # CONTEXTO POR PROJETO
	b.WriteString("# CONTEXTO POR PROJETO\n\n")
	for _, rp := range resolved {
		if err := writeProjectContext(ctx, &b, rp, composer, maxDepth, maxEntries, maxKeyBytes); err != nil {
			return nil, fmt.Errorf("collect context for @%s: %w", rp.ID, err)
		}
	}

	return &Result{
		RunID:           req.RunID,
		Projects:        mentions,
		ContextMarkdown: b.String(),
		Duration:        time.Since(start),
	}, nil
}

type resolvedProject struct {
	ID           string
	Config       config.ProjectConfig
	ExpandedPath string
}

func formatMentionList(ids []string) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = "`@" + id + "`"
	}
	return strings.Join(parts, ", ")
}

func writeProjectContext(
	ctx context.Context,
	b *strings.Builder,
	rp resolvedProject,
	composer *skills.Composer,
	maxDepth int,
	maxEntries int,
	maxKeyBytes int,
) error {
	fmt.Fprintf(b, "## `@%s`", rp.ID)
	if rp.Config.DisplayName != "" {
		fmt.Fprintf(b, " — %s", rp.Config.DisplayName)
	}
	b.WriteString("\n\n")

	branch, statusShort := collectGitInfo(ctx, rp.ExpandedPath)
	fmt.Fprintf(b, "- **Path:** `%s`\n", rp.ExpandedPath)
	fmt.Fprintf(b, "- **Stack:** `%s`\n", rp.Config.Stack)
	fmt.Fprintf(b, "- **Branch atual:** `%s`\n", branch)
	if rp.Config.DefaultBranch != "" {
		fmt.Fprintf(b, "- **Default branch:** `%s`\n", rp.Config.DefaultBranch)
	}
	if rp.Config.Target.Runtime != "" || rp.Config.Target.Budgets != "" {
		fmt.Fprintf(b, "- **Target:** runtime=`%s` | budgets=`%s`\n", rp.Config.Target.Runtime, rp.Config.Target.Budgets)
	}
	b.WriteByte('\n')

	b.WriteString("### Git Status (`git status --short`)\n```text\n")
	if strings.TrimSpace(statusShort) == "" {
		b.WriteString("(clean)\n")
	} else {
		b.WriteString(strings.TrimRight(statusShort, "\n") + "\n")
	}
	b.WriteString("```\n\n")

	// Progressive disclosure: load .koda/{context,rules,decisions}.md and .koda/specs/INDEX.md ONLY.
	// Never load body of past specs in .koda/specs/<run_id>.md.
	kodaFiles := []string{
		".koda/context.md",
		".koda/rules.md",
		".koda/decisions.md",
		".koda/specs/INDEX.md",
	}
	hasKoda := false
	for _, rel := range kodaFiles {
		full := filepath.Join(rp.ExpandedPath, filepath.FromSlash(rel))
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if !hasKoda {
			b.WriteString("### Memória Arquitetural (`.koda/`)\n\n")
			hasKoda = true
		}
		fmt.Fprintf(b, "#### `%s`\n%s\n\n", rel, strings.TrimSpace(string(data)))
	}

	// Project-level skills (Layer 3).
	if len(rp.Config.Skills) > 0 || rp.ID != "" {
		projSkills, err := composer.Compose(skills.ComposeOptions{
			ProjectIDs:        []string{rp.ID},
			ProjectSkillPaths: filterNonGlobalProjectSkills(rp.Config.Skills, rp.Config.Stack),
		})
		if err == nil {
			var projEntries []skills.SkillEntry
			for _, e := range projSkills.Entries {
				if e.Layer == "project" {
					projEntries = append(projEntries, e)
				}
			}
			if len(projEntries) > 0 {
				b.WriteString("### Skills do Projeto\n\n")
				for _, e := range projEntries {
					fmt.Fprintf(b, "#### `%s`\n%s\n\n", e.RelPath, strings.TrimSpace(e.Content))
				}
			}
		}
	}

	// Key files (truncated to maxKeyBytes).
	if len(rp.Config.KeyFiles) > 0 {
		b.WriteString("### Key Files\n\n")
		for _, rel := range rp.Config.KeyFiles {
			full := filepath.Join(rp.ExpandedPath, filepath.FromSlash(rel))
			content, truncated, err := readFileCapped(full, maxKeyBytes)
			if err != nil {
				fmt.Fprintf(b, "#### `%s`\n_(não encontrado: %v)_\n\n", rel, err)
				continue
			}
			fmt.Fprintf(b, "#### `%s`", rel)
			if truncated {
				fmt.Fprintf(b, " _(truncado em %d bytes)_", maxKeyBytes)
			}
			b.WriteString("\n```text\n")
			b.WriteString(strings.TrimRight(content, "\n") + "\n")
			b.WriteString("```\n\n")
		}
	}

	// Lean directory tree (max depth 4, respecting ignore_globs).
	treeLines, truncatedTree, err := buildLeanTree(rp.ExpandedPath, rp.Config.IgnoreGlobs, maxDepth, maxEntries)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "### Árvore Enxuta (profundidade máx. %d)\n```text\n", maxDepth)
	for _, line := range treeLines {
		b.WriteString(line + "\n")
	}
	if truncatedTree {
		fmt.Fprintf(b, "... (truncado em %d entradas)\n", maxEntries)
	}
	b.WriteString("```\n\n")

	// Checks from projects.yaml.
	if len(rp.Config.Checks) > 0 {
		b.WriteString("### Comandos de Verificação (`checks`)\n")
		keys := make([]string, 0, len(rp.Config.Checks))
		for k := range rp.Config.Checks {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(b, "- **%s:** `%s`\n", k, rp.Config.Checks[k])
		}
		b.WriteByte('\n')
	}

	return nil
}

func filterNonGlobalProjectSkills(paths []string, stack string) []string {
	stackPath := "stacks/" + stack + ".md"
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		clean := filepath.ToSlash(filepath.Clean(p))
		if stack != "" && clean == stackPath {
			continue
		}
		out = append(out, p)
	}
	return out
}

func collectGitInfo(ctx context.Context, repoDir string) (branch string, statusShort string) {
	gitCtx, cancel := context.WithTimeout(ctx, defaultGitCommandTimout)
	defer cancel()

	branchCmd := exec.CommandContext(gitCtx, "git", "rev-parse", "--abbrev-ref", "HEAD")
	branchCmd.Dir = repoDir
	branchOut, err := branchCmd.Output()
	if err != nil {
		return "(not a git repo)", "(not a git repo)"
	}
	branch = strings.TrimSpace(string(branchOut))

	statusCmd := exec.CommandContext(gitCtx, "git", "status", "--short")
	statusCmd.Dir = repoDir
	statusOut, err := statusCmd.Output()
	if err != nil {
		return branch, fmt.Sprintf("(git status error: %v)", err)
	}
	return branch, string(statusOut)
}

func readFileCapped(fullPath string, maxBytes int) (string, bool, error) {
	f, err := os.Open(fullPath)
	if err != nil {
		return "", false, err
	}
	defer f.Close()

	buf := make([]byte, maxBytes+1)
	n, err := f.Read(buf)
	if err != nil && err.Error() != "EOF" && n == 0 {
		return "", false, err
	}
	buf = buf[:n]
	truncated := len(buf) > maxBytes
	if truncated {
		buf = buf[:maxBytes]
	}
	// Avoid embedding raw NUL bytes from binary files.
	if bytes.IndexByte(buf, 0) >= 0 {
		return "(binary file omitted)", truncated, nil
	}
	return string(buf), truncated, nil
}

func buildLeanTree(root string, ignoreGlobs []string, maxDepth int, maxEntries int) ([]string, bool, error) {
	var lines []string
	truncated := false

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		name := d.Name()

		if d.IsDir() {
			if _, ignored := defaultIgnoreDirs[name]; ignored {
				return filepath.SkipDir
			}
		}
		if matchesAnyGlob(relSlash, name, d.IsDir(), ignoreGlobs) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		depth := strings.Count(relSlash, "/") + 1
		if depth > maxDepth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if len(lines) >= maxEntries {
			truncated = true
			return fs.SkipAll
		}

		indent := strings.Repeat("  ", depth-1)
		suffix := ""
		if d.IsDir() {
			suffix = "/"
		}
		lines = append(lines, indent+name+suffix)
		return nil
	})
	if err != nil && err != fs.SkipAll {
		return nil, false, err
	}
	return lines, truncated, nil
}

func matchesAnyGlob(relSlash, baseName string, isDir bool, globs []string) bool {
	for _, raw := range globs {
		g := strings.TrimSpace(filepath.ToSlash(raw))
		if g == "" {
			continue
		}
		// Handle directory prefix globs like "vendor/**" or "build/**".
		if strings.HasSuffix(g, "/**") {
			prefix := strings.TrimSuffix(g, "/**")
			if relSlash == prefix || strings.HasPrefix(relSlash, prefix+"/") {
				return true
			}
			continue
		}
		if matched, _ := path.Match(g, relSlash); matched {
			return true
		}
		if matched, _ := path.Match(g, baseName); matched {
			return true
		}
		if isDir {
			if matched, _ := path.Match(strings.TrimSuffix(g, "/"), relSlash); matched {
				return true
			}
		}
	}
	return false
}
