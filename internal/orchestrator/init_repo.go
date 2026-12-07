package orchestrator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/preflight"
	"bitrail/internal/skills"
	"bitrail/internal/store"
)

// InitRepoOptions configures `bitrail init-repo <project>`.
type InitRepoOptions struct {
	ProjectID string
	Force     bool
	OnEvent   func(agents.StreamEvent)
}

// InitRepoResult reports files written or skipped in the target repository.
type InitRepoResult struct {
	ProjectID string
	RepoPath  string
	Created   []string
	Skipped   []string
}

// InitRepo runs the Orchestrator in strict read-only mode to map an existing repository
// and atomically write its baseline AGENTS.md and .bitrail/ living memory files.
func InitRepo(ctx context.Context, deps Dependencies, opts InitRepoOptions) (*InitRepoResult, error) {
	if deps.Config == nil || deps.ProjectsFile == nil || deps.Runner == nil {
		return nil, fmt.Errorf("config, projects file, and runner are required")
	}

	projID := strings.TrimPrefix(strings.TrimSpace(opts.ProjectID), "@")
	if projID == "" {
		return nil, fmt.Errorf("project id is required")
	}
	projCfg, ok := deps.ProjectsFile.Projects[projID]
	if !ok {
		return nil, fmt.Errorf("project @%s not found in projects.yaml", projID)
	}
	repoPath, err := config.ExpandPath(projCfg.Path)
	if err != nil {
		return nil, fmt.Errorf("expand path for @%s: %w", projID, err)
	}

	skillsDir := deps.SkillsDir
	if skillsDir == "" && deps.HomeDir != "" {
		skillsDir = filepath.Join(deps.HomeDir, "skills")
	}

	// Reuse deterministic preflight to gather factual repo tree, git status, and key files (0 tokens).
	pfRes, err := preflight.Run(ctx, preflight.Request{
		RunID:        "init-repo-" + projID,
		Timestamp:    time.Now().UTC(),
		Prompt:       fmt.Sprintf("@%s bootstrap .bitrail/ architectural memory", projID),
		ProjectsFile: deps.ProjectsFile,
		SkillsDir:    skillsDir,
	})
	if err != nil {
		return nil, fmt.Errorf("preflight for init-repo @%s: %w", projID, err)
	}

	composer := skills.New(skillsDir)
	composed, err := composer.Compose(skills.ComposeOptions{
		Stacks:     nonEmptySlice(projCfg.Stack),
		ProjectIDs: []string{projID},
		Phase:      "init-repo",
	})
	if err != nil {
		return nil, fmt.Errorf("compose init-repo skills: %w", err)
	}

	prompt := fmt.Sprintf(
		"%s\n\n---\n\n# REPOSITORY CONTEXT (`@%s`)\n\n%s\n\n"+
			"Return ONLY valid JSON wrapped in %s...%s with schema:\n"+
			"{\"schema_version\": 1, \"project\": %q, \"files\": {\"AGENTS.md\": \"...\", \".bitrail/context.md\": \"...\", \".bitrail/rules.md\": \"...\", \".bitrail/decisions.md\": \"...\", \".bitrail/specs/INDEX.md\": \"...\"}}\n",
		composed.Render(),
		projID,
		pfRes.ContextMarkdown,
		contracts.JSONStartMarker,
		contracts.JSONEndMarker,
		projID,
	)

	timeout := 240 * time.Second
	if secs, ok := deps.Config.Guardrails.PhaseTimeoutSeconds["init_repo"]; ok && secs > 0 {
		timeout = time.Duration(secs) * time.Second
	}

	report, _, err := agents.RunJSON(
		ctx,
		deps.Runner,
		agents.Request{
			Prompt:    prompt,
			Role:      agents.RoleOrchestrator,
			Mode:      agents.ModeReadOnly,
			Ephemeral: true,
			WorkDir:   repoPath,
			AddDirs:   []string{repoPath},
			Timeout:   timeout,
		},
		func(r *contracts.InitRepoReport) error { return r.Validate() },
		agents.JSONRunOptions{
			MaxRepairRetries: deps.Config.Guardrails.MaxJSONRepairRetries,
			OnEvent:          opts.OnEvent,
			SchemaHint:       composed.PhaseSchemaHint(),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("init-repo agent failed: %w", err)
	}

	paths := make([]string, 0, len(report.Files))
	for p := range report.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	res := &InitRepoResult{
		ProjectID: projID,
		RepoPath:  repoPath,
	}

	for _, rawRel := range paths {
		clean := filepath.ToSlash(filepath.Clean(rawRel))
		dest := filepath.Join(repoPath, filepath.FromSlash(clean))
		if !opts.Force {
			if _, statErr := os.Stat(dest); statErr == nil {
				res.Skipped = append(res.Skipped, clean)
				continue
			}
		}
		content := strings.TrimRight(report.Files[rawRel], "\n") + "\n"
		if err := store.WriteFileAtomic(dest, []byte(content), 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", dest, err)
		}
		res.Created = append(res.Created, clean)
	}

	return res, nil
}
