package config

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"koda/internal/store"
	"koda/templates"
)

// Config represents ~/.koda/config.yaml.
type Config struct {
	SchemaVersion int                    `yaml:"schema_version"`
	ActiveAgent   string                 `yaml:"active_agent"`
	PhaseRouting  map[string]string      `yaml:"phase_routing"`
	Guardrails    GuardrailsConfig       `yaml:"guardrails"`
	MemoryBudgets MemoryBudgetsConfig    `yaml:"memory_budgets"`
	Delivery      DeliveryConfig         `yaml:"delivery"`
	Agents        map[string]AgentConfig `yaml:"agents"`
}

// GuardrailsConfig defines execution safety limits and timeouts.
type GuardrailsConfig struct {
	UseGitWorktree        bool           `yaml:"use_git_worktree"`
	WorktreeBaseDir       string         `yaml:"worktree_base_dir"`
	MaxFixPasses          int            `yaml:"max_fix_passes"`
	MaxJSONRepairRetries  int            `yaml:"max_json_repair_retries"`
	MaxCompactionPasses   int            `yaml:"max_compaction_passes"`
	EnforceDiffScopeGuard bool           `yaml:"enforce_diff_scope_guard"`
	PhaseTimeoutSeconds   map[string]int `yaml:"phase_timeout_seconds"`
	// CheckTimeoutSeconds bounds each Gate 1 verification command (<= 0 means default 600).
	CheckTimeoutSeconds int `yaml:"check_timeout_seconds,omitempty"`
	// DiffBudget bounds the git diff sent to Critic/Consolidate (zero fields = defaults).
	DiffBudget DiffBudgetConfig `yaml:"diff_budget,omitempty"`
	// DiffExcludeGlobs are summarized instead of diffed (nil = DefaultDiffExcludeGlobs).
	DiffExcludeGlobs []string `yaml:"diff_exclude_globs,omitempty"`
	// Gate1Parallelism bounds how many projects run their Gate 1 checks concurrently
	// (<= 0 = one per project; capped at MaxGate1Parallelism).
	Gate1Parallelism int `yaml:"gate1_parallelism,omitempty"`
}

// MaxGate1Parallelism caps concurrent per-project Gate 1 check runs.
const MaxGate1Parallelism = 4

// EffectiveGate1Parallelism returns the worker count for nProjects projects.
func (g GuardrailsConfig) EffectiveGate1Parallelism(nProjects int) int {
	n := g.Gate1Parallelism
	if n <= 0 {
		n = nProjects
	}
	if n > MaxGate1Parallelism {
		n = MaxGate1Parallelism
	}
	if n > nProjects {
		n = nProjects
	}
	if n < 1 {
		n = 1
	}
	return n
}

// DiffBudgetConfig caps the LLM-facing diff size.
type DiffBudgetConfig struct {
	MaxFileBytes  int `yaml:"max_file_bytes,omitempty"`
	MaxTotalBytes int `yaml:"max_total_bytes,omitempty"`
}

const (
	// DefaultDiffMaxFileBytes is the per-file diff cap when diff_budget.max_file_bytes <= 0.
	DefaultDiffMaxFileBytes = 16 * 1024
	// DefaultDiffMaxTotalBytes is the whole-diff cap when diff_budget.max_total_bytes <= 0.
	DefaultDiffMaxTotalBytes = 120 * 1024
)

// DefaultDiffExcludeGlobs lists generated/lock files that are summarized, never diffed.
var DefaultDiffExcludeGlobs = []string{
	"*.lock", "pubspec.lock", "go.sum", "package-lock.json",
	"*.g.dart", "*.freezed.dart", "*.mocks.dart", "*.pb.go", "*.min.*",
}

// EffectiveDiffBudget returns the per-file and total diff caps with defaults applied.
func (g GuardrailsConfig) EffectiveDiffBudget() (maxFile, maxTotal int) {
	maxFile, maxTotal = g.DiffBudget.MaxFileBytes, g.DiffBudget.MaxTotalBytes
	if maxFile <= 0 {
		maxFile = DefaultDiffMaxFileBytes
	}
	if maxTotal <= 0 {
		maxTotal = DefaultDiffMaxTotalBytes
	}
	return maxFile, maxTotal
}

// EffectiveDiffExcludeGlobs returns diff_exclude_globs, or the defaults when unset.
func (g GuardrailsConfig) EffectiveDiffExcludeGlobs() []string {
	if g.DiffExcludeGlobs == nil {
		return append([]string(nil), DefaultDiffExcludeGlobs...)
	}
	return g.DiffExcludeGlobs
}

// DefaultCheckTimeoutSeconds is applied when guardrails.check_timeout_seconds is unset or <= 0.
const DefaultCheckTimeoutSeconds = 600

// MaxCheckTimeoutSeconds is the upper bound accepted for guardrails.check_timeout_seconds.
const MaxCheckTimeoutSeconds = 24 * 60 * 60

// CheckTimeout returns the effective per-check Gate 1 timeout.
func (g GuardrailsConfig) CheckTimeout() time.Duration {
	secs := g.CheckTimeoutSeconds
	if secs <= 0 {
		secs = DefaultCheckTimeoutSeconds
	}
	return time.Duration(secs) * time.Second
}

// MemoryBudgetsConfig defines line caps for repository .koda/ files.
type MemoryBudgetsConfig struct {
	AgentsMDMaxLines    int `yaml:"agents_md_max_lines"`
	ContextMDMaxLines   int `yaml:"context_md_max_lines"`
	RulesMDMaxLines     int `yaml:"rules_md_max_lines"`
	DecisionsMDMaxLines int `yaml:"decisions_md_max_lines"`
}

// DeliveryConfig defines deterministic Git/PR delivery behavior.
type DeliveryConfig struct {
	DefaultStrategy          string `yaml:"default_strategy"`
	BranchPrefix             string `yaml:"branch_prefix"`
	SplitMemoryCommit        bool   `yaml:"split_memory_commit"`
	PRProvider               string `yaml:"pr_provider"`
	PRDraft                  bool   `yaml:"pr_draft"`
	CleanupWorktreeOnSuccess bool   `yaml:"cleanup_worktree_on_success"`
}

// AgentConfig defines CLI invocation details for a local agent.
type AgentConfig struct {
	Enabled      bool              `yaml:"enabled"`
	Binary       string            `yaml:"binary"`
	Models       AgentModelsConfig `yaml:"models"`
	HeadlessArgs []string          `yaml:"headless_args"`
	ModelFlag    string            `yaml:"model_flag"`
	AddDirFlag   string            `yaml:"add_dir_flag"`
	Modes        AgentModesConfig  `yaml:"modes"`
}

// AgentModelsConfig pairs orchestrator and executor models for an agent.
type AgentModelsConfig struct {
	Orchestrator string `yaml:"orchestrator"`
	Executor     string `yaml:"executor"`
}

// AgentModesConfig holds CLI flags for read-only vs execute permissions.
type AgentModesConfig struct {
	ReadOnly []string `yaml:"read_only"`
	Execute  []string `yaml:"execute"`
}

// ProjectsFile represents ~/.koda/projects.yaml.
type ProjectsFile struct {
	SchemaVersion int                      `yaml:"schema_version"`
	Projects      map[string]ProjectConfig `yaml:"projects"`
}

// ProjectConfig defines a registered @project target.
type ProjectConfig struct {
	DisplayName     string            `yaml:"display_name"`
	Path            string            `yaml:"path"`
	Stack           string            `yaml:"stack"`
	DefaultBranch   string            `yaml:"default_branch"`
	RelatedProjects []string          `yaml:"related_projects"`
	Target          ProjectTarget     `yaml:"target"`
	Skills          []string          `yaml:"skills"`
	KeyFiles        []string          `yaml:"key_files"`
	IgnoreGlobs     []string          `yaml:"ignore_globs"`
	Checks          map[string]string `yaml:"checks"`
}

// ProjectTarget documents runtime and budget expectations for a project.
type ProjectTarget struct {
	Runtime string `yaml:"runtime"`
	Budgets string `yaml:"budgets"`
}

// InitResult reports files created or skipped by InitHome.
type InitResult struct {
	HomeDir string
	Created []string
	Skipped []string
}

var projectIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// HomeDir returns the KODA home directory, honoring KODA_HOME if set, else ~/.koda.
func HomeDir() (string, error) {
	if env := strings.TrimSpace(os.Getenv("KODA_HOME")); env != "" {
		return ExpandPath(env)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".koda"), nil
}

// ExpandPath expands a leading ~/ to the current user's home directory.
func ExpandPath(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve user home dir: %w", err)
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}

// LoadConfig reads, unmarshals, and validates config.yaml.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return &cfg, nil
}

// SaveConfig validates and atomically writes config.yaml.
func SaveConfig(path string, cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	return store.WriteFileAtomic(path, data, 0o644)
}

// Validate checks Config invariants from the KODA spec.
func (c *Config) Validate() error {
	if c.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", c.SchemaVersion)
	}
	if strings.TrimSpace(c.ActiveAgent) == "" {
		return fmt.Errorf("active_agent is required")
	}
	if len(c.Agents) == 0 {
		return fmt.Errorf("at least one agent must be configured")
	}
	if _, ok := c.Agents[c.ActiveAgent]; !ok {
		return fmt.Errorf("active_agent %q is not defined in agents", c.ActiveAgent)
	}

	for name, ag := range c.Agents {
		if strings.TrimSpace(ag.Binary) == "" {
			return fmt.Errorf("agent %q: binary is required", name)
		}
		if strings.TrimSpace(ag.Models.Orchestrator) == "" {
			return fmt.Errorf("agent %q: models.orchestrator is required", name)
		}
		if strings.TrimSpace(ag.Models.Executor) == "" {
			return fmt.Errorf("agent %q: models.executor is required", name)
		}
	}

	for phase, role := range c.PhaseRouting {
		if role != "orchestrator" && role != "executor" {
			return fmt.Errorf("phase_routing.%s must be 'orchestrator' or 'executor', got %q", phase, role)
		}
	}

	if c.Guardrails.MaxFixPasses < 0 || c.Guardrails.MaxFixPasses > 1 {
		return fmt.Errorf("guardrails.max_fix_passes must be 0 or 1, got %d", c.Guardrails.MaxFixPasses)
	}
	if c.Guardrails.MaxJSONRepairRetries < 0 || c.Guardrails.MaxJSONRepairRetries > 2 {
		return fmt.Errorf("guardrails.max_json_repair_retries must be between 0 and 2, got %d", c.Guardrails.MaxJSONRepairRetries)
	}
	if c.Guardrails.MaxCompactionPasses < 0 || c.Guardrails.MaxCompactionPasses > 1 {
		return fmt.Errorf("guardrails.max_compaction_passes must be 0 or 1, got %d", c.Guardrails.MaxCompactionPasses)
	}
	if c.Guardrails.Gate1Parallelism > MaxGate1Parallelism {
		return fmt.Errorf("guardrails.gate1_parallelism must be <= %d, got %d", MaxGate1Parallelism, c.Guardrails.Gate1Parallelism)
	}
	if c.Guardrails.CheckTimeoutSeconds > MaxCheckTimeoutSeconds {
		return fmt.Errorf("guardrails.check_timeout_seconds must be <= %d, got %d", MaxCheckTimeoutSeconds, c.Guardrails.CheckTimeoutSeconds)
	}

	if c.MemoryBudgets.AgentsMDMaxLines <= 0 || c.MemoryBudgets.AgentsMDMaxLines > 80 {
		return fmt.Errorf("memory_budgets.agents_md_max_lines must be in 1..80, got %d", c.MemoryBudgets.AgentsMDMaxLines)
	}
	if c.MemoryBudgets.ContextMDMaxLines <= 0 || c.MemoryBudgets.ContextMDMaxLines > 200 {
		return fmt.Errorf("memory_budgets.context_md_max_lines must be in 1..200, got %d", c.MemoryBudgets.ContextMDMaxLines)
	}
	if c.MemoryBudgets.RulesMDMaxLines <= 0 || c.MemoryBudgets.RulesMDMaxLines > 150 {
		return fmt.Errorf("memory_budgets.rules_md_max_lines must be in 1..150, got %d", c.MemoryBudgets.RulesMDMaxLines)
	}
	if c.MemoryBudgets.DecisionsMDMaxLines <= 0 || c.MemoryBudgets.DecisionsMDMaxLines > 200 {
		return fmt.Errorf("memory_budgets.decisions_md_max_lines must be in 1..200, got %d", c.MemoryBudgets.DecisionsMDMaxLines)
	}

	switch c.Delivery.DefaultStrategy {
	case "commit_push_pr", "commit_push", "commit_only":
	default:
		return fmt.Errorf("delivery.default_strategy invalid: %q", c.Delivery.DefaultStrategy)
	}
	switch c.Delivery.PRProvider {
	case "gh", "none":
	default:
		return fmt.Errorf("delivery.pr_provider invalid: %q", c.Delivery.PRProvider)
	}
	return nil
}

// LoadProjects reads, unmarshals, and validates projects.yaml.
func LoadProjects(path string) (*ProjectsFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read projects %s: %w", path, err)
	}
	var pf ProjectsFile
	if err := yaml.Unmarshal(data, &pf); err != nil {
		return nil, fmt.Errorf("parse projects %s: %w", path, err)
	}
	if err := pf.Validate(); err != nil {
		return nil, fmt.Errorf("invalid projects %s: %w", path, err)
	}
	return &pf, nil
}

// SaveProjects validates and atomically writes projects.yaml.
func SaveProjects(path string, pf *ProjectsFile) error {
	if pf == nil {
		return fmt.Errorf("projects file is nil")
	}
	if err := pf.Validate(); err != nil {
		return fmt.Errorf("invalid projects: %w", err)
	}
	data, err := yaml.Marshal(pf)
	if err != nil {
		return fmt.Errorf("marshal projects: %w", err)
	}
	return store.WriteFileAtomic(path, data, 0o644)
}

// Validate checks ProjectsFile invariants.
func (p *ProjectsFile) Validate() error {
	if p.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", p.SchemaVersion)
	}
	for id, proj := range p.Projects {
		if !projectIDRe.MatchString(id) {
			return fmt.Errorf("invalid project id %q: must match ^[a-zA-Z0-9_-]+$", id)
		}
		if strings.TrimSpace(proj.Path) == "" {
			return fmt.Errorf("project %q: path is required", id)
		}
	}
	return nil
}

// InitHome initializes a KODA workspace directory (~/.koda) using the embedded templates.
// Existing files are preserved unless force is true.
func InitHome(homeDir string, force bool) (*InitResult, error) {
	if strings.TrimSpace(homeDir) == "" {
		return nil, fmt.Errorf("homeDir is required")
	}
	expanded, err := ExpandPath(homeDir)
	if err != nil {
		return nil, err
	}

	requiredDirs := []string{
		expanded,
		filepath.Join(expanded, "runs"),
		filepath.Join(expanded, "worktrees"),
		filepath.Join(expanded, "skills", "global"),
		filepath.Join(expanded, "skills", "stacks"),
		filepath.Join(expanded, "skills", "projects"),
		filepath.Join(expanded, "skills", "phases"),
		filepath.Join(expanded, "repo-koda"),
	}
	for _, dir := range requiredDirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create dir %s: %w", dir, err)
		}
	}

	res := &InitResult{HomeDir: expanded}

	err = fs.WalkDir(templates.FS, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		dest := filepath.Join(expanded, filepath.FromSlash(path))
		if !force {
			if _, statErr := os.Stat(dest); statErr == nil {
				res.Skipped = append(res.Skipped, path)
				return nil
			}
		}
		data, readErr := templates.FS.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("read embedded template %s: %w", path, readErr)
		}
		if writeErr := store.WriteFileAtomic(dest, data, 0o644); writeErr != nil {
			return fmt.Errorf("write %s: %w", dest, writeErr)
		}
		res.Created = append(res.Created, path)
		return nil
	})
	if err != nil {
		return nil, err
	}

	return res, nil
}
