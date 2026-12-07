package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// RepoManifestRelPath is the versionable project manifest path inside a repository.
const RepoManifestRelPath = ".bitrail/project.yaml"

// RepoManifest represents <repo>/.bitrail/project.yaml, providing repository-authoritative
// defaults for shareable ProjectConfig fields (never machine-local Path).
type RepoManifest struct {
	SchemaVersion          int               `yaml:"schema_version"`
	DisplayName            string            `yaml:"display_name,omitempty"`
	Stack                  string            `yaml:"stack,omitempty"`
	DefaultBranch          string            `yaml:"default_branch,omitempty"`
	Maturity               string            `yaml:"maturity,omitempty"`
	PRProvider             string            `yaml:"pr_provider,omitempty"`
	CharacterizationPolicy string            `yaml:"characterization_policy,omitempty"`
	RelatedProjects        []string          `yaml:"related_projects,omitempty"`
	Target                 ProjectTarget     `yaml:"target,omitempty"`
	Skills                 []string          `yaml:"skills,omitempty"`
	KeyFiles               []string          `yaml:"key_files,omitempty"`
	IgnoreGlobs            []string          `yaml:"ignore_globs,omitempty"`
	Checks                 map[string]string `yaml:"checks,omitempty"`
	ScopeExempt            []string          `yaml:"scope_exempt,omitempty"`
	WorktreeLinks          map[string]string `yaml:"worktree_links,omitempty"`
	WorktreeDirs           []string          `yaml:"worktree_dirs,omitempty"`
	AllowedCommands        []string          `yaml:"allowed_commands,omitempty"`
	HighRiskGlobs          []string          `yaml:"high_risk_globs,omitempty"`
}

// LoadRepoManifest reads and validates <repoDir>/.bitrail/project.yaml.
// It returns (nil, nil) when the file does not exist.
func LoadRepoManifest(repoDir string) (*RepoManifest, error) {
	if strings.TrimSpace(repoDir) == "" {
		return nil, nil
	}
	path := filepath.Join(repoDir, filepath.FromSlash(RepoManifestRelPath))
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read repo manifest %s: %w", path, err)
	}
	var m RepoManifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse repo manifest %s: %w", path, err)
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("invalid repo manifest %s: %w", path, err)
	}
	return &m, nil
}

// Validate checks RepoManifest schema_version and field invariants.
func (m *RepoManifest) Validate() error {
	if m == nil {
		return fmt.Errorf("repo manifest is nil")
	}
	if m.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", m.SchemaVersion)
	}
	if err := validateMaturity(m.Maturity); err != nil {
		return err
	}
	if err := validatePRProvider(m.PRProvider); err != nil {
		return err
	}
	if err := validateCharacterizationPolicy(m.CharacterizationPolicy); err != nil {
		return err
	}
	return validateWorktreeRelativePaths(m.WorktreeLinks, m.WorktreeDirs)
}

func (m *RepoManifest) toProjectConfig() ProjectConfig {
	if m == nil {
		return ProjectConfig{}
	}
	return ProjectConfig{
		DisplayName:            m.DisplayName,
		Maturity:               m.Maturity,
		PRProvider:             m.PRProvider,
		CharacterizationPolicy: m.CharacterizationPolicy,
		Stack:                  m.Stack,
		DefaultBranch:          m.DefaultBranch,
		RelatedProjects:        cloneStringSlice(m.RelatedProjects),
		Target:                 m.Target,
		Skills:                 cloneStringSlice(m.Skills),
		KeyFiles:               cloneStringSlice(m.KeyFiles),
		IgnoreGlobs:            cloneStringSlice(m.IgnoreGlobs),
		Checks:                 cloneStringMap(m.Checks),
		ScopeExempt:            cloneStringSlice(m.ScopeExempt),
		WorktreeLinks:          cloneStringMap(m.WorktreeLinks),
		WorktreeDirs:           cloneStringSlice(m.WorktreeDirs),
		AllowedCommands:        cloneStringSlice(m.AllowedCommands),
		HighRiskGlobs:          cloneStringSlice(m.HighRiskGlobs),
	}
}

// MergeProjectWithManifest merges repository-authoritative defaults from manifest with
// local overrides in local (~/.bitrail/projects.yaml). Non-empty fields in local override
// manifest; map fields merge keys with local winning on collision; Path always comes from local.
func MergeProjectWithManifest(local ProjectConfig, manifest *RepoManifest) ProjectConfig {
	if manifest == nil {
		return local
	}
	out := mergeProjectConfigs(manifest.toProjectConfig(), local)
	out.Path = local.Path
	return out
}

func mergeProjectConfigs(base, override ProjectConfig) ProjectConfig {
	return ProjectConfig{
		DisplayName:            pickNonEmpty(override.DisplayName, base.DisplayName),
		Maturity:               pickNonEmpty(override.Maturity, base.Maturity),
		PRProvider:             pickNonEmpty(override.PRProvider, base.PRProvider),
		CharacterizationPolicy: pickNonEmpty(override.CharacterizationPolicy, base.CharacterizationPolicy),
		Path:                   pickNonEmpty(override.Path, base.Path),
		Stack:                  pickNonEmpty(override.Stack, base.Stack),
		DefaultBranch:          pickNonEmpty(override.DefaultBranch, base.DefaultBranch),
		RelatedProjects:        pickStringSlice(override.RelatedProjects, base.RelatedProjects),
		Target: ProjectTarget{
			Runtime: pickNonEmpty(override.Target.Runtime, base.Target.Runtime),
			Budgets: pickNonEmpty(override.Target.Budgets, base.Target.Budgets),
		},
		Skills:          pickStringSlice(override.Skills, base.Skills),
		KeyFiles:        pickStringSlice(override.KeyFiles, base.KeyFiles),
		IgnoreGlobs:     pickStringSlice(override.IgnoreGlobs, base.IgnoreGlobs),
		Checks:          mergeStringMaps(base.Checks, override.Checks),
		ScopeExempt:     pickStringSlice(override.ScopeExempt, base.ScopeExempt),
		WorktreeLinks:   mergeStringMaps(base.WorktreeLinks, override.WorktreeLinks),
		WorktreeDirs:    pickStringSlice(override.WorktreeDirs, base.WorktreeDirs),
		AllowedCommands: pickStringSlice(override.AllowedCommands, base.AllowedCommands),
		HighRiskGlobs:   pickStringSlice(override.HighRiskGlobs, base.HighRiskGlobs),
	}
}

func pickNonEmpty(primary, fallback string) string {
	if strings.TrimSpace(primary) != "" {
		return primary
	}
	return fallback
}

func pickStringSlice(primary, fallback []string) []string {
	if len(primary) > 0 {
		return cloneStringSlice(primary)
	}
	return cloneStringSlice(fallback)
}

func mergeStringMaps(base, override map[string]string) map[string]string {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		out[k] = v
	}
	return out
}

func cloneStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
