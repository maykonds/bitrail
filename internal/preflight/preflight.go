package preflight

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"bitrail/internal/config"
	"bitrail/internal/skills"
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
	// Impact enables the deterministic impact map (M24) and per-area memory loading; nil keeps
	// the plain preflight (`bitrail preflight` without --impact, which must stay < 500 ms).
	Impact *ImpactOptions
	// MaxAreas caps .bitrail/areas/*.md loaded per project (<= 0 = DefaultMaxAreasPerRun).
	MaxAreas int
}

// Result contains the rendered 01-context.md (Contract A), its traceable manifest, and metadata.
type Result struct {
	RunID           string
	Projects        []string
	ContextMarkdown string
	Manifest        *ContextManifest
	// Impact is the map rendered into 01-context.md (nil when Request.Impact is nil).
	Impact   *ImpactReport
	Duration time.Duration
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
		manifest, err := config.LoadRepoManifest(expandedPath)
		if err != nil {
			return nil, fmt.Errorf("load repo manifest for @%s: %w", id, err)
		}
		if manifest != nil {
			proj = config.MergeProjectWithManifest(proj, manifest)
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

	manifest := &ContextManifest{
		SchemaVersion: 1,
		RunID:         req.RunID,
	}

	var b strings.Builder

	// Section 1: # DEMANDA
	b.WriteString("# DEMANDA\n\n")
	fmt.Fprintf(&b, "- **Run ID:** `%s`\n", req.RunID)
	fmt.Fprintf(&b, "- **Timestamp:** `%s`\n", ts.Format(time.RFC3339))
	fmt.Fprintf(&b, "- **Projetos resolvidos:** %s\n\n", formatMentionList(mentions))
	b.WriteString("## Prompt\n\n")
	b.WriteString(strings.TrimSpace(req.Prompt) + "\n\n")
	manifest.add("prompt", "", "prompt", strings.TrimSpace(req.Prompt), "user demand", "required", false)

	// Section 2: # REGRAS GLOBAIS E DE STACK
	b.WriteString("# REGRAS GLOBAIS E DE STACK\n\n")
	if rendered := strings.TrimSpace(globalAndStackSkills.Render()); rendered != "" {
		b.WriteString(rendered + "\n\n")
		for _, e := range globalAndStackSkills.Entries {
			manifest.add(e.RelPath, "", "skill", e.Content, e.Layer+" skill", "high", false)
		}
	} else {
		b.WriteString("_Nenhuma skill global ou de stack encontrada._\n\n")
	}

	// Impact map + per-area memory (M24): computed before the project sections so matched
	// areas load next to the project's .bitrail/ memory.
	var impact *ImpactReport
	areasByProject := make(map[string][]AreaMatch, len(resolved))
	if req.Impact != nil {
		impact = &ImpactReport{SchemaVersion: 1, RunID: req.RunID}
		for _, rp := range resolved {
			pi := ComputeImpact(ctx, ImpactInput{Project: rp.ID, RepoDir: rp.ExpandedPath, Stack: rp.Config.Stack, Prompt: req.Prompt}, *req.Impact)
			areas, warns := LoadAreas(rp.ExpandedPath)
			for _, w := range warns {
				pi.Notes = append(pi.Notes, "área ignorada: "+w)
			}
			matches := MatchAreas(areas, pi.RelevantFiles(), req.MaxAreas)
			for _, m := range matches {
				pi.Areas = append(pi.Areas, m.Area.Name)
			}
			areasByProject[rp.ID] = matches
			impact.Projects = append(impact.Projects, pi)
		}
	}

	// Section 3: # CONTEXTO POR PROJETO
	b.WriteString("# CONTEXTO POR PROJETO\n\n")
	for _, rp := range resolved {
		if err := writeProjectContext(ctx, &b, manifest, rp, composer, maxDepth, maxEntries, maxKeyBytes, areasByProject[rp.ID]); err != nil {
			return nil, fmt.Errorf("collect context for @%s: %w", rp.ID, err)
		}
	}

	// Section 4: # MAPA DE IMPACTO
	if impact != nil {
		md := impact.Markdown()
		b.WriteString(md + "\n")
		timedOut := false
		for _, p := range impact.Projects {
			timedOut = timedOut || p.TimedOut
		}
		manifest.add("01-impact.md", "", "impact", md, "deterministic impact map (git grep / git log)", "high", timedOut)
	}

	rendered := b.String()
	manifest.finalize(rendered)

	return &Result{
		RunID:           req.RunID,
		Projects:        mentions,
		ContextMarkdown: rendered,
		Manifest:        manifest,
		Impact:          impact,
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
	manifest *ContextManifest,
	rp resolvedProject,
	composer *skills.Composer,
	maxDepth int,
	maxEntries int,
	maxKeyBytes int,
	areas []AreaMatch,
) error {
	fmt.Fprintf(b, "## `@%s`", rp.ID)
	if rp.Config.DisplayName != "" {
		fmt.Fprintf(b, " — %s", rp.Config.DisplayName)
	}
	b.WriteString("\n\n")

	branch, statusShort := collectGitInfo(ctx, rp.ExpandedPath)
	fmt.Fprintf(b, "- **Path:** `%s`\n", rp.ExpandedPath)
	fmt.Fprintf(b, "- **Stack:** `%s`\n", rp.Config.Stack)
	if rp.Config.IsLegacy() {
		b.WriteString("- **Maturity:** `legacy` _(política legado obrigatória)_\n")
	}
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
		b.WriteString(capStatusLines(statusShort, maxGitStatusLines))
	}
	b.WriteString("```\n\n")

	// Progressive disclosure: load .bitrail/{context,rules,decisions}.md and .bitrail/specs/INDEX.md ONLY.
	// Never load body of past specs in .bitrail/specs/<run_id>.md.
	bitrailFiles := []string{
		".bitrail/context.md",
		".bitrail/rules.md",
		".bitrail/decisions.md",
		".bitrail/specs/INDEX.md",
	}
	hasBitRail := false
	for _, rel := range bitrailFiles {
		full := filepath.Join(rp.ExpandedPath, filepath.FromSlash(rel))
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if !hasBitRail {
			b.WriteString("### Memória Arquitetural (`.bitrail/`)\n\n")
			hasBitRail = true
		}
		fmt.Fprintf(b, "#### `%s`\n%s\n\n", rel, strings.TrimSpace(string(data)))
		manifest.add(rel, rp.ID, "memory", string(data), "living architectural memory", "high", false)
	}

	// Per-area memory (M24): only areas whose globs match the demand's impact seeds.
	if len(areas) > 0 {
		b.WriteString("### Memória por Área (`.bitrail/areas/`)\n\n")
		for _, m := range areas {
			fmt.Fprintf(b, "#### `%s` _(casou `%s` via `%s`)_\n%s\n\n", m.Area.RelPath, m.MatchedFile, m.Glob, m.Area.Body)
			manifest.add(m.Area.RelPath, rp.ID, "memory", m.Area.Body, "area memory matched by "+m.MatchedFile, "high", false)
		}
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
					manifest.add(e.RelPath, rp.ID, "skill", e.Content, "project skill", "high", false)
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
			manifest.add(rel, rp.ID, "key_file", content, "configured key_file", "medium", truncated)
		}
	}

	// Lean directory tree (max depth 4, respecting ignore_globs).
	treeLines, truncatedTree, err := buildLeanTree(ctx, rp.ExpandedPath, rp.Config.IgnoreGlobs, maxDepth, maxEntries)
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
	manifest.add("git-ls-files-tree", rp.ID, "tree", strings.Join(treeLines, "\n"), "lean directory tree", "low", truncatedTree)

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
