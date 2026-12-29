package repo

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	CurrentSchemaVersion = 1
	ConfigRelPath        = ".bitrail/config.yaml"
	LegacyManifestPath   = ".bitrail/project.yaml"
)

// RepoConfig mirrors Section 4 of BITRAIL_EVOLUTION_SPEC.md (.bitrail/config.yaml).
type RepoConfig struct {
	SchemaVersion int           `yaml:"schema_version" json:"schema_version"`
	Project       ProjectMeta   `yaml:"project" json:"project"`
	Memory        MemoryConfig  `yaml:"memory" json:"memory"`
	Gates         GatesConfig   `yaml:"gates" json:"gates"`
	Routing       RoutingConfig `yaml:"routing" json:"routing"`
	// Worktree holds optional repo-specific extras (e.g. gitignored symlinks/junctions, scope_exempt noise).
	Worktree WorktreeConfig `yaml:"worktree,omitempty" json:"worktree,omitempty"`
}

type ProjectMeta struct {
	Name          string   `yaml:"name" json:"name"`
	Stack         []string `yaml:"stack" json:"stack"`
	Legacy        bool     `yaml:"legacy" json:"legacy"`
	CriticalPaths []string `yaml:"critical_paths,omitempty" json:"critical_paths,omitempty"`
	DefaultBranch string   `yaml:"default_branch,omitempty" json:"default_branch,omitempty"`
}

type MemoryConfig struct {
	GuidelinesFile  string `yaml:"guidelines_file" json:"guidelines_file"`
	IndexDir        string `yaml:"index_dir" json:"index_dir"`
	AutoSyncOnFinish bool  `yaml:"auto_sync_on_finish" json:"auto_sync_on_finish"`
}

type GatesConfig struct {
	MaxRetries int           `yaml:"max_retries" json:"max_retries"`
	Commands   []GateCommand `yaml:"commands,omitempty" json:"commands,omitempty"`
}

type GateCommand struct {
	Name string `yaml:"name" json:"name"`
	Cmd  string `yaml:"cmd" json:"cmd"`
}

type RoutingConfig struct {
	DefaultLane string            `yaml:"default_lane" json:"default_lane"` // auto | inspect | fast | plan
	BlindCritic BlindCriticConfig `yaml:"blind_critic" json:"blind_critic"`
	Models      RoleModelMap      `yaml:"models,omitempty" json:"models,omitempty"`
}

type BlindCriticConfig struct {
	Mode               string `yaml:"mode" json:"mode"` // auto | always | off
	DiffLinesThreshold int    `yaml:"diff_lines_threshold" json:"diff_lines_threshold"`
}

// RoleModelMap maps the 5 logical Control Plane roles to tier/model overrides.
type RoleModelMap struct {
	Triage    string `yaml:"triage,omitempty" json:"triage,omitempty"`
	Architect string `yaml:"architect,omitempty" json:"architect,omitempty"`
	Executor  string `yaml:"executor,omitempty" json:"executor,omitempty"`
	Critic    string `yaml:"critic,omitempty" json:"critic,omitempty"`
	Librarian string `yaml:"librarian,omitempty" json:"librarian,omitempty"`
}

type WorktreeConfig struct {
	Links       map[string]string `yaml:"links,omitempty" json:"links,omitempty"`
	Dirs        []string          `yaml:"dirs,omitempty" json:"dirs,omitempty"`
	ScopeExempt []string          `yaml:"scope_exempt,omitempty" json:"scope_exempt,omitempty"`
}

// DefaultConfig returns a sensible v1 RepoConfig baseline for a detected project.
func DefaultConfig(name string, stacks []string) *RepoConfig {
	return &RepoConfig{
		SchemaVersion: CurrentSchemaVersion,
		Project: ProjectMeta{
			Name:   name,
			Stack:  stacks,
			Legacy: false,
		},
		Memory: MemoryConfig{
			GuidelinesFile:   "AGENTS.md",
			IndexDir:         ".bitrail/memory",
			AutoSyncOnFinish: true,
		},
		Gates: GatesConfig{
			MaxRetries: 2,
		},
		Routing: RoutingConfig{
			DefaultLane: "auto",
			BlindCritic: BlindCriticConfig{
				Mode:               "auto",
				DiffLinesThreshold: 250,
			},
			Models: RoleModelMap{
				Triage:    "fast",
				Architect: "strong",
				Executor:  "balanced",
				Critic:    "strong",
				Librarian: "fast",
			},
		},
	}
}

// ApplyDefaults fills omitted optional fields without clobbering explicit user configuration.
func (c *RepoConfig) ApplyDefaults(repoName string) {
	if c.SchemaVersion == 0 {
		c.SchemaVersion = CurrentSchemaVersion
	}
	if strings.TrimSpace(c.Project.Name) == "" {
		c.Project.Name = repoName
	}
	if strings.TrimSpace(c.Memory.GuidelinesFile) == "" {
		c.Memory.GuidelinesFile = "AGENTS.md"
	}
	if strings.TrimSpace(c.Memory.IndexDir) == "" {
		c.Memory.IndexDir = ".bitrail/memory"
	}
	if c.Gates.MaxRetries <= 0 {
		c.Gates.MaxRetries = 2
	}
	if strings.TrimSpace(c.Routing.DefaultLane) == "" {
		c.Routing.DefaultLane = "auto"
	}
	if strings.TrimSpace(c.Routing.BlindCritic.Mode) == "" {
		c.Routing.BlindCritic.Mode = "auto"
	}
	if c.Routing.BlindCritic.DiffLinesThreshold <= 0 {
		c.Routing.BlindCritic.DiffLinesThreshold = 250
	}
}

// Validate checks schema_version and enum invariants.
func (c *RepoConfig) Validate() error {
	if c == nil {
		return fmt.Errorf("repo config is nil")
	}
	if c.SchemaVersion != CurrentSchemaVersion {
		return fmt.Errorf("unsupported schema_version %d (expected %d)", c.SchemaVersion, CurrentSchemaVersion)
	}
	switch strings.ToLower(strings.TrimSpace(c.Routing.DefaultLane)) {
	case "", "auto", "inspect", "fast", "plan":
	default:
		return fmt.Errorf("invalid routing.default_lane %q", c.Routing.DefaultLane)
	}
	switch strings.ToLower(strings.TrimSpace(c.Routing.BlindCritic.Mode)) {
	case "", "auto", "always", "off":
	default:
		return fmt.Errorf("invalid routing.blind_critic.mode %q", c.Routing.BlindCritic.Mode)
	}
	return nil
}

// legacyV1Manifest allows transparent read fallback from BitRail v1's .bitrail/project.yaml.
type legacyV1Manifest struct {
	SchemaVersion int               `yaml:"schema_version"`
	DisplayName   string            `yaml:"display_name"`
	Stack         string            `yaml:"stack"`
	DefaultBranch string            `yaml:"default_branch"`
	Maturity      string            `yaml:"maturity"`
	Checks        map[string]string `yaml:"checks"`
	ScopeExempt   []string          `yaml:"scope_exempt"`
	WorktreeLinks map[string]string `yaml:"worktree_links"`
	WorktreeDirs  []string          `yaml:"worktree_dirs"`
	HighRiskGlobs []string          `yaml:"high_risk_globs"`
}

// LoadRepoConfig loads <repoDir>/.bitrail/config.yaml.
// If absent, it falls back cleanly to v1's .bitrail/project.yaml (migrated in-memory) and sets fromLegacy=true.
// Returns (nil, false, nil) if neither exists.
func LoadRepoConfig(repoDir string) (cfg *RepoConfig, fromLegacy bool, err error) {
	cfgPath := filepath.Join(repoDir, filepath.FromSlash(ConfigRelPath))
	if data, rerr := os.ReadFile(cfgPath); rerr == nil {
		var parsed RepoConfig
		if err := yaml.Unmarshal(data, &parsed); err != nil {
			return nil, false, fmt.Errorf("parse %s: %w", cfgPath, err)
		}
		if err := parsed.Validate(); err != nil {
			return nil, false, fmt.Errorf("validate %s: %w", cfgPath, err)
		}
		parsed.ApplyDefaults(filepath.Base(repoDir))
		return &parsed, false, nil
	} else if !os.IsNotExist(rerr) {
		return nil, false, fmt.Errorf("read %s: %w", cfgPath, rerr)
	}

	legacyPath := filepath.Join(repoDir, filepath.FromSlash(LegacyManifestPath))
	if data, rerr := os.ReadFile(legacyPath); rerr == nil {
		var leg legacyV1Manifest
		if err := yaml.Unmarshal(data, &leg); err != nil {
			return nil, true, fmt.Errorf("parse legacy %s: %w", legacyPath, err)
		}
		stacks := []string{}
		if s := strings.TrimSpace(leg.Stack); s != "" {
			stacks = append(stacks, s)
		}
		migrated := DefaultConfig(firstNonEmpty(leg.DisplayName, filepath.Base(repoDir)), stacks)
		migrated.Project.Legacy = strings.EqualFold(strings.TrimSpace(leg.Maturity), "legacy")
		migrated.Project.DefaultBranch = leg.DefaultBranch
		migrated.Project.CriticalPaths = leg.HighRiskGlobs
		migrated.Worktree = WorktreeConfig{
			Links:       leg.WorktreeLinks,
			Dirs:        leg.WorktreeDirs,
			ScopeExempt: leg.ScopeExempt,
		}
		for name, cmd := range leg.Checks {
			if strings.TrimSpace(cmd) != "" {
				migrated.Gates.Commands = append(migrated.Gates.Commands, GateCommand{Name: name, Cmd: cmd})
			}
		}
		migrated.ApplyDefaults(filepath.Base(repoDir))
		return migrated, true, nil
	}
	return nil, false, nil
}

// SaveRepoConfig atomically writes <repoDir>/.bitrail/config.yaml.
func SaveRepoConfig(repoDir string, cfg *RepoConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal repo config: %w", err)
	}
	dst := filepath.Join(repoDir, filepath.FromSlash(ConfigRelPath))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
