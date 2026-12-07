package preflight

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/gitops"
)

// DefaultMaxAreasPerRun caps how many .bitrail/areas/*.md files one demand loads (M24).
const DefaultMaxAreasPerRun = 3

// Area is one per-area memory file (.bitrail/areas/<name>.md).
type Area struct {
	Name    string
	RelPath string
	Paths   []string // globs from the frontmatter
	Body    string   // content after the frontmatter
}

// AreaMatch is an area selected for a demand and the file that triggered it.
type AreaMatch struct {
	Area        Area
	MatchedFile string
	Glob        string
}

type areaFrontmatter struct {
	Paths []string `yaml:"paths"`
}

// ParseArea splits an area file into its `paths:` globs and Markdown body. A file without
// frontmatter has no globs (it never auto-loads).
func ParseArea(content string) ([]string, string, error) {
	text := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return nil, strings.TrimSpace(text), nil
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return nil, "", fmt.Errorf("unterminated frontmatter")
	}
	var fm areaFrontmatter
	if err := yaml.Unmarshal([]byte(rest[:end]), &fm); err != nil {
		return nil, "", fmt.Errorf("frontmatter: %w", err)
	}
	body := rest[end+len("\n---"):]
	body = strings.TrimPrefix(body, "\n")
	var globs []string
	for _, g := range fm.Paths {
		if g = strings.TrimSpace(g); g != "" {
			globs = append(globs, g)
		}
	}
	return globs, strings.TrimSpace(body), nil
}

// RenderArea builds an area file from its globs and body (frontmatter first).
func RenderArea(globs []string, body string) string {
	var b strings.Builder
	b.WriteString("---\npaths:\n")
	for _, g := range globs {
		fmt.Fprintf(&b, "  - %q\n", strings.TrimSpace(g))
	}
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(body))
	b.WriteByte('\n')
	return b.String()
}

// LoadAreas reads every valid .bitrail/areas/*.md of repoDir sorted by name. Malformed files
// are skipped and reported in the second return value (never fatal).
func LoadAreas(repoDir string) ([]Area, []string) {
	dir := filepath.Join(repoDir, filepath.FromSlash(contracts.AreasDir))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	var areas []Area
	var warnings []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		rel := contracts.AreasDir + "/" + e.Name()
		if !contracts.IsAreaFile(rel) {
			warnings = append(warnings, fmt.Sprintf("%s: invalid area name (use [a-z0-9-])", rel))
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", rel, err))
			continue
		}
		globs, body, err := ParseArea(string(data))
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", rel, err))
			continue
		}
		areas = append(areas, Area{Name: contracts.AreaName(rel), RelPath: rel, Paths: globs, Body: body})
	}
	sort.Slice(areas, func(i, j int) bool { return areas[i].Name < areas[j].Name })
	return areas, warnings
}

// MatchAreas selects the areas whose globs match any of files, in the order of files (the
// most relevant seeds first), at most max (<= 0 = DefaultMaxAreasPerRun).
func MatchAreas(areas []Area, files []string, max int) []AreaMatch {
	if max <= 0 {
		max = DefaultMaxAreasPerRun
	}
	var out []AreaMatch
	taken := make(map[string]bool)
	for _, f := range files {
		for _, a := range areas {
			if taken[a.Name] || len(a.Paths) == 0 {
				continue
			}
			if g := gitops.MatchGlob(f, a.Paths); g != "" {
				out = append(out, AreaMatch{Area: a, MatchedFile: f, Glob: g})
				taken[a.Name] = true
				if len(out) == max {
					return out
				}
			}
		}
	}
	return out
}

// AreasForFiles loads repoDir's areas and returns the names of those matching files (used
// deterministically by Consolidate to target landmines; never more than max).
func AreasForFiles(repoDir string, files []string, max int) []string {
	areas, _ := LoadAreas(repoDir)
	var names []string
	for _, m := range MatchAreas(areas, files, max) {
		names = append(names, m.Area.Name)
	}
	return names
}

// FilesMatching lists tracked files of repoDir matching any of globs (at most max, sorted).
func FilesMatching(ctx context.Context, repoDir string, globs []string, max int) ([]string, error) {
	files, err := lsFiles(ctx, repoDir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range files {
		if gitops.MatchGlob(f, globs) != "" {
			out = append(out, f)
			if max > 0 && len(out) == max {
				break
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// ImpactOptionsFromConfig maps guardrails.impact to ImpactOptions (nil = disabled). homeDir,
// when set, hosts the per-HEAD cache under <home>/cache/impact.
func ImpactOptionsFromConfig(ic config.ImpactConfig, homeDir string) *ImpactOptions {
	if ic.Disabled {
		return nil
	}
	opts := &ImpactOptions{HistoryCommits: ic.HistoryCommits}
	if ic.TimeoutMS > 0 {
		opts.Timeout = time.Duration(ic.TimeoutMS) * time.Millisecond
	}
	if homeDir != "" {
		opts.CacheDir = filepath.Join(homeDir, "cache", "impact")
	}
	return opts
}
