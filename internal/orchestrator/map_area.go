package orchestrator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/preflight"
	"bitrail/internal/skills"
	"bitrail/internal/store"
	"bitrail/templates"
)

const mapAreaMaxFiles = 200

// MapAreaOptions configures `bitrail map @project <area>` (M24).
type MapAreaOptions struct {
	ProjectID string
	Area      string
	// Paths are the area globs; empty lets the agent propose them (Hint required then).
	Paths []string
	// Hint describes the area in the operator's words (e.g. "fechamento de pedidos").
	Hint    string
	Force   bool
	OnEvent func(agents.StreamEvent)
}

// MapAreaResult reports the written (or skipped) area file.
type MapAreaResult struct {
	ProjectID string
	File      string
	Paths     []string
	Lines     int
	Skipped   bool
}

// MapArea runs ONE read-only call that documents an area of a repository into
// .bitrail/areas/<area>.md (same atomic write mechanism as init-repo). Existing areas are only
// rewritten with Force; the agent receives the current version to preserve valid landmines.
func MapArea(ctx context.Context, deps Dependencies, opts MapAreaOptions) (*MapAreaResult, error) {
	if deps.Config == nil || deps.ProjectsFile == nil || deps.Runner == nil {
		return nil, fmt.Errorf("config, projects file, and runner are required")
	}
	projID := strings.TrimPrefix(strings.TrimSpace(opts.ProjectID), "@")
	area := strings.TrimSpace(opts.Area)
	rel := contracts.AreaFile(area)
	if !contracts.IsAreaFile(rel) {
		return nil, fmt.Errorf("invalid area name %q (use lowercase letters, digits and '-')", area)
	}
	if len(opts.Paths) == 0 && strings.TrimSpace(opts.Hint) == "" {
		return nil, fmt.Errorf("give --paths globs or a --hint describing the area")
	}
	projCfg, ok := deps.ProjectsFile.Projects[projID]
	if !ok {
		return nil, fmt.Errorf("project @%s not found in projects.yaml", projID)
	}
	repoPath, err := config.ExpandPath(projCfg.Path)
	if err != nil {
		return nil, fmt.Errorf("expand path for @%s: %w", projID, err)
	}
	dest := filepath.Join(repoPath, filepath.FromSlash(rel))
	existing, _ := os.ReadFile(dest)
	if len(existing) > 0 && !opts.Force {
		return &MapAreaResult{ProjectID: projID, File: rel, Skipped: true}, nil
	}

	var areaFiles []string
	var impactMD string
	if len(opts.Paths) > 0 {
		areaFiles, err = preflight.FilesMatching(ctx, repoPath, opts.Paths, mapAreaMaxFiles)
		if err != nil {
			return nil, fmt.Errorf("list area files: %w", err)
		}
		if len(areaFiles) == 0 {
			return nil, fmt.Errorf("no tracked file of @%s matches %v", projID, opts.Paths)
		}
	}
	impOpts := preflight.ImpactOptions{HistoryCommits: deps.Config.Guardrails.Impact.HistoryCommits}
	if deps.HomeDir != "" {
		impOpts.CacheDir = filepath.Join(deps.HomeDir, "cache", "impact")
	}
	seeds := areaFiles
	if len(seeds) > 20 {
		seeds = seeds[:20]
	}
	pi := preflight.ComputeImpact(ctx, preflight.ImpactInput{Project: projID, RepoDir: repoPath, Stack: projCfg.Stack, Prompt: opts.Hint, ExplicitSeeds: seeds}, impOpts)
	impactMD = (&preflight.ImpactReport{SchemaVersion: 1, Projects: []preflight.ProjectImpact{pi}}).Markdown()

	skillsDir := deps.SkillsDir
	if skillsDir == "" && deps.HomeDir != "" {
		skillsDir = filepath.Join(deps.HomeDir, "skills")
	}
	composed, err := skills.New(skillsDir).Compose(skills.ComposeOptions{
		Stacks:     nonEmptySlice(projCfg.Stack),
		ProjectIDs: []string{projID},
		Phase:      "map-area",
	})
	skillMD := composed.Render()
	if err != nil {
		// Homes initialized before M24 lack phases/map-area.md: use the embedded skill.
		raw, rerr := templates.FS.ReadFile("skills/phases/map-area.md")
		if rerr != nil {
			return nil, fmt.Errorf("compose map-area skills: %w", err)
		}
		skillMD = string(raw)
	}

	prompt := buildMapAreaPrompt(skillMD, projID, area, opts, areaFiles, impactMD, string(existing))
	timeout := 240 * time.Second
	if secs, ok := deps.Config.Guardrails.PhaseTimeoutSeconds["init_repo"]; ok && secs > 0 {
		timeout = time.Duration(secs) * time.Second
	}
	report, _, err := agents.RunJSON(
		ctx,
		deps.Runner,
		agents.Request{
			Prompt:     prompt,
			Role:       agents.RoleOrchestrator,
			Mode:       agents.ModeReadOnly,
			WorkDir:    repoPath,
			AddDirs:    []string{repoPath},
			Timeout:    timeout,
			Ephemeral:  true,
			JSONSchema: nativeSchemaFor(deps.Config, contracts.AreaMapJSONSchema),
		},
		func(r *contracts.AreaMapReport) error {
			if len(opts.Paths) > 0 {
				r.Paths = opts.Paths // operator globs always win
			}
			r.Project, r.Area = projID, area
			return r.Validate()
		},
		agents.JSONRunOptions{MaxRepairRetries: deps.Config.Guardrails.MaxJSONRepairRetries, OnEvent: opts.OnEvent},
	)
	if err != nil {
		return nil, fmt.Errorf("map-area agent failed: %w", err)
	}
	content := preflight.RenderArea(report.Paths, report.Content)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return nil, err
	}
	if err := store.WriteFileAtomic(dest, []byte(content), 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", dest, err)
	}
	return &MapAreaResult{ProjectID: projID, File: rel, Paths: report.Paths, Lines: CountLines(content)}, nil
}

func nativeSchemaFor(cfg *config.Config, schema string) string {
	if cfg == nil || !cfg.Guardrails.UseNativeJSONSchema {
		return ""
	}
	return schema
}

func buildMapAreaPrompt(skillMD, projID, area string, opts MapAreaOptions, files []string, impactMD, existing string) string {
	var b strings.Builder
	b.WriteString(skillMD)
	fmt.Fprintf(&b, "\n\n---\n\n# ÁREA `%s` de `@%s`\n", area, projID)
	if h := strings.TrimSpace(opts.Hint); h != "" {
		fmt.Fprintf(&b, "- **Descrição do operador:** %s\n", h)
	}
	if len(opts.Paths) > 0 {
		fmt.Fprintf(&b, "- **Globs (fixos):** `%s`\n", strings.Join(opts.Paths, "`, `"))
	}
	if len(files) > 0 {
		b.WriteString("\n## Arquivos da área\n")
		for _, f := range files {
			fmt.Fprintf(&b, "- `%s`\n", f)
		}
		if len(files) == mapAreaMaxFiles {
			b.WriteString("- … (truncado)\n")
		}
	}
	b.WriteString("\n---\n\n")
	b.WriteString(impactMD)
	if e := strings.TrimSpace(existing); e != "" {
		b.WriteString("\n---\n\n# VERSÃO ATUAL DA ÁREA (preserve armadilhas válidas)\n\n")
		b.WriteString(e)
		b.WriteByte('\n')
	}
	return b.String()
}
