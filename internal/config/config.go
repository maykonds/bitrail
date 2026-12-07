package config

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"bitrail/internal/store"
	"bitrail/templates"
)

// Config represents ~/.bitrail/config.yaml.
type Config struct {
	SchemaVersion  int                         `yaml:"schema_version"`
	ActiveAgent    string                      `yaml:"active_agent"`
	PhaseRouting   map[string]string           `yaml:"phase_routing"`
	PhaseOverrides map[string]PhaseRouteConfig `yaml:"phase_overrides,omitempty"`
	Guardrails     GuardrailsConfig            `yaml:"guardrails"`
	Legacy         LegacyConfig                `yaml:"legacy,omitempty"`
	MemoryBudgets  MemoryBudgetsConfig         `yaml:"memory_budgets"`
	Delivery       DeliveryConfig              `yaml:"delivery"`
	Agents         map[string]AgentConfig      `yaml:"agents"`
}

// PhaseRouteConfig optionally overrides provider, model, reasoning effort, or timeout for
// a specific FSM phase (e.g. discovery, spec, execute, critic, consolidate, inspect).
type PhaseRouteConfig struct {
	Provider       string `yaml:"provider,omitempty"`
	Model          string `yaml:"model,omitempty"`
	Effort         string `yaml:"effort,omitempty"` // low | medium | high | xhigh | max
	TimeoutSeconds int    `yaml:"timeout_seconds,omitempty"`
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
	// MaxConcurrentRuns bounds how many demands run at the same time in the TUI; extra
	// demands are queued (<= 0 = DefaultMaxConcurrentRuns; capped at MaxConcurrentRunsCap).
	MaxConcurrentRuns int `yaml:"max_concurrent_runs,omitempty"`
	// FastMaxChangedFiles caps how many non-exempt files a FAST-profile run may modify
	// before being automatically promoted to STANDARD (Blind Critic). <= 0 means default 5.
	FastMaxChangedFiles int `yaml:"fast_max_changed_files,omitempty"`
	// Impact configures the deterministic impact map and per-area memory (M24).
	Impact ImpactConfig `yaml:"impact,omitempty"`
	// MaxFollowupsPerChain caps post-delivery follow-up runs per original demand (M23).
	// <= 0 means default 3.
	MaxFollowupsPerChain int `yaml:"max_followups_per_chain,omitempty"`
	// ConsolidateMode controls when Phase 7 invokes an LLM:
	// "auto" (deterministic Go when no architectural triggers; default when unset),
	// "deterministic" (always Go), or "always_llm".
	ConsolidateMode string `yaml:"consolidate_mode,omitempty"`
	// ExecutionBudgets bounds prompt size, CLI invocation count, and observable USD cost per run.
	ExecutionBudgets ExecutionBudgetsConfig `yaml:"execution_budgets,omitempty"`
	// UseNativeJSONSchema passes --json-schema / --output-schema on CLIs that support it
	// for JSON-only phases (Spec, Blind Critic, Consolidate), keeping deterministic Go
	// parsing/validation and delimiter fallback intact.
	UseNativeJSONSchema bool `yaml:"use_native_json_schema,omitempty"`
	// MaxDiscoveryRounds bounds clarification rounds in Discovery (M25; default 2, max 2).
	MaxDiscoveryRounds int `yaml:"max_discovery_rounds,omitempty"`
	// Legacy configures slice bounds for demands touching maturity: legacy projects (M25).
	Legacy LegacyConfig `yaml:"legacy,omitempty"`
}

// LegacyConfig defines slice guardrails for demands touching maturity: legacy projects (M25).
type LegacyConfig struct {
	MaxPlanFiles int `yaml:"max_plan_files,omitempty"` // default 8
	MaxAreas     int `yaml:"max_areas,omitempty"`      // default 2
}

// Default / cap constants for M25 Discovery rounds and Legacy slice guardrails.
const (
	DefaultMaxDiscoveryRounds = 2
	MaxDiscoveryRoundsCap     = 2
	DefaultLegacyMaxPlanFiles = 8
	DefaultLegacyMaxAreas     = 2
)

// EffectiveMaxDiscoveryRounds returns guardrails.max_discovery_rounds (default 2, capped at 2).
func (g GuardrailsConfig) EffectiveMaxDiscoveryRounds() int {
	n := g.MaxDiscoveryRounds
	if n <= 0 {
		return DefaultMaxDiscoveryRounds
	}
	if n > MaxDiscoveryRoundsCap {
		return MaxDiscoveryRoundsCap
	}
	return n
}

// EffectiveLegacyLimits returns (maxPlanFiles, maxAreas) honoring guardrails.legacy first,
// then top-level legacy, then M25 defaults (8 files, 2 areas).
func (c *Config) EffectiveLegacyLimits() (maxPlanFiles, maxAreas int) {
	if c != nil {
		maxPlanFiles = c.Guardrails.Legacy.MaxPlanFiles
		if maxPlanFiles <= 0 {
			maxPlanFiles = c.Legacy.MaxPlanFiles
		}
		maxAreas = c.Guardrails.Legacy.MaxAreas
		if maxAreas <= 0 {
			maxAreas = c.Legacy.MaxAreas
		}
	}
	if maxPlanFiles <= 0 {
		maxPlanFiles = DefaultLegacyMaxPlanFiles
	}
	if maxAreas <= 0 {
		maxAreas = DefaultLegacyMaxAreas
	}
	return maxPlanFiles, maxAreas
}

// ExecutionBudgetsConfig defines preventive and post-call execution limits per run (0 = unlimited).
type ExecutionBudgetsConfig struct {
	MaxPromptBytes    int     `yaml:"max_prompt_bytes,omitempty"`
	MaxCLICallsPerRun int     `yaml:"max_cli_calls_per_run,omitempty"`
	MaxCostUSDPerRun  float64 `yaml:"max_cost_usd_per_run,omitempty"`
	// OnExceed selects FSM action when a limit is hit: "escalate" (default) or "abort".
	OnExceed string `yaml:"on_exceed,omitempty"`
}

// EffectiveOnExceed returns "abort" or "escalate" (default).
func (e ExecutionBudgetsConfig) EffectiveOnExceed() string {
	if strings.EqualFold(strings.TrimSpace(e.OnExceed), "abort") {
		return "abort"
	}
	return "escalate"
}

// EffectiveConsolidateMode returns "auto" (default when unset), "deterministic", or "always_llm".
func (g GuardrailsConfig) EffectiveConsolidateMode() string {
	switch strings.ToLower(strings.TrimSpace(g.ConsolidateMode)) {
	case "always_llm":
		return "always_llm"
	case "deterministic":
		return "deterministic"
	default:
		return "auto"
	}
}

// DefaultFastMaxChangedFiles is the default changed-file threshold for FAST profile promotion.
const DefaultFastMaxChangedFiles = 5

// EffectiveFastMaxChangedFiles returns the FAST changed-file threshold with default applied.
func (g GuardrailsConfig) EffectiveFastMaxChangedFiles() int {
	if g.FastMaxChangedFiles <= 0 {
		return DefaultFastMaxChangedFiles
	}
	return g.FastMaxChangedFiles
}

// ImpactConfig tunes the deterministic impact map (01-impact.md, M24). Zero values = defaults.
type ImpactConfig struct {
	// Disabled turns off the impact map and per-area memory loading.
	Disabled       bool `yaml:"disabled,omitempty"`
	TimeoutMS      int  `yaml:"timeout_ms,omitempty"`        // default 1500 per project
	HistoryCommits int  `yaml:"history_commits,omitempty"`   // default 500
	MaxAreasPerRun int  `yaml:"max_areas_per_run,omitempty"` // default 3 per project
}

// DefaultMaxFollowupsPerChain bounds human-triggered follow-ups of one demand (M23).
const DefaultMaxFollowupsPerChain = 3

// EffectiveMaxFollowupsPerChain returns max_followups_per_chain or its default.
func (g GuardrailsConfig) EffectiveMaxFollowupsPerChain() int {
	if g.MaxFollowupsPerChain <= 0 {
		return DefaultMaxFollowupsPerChain
	}
	return g.MaxFollowupsPerChain
}

// DefaultMaxConcurrentRuns / MaxConcurrentRunsCap bound simultaneous demands (M10).
const (
	DefaultMaxConcurrentRuns = 3
	MaxConcurrentRunsCap     = 8
)

// EffectiveMaxConcurrentRuns returns how many runs may execute at once. Without git
// worktrees runs would share the project's working tree, so only one is allowed.
func (g GuardrailsConfig) EffectiveMaxConcurrentRuns() int {
	if !g.UseGitWorktree {
		return 1
	}
	n := g.MaxConcurrentRuns
	if n <= 0 {
		n = DefaultMaxConcurrentRuns
	}
	if n > MaxConcurrentRunsCap {
		n = MaxConcurrentRunsCap
	}
	return n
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

// MemoryBudgetsConfig defines line caps for repository .bitrail/ files.
type MemoryBudgetsConfig struct {
	AgentsMDMaxLines    int `yaml:"agents_md_max_lines"`
	ContextMDMaxLines   int `yaml:"context_md_max_lines"`
	RulesMDMaxLines     int `yaml:"rules_md_max_lines"`
	DecisionsMDMaxLines int `yaml:"decisions_md_max_lines"`
	// AreaMDMaxLines caps each .bitrail/areas/<area>.md (M24); <= 0 means default 120.
	AreaMDMaxLines int `yaml:"area_md_max_lines,omitempty"`
}

// DefaultAreaMDMaxLines is the per-area memory budget (M24).
const DefaultAreaMDMaxLines = 120

// EffectiveAreaMDMaxLines returns area_md_max_lines or its default.
func (m MemoryBudgetsConfig) EffectiveAreaMDMaxLines() int {
	if m.AreaMDMaxLines <= 0 {
		return DefaultAreaMDMaxLines
	}
	return m.AreaMDMaxLines
}

// DeliveryConfig defines deterministic Git/PR delivery behavior.
type DeliveryConfig struct {
	DefaultStrategy          string   `yaml:"default_strategy"`
	BranchPrefix             string   `yaml:"branch_prefix"`
	SplitMemoryCommit        bool     `yaml:"split_memory_commit"`
	PRProvider               string   `yaml:"pr_provider"`
	PRDraft                  bool     `yaml:"pr_draft"`
	CleanupWorktreeOnSuccess bool     `yaml:"cleanup_worktree_on_success"`
	GiteaHosts               []string `yaml:"gitea_hosts,omitempty"`
	GHBinary                 string   `yaml:"gh_binary,omitempty"`
	TeaBinary                string   `yaml:"tea_binary,omitempty"`
}

// PRBinary returns the CLI binary for a resolved PR provider ("" for none/unknown).
func (d DeliveryConfig) PRBinary(provider string) string {
	switch provider {
	case "gh":
		if b := strings.TrimSpace(d.GHBinary); b != "" {
			return b
		}
		return "gh"
	case "tea":
		if b := strings.TrimSpace(d.TeaBinary); b != "" {
			return b
		}
		return "tea"
	}
	return ""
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
	// AllowedToolsFlag pre-authorizes the project's verification commands in execute mode
	// so a headless Executor can confirm its own fixes (e.g. "--allowedTools"). "" = default
	// for known CLIs (claude), "none" = disabled.
	AllowedToolsFlag string `yaml:"allowed_tools_flag,omitempty"`
	// AllowedToolFormat renders one command into a permission rule; "{cmd}" is replaced by
	// the command (e.g. "Bash({cmd}:*)"). "" = default for known CLIs.
	AllowedToolFormat string `yaml:"allowed_tool_format,omitempty"`
	// AllowedToolsEncoding selects how rules are passed: "args" (`<flag> <rule>...`, claude)
	// or "settings_json" (`<flag> {"permissions":{"allow":[<rule>...]}}`, agy --settings).
	// "" = default for known CLIs, otherwise "args".
	AllowedToolsEncoding string `yaml:"allowed_tools_encoding,omitempty"`
}

// Allowed-tools encodings (see AgentConfig.AllowedToolsEncoding).
const (
	AllowedToolsEncodingArgs         = "args"
	AllowedToolsEncodingSettingsJSON = "settings_json"
)

// EffectiveAllowedTools returns the flag, rule format and encoding used to pre-authorize
// shell commands, or ("", "", "") when the agent has no such mechanism (codex sandboxes
// permissions). agy rules are prefix-matched per command segment (`a | b`, `a && b`).
func (a AgentConfig) EffectiveAllowedTools() (flag, format, encoding string) {
	flag, format = strings.TrimSpace(a.AllowedToolsFlag), strings.TrimSpace(a.AllowedToolFormat)
	encoding = strings.TrimSpace(a.AllowedToolsEncoding)
	if flag == "none" {
		return "", "", ""
	}
	switch filepath.Base(strings.TrimSpace(a.Binary)) {
	case "claude":
		if flag == "" {
			flag = "--allowedTools"
		}
		if format == "" {
			format = "Bash({cmd}:*)"
		}
	case "agy":
		if flag == "" {
			flag = "--settings"
		}
		if format == "" {
			format = "command({cmd})"
		}
		if encoding == "" {
			encoding = AllowedToolsEncodingSettingsJSON
		}
	}
	if encoding == "" {
		encoding = AllowedToolsEncodingArgs
	}
	if flag == "" || !strings.Contains(format, "{cmd}") {
		return "", "", ""
	}
	return flag, format, encoding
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

// ProjectsFile represents ~/.bitrail/projects.yaml.
type ProjectsFile struct {
	SchemaVersion int                      `yaml:"schema_version"`
	Projects      map[string]ProjectConfig `yaml:"projects"`
}

// Project maturity levels (M25).
const (
	MaturityModern = "modern"
	MaturityLegacy = "legacy"
)

// Characterization policies for legacy projects.
const (
	CharacterizationRequired   = "required"
	CharacterizationBestEffort = "best_effort"
	CharacterizationManual     = "manual"
)

// ProjectConfig defines a registered @project target.
type ProjectConfig struct {
	DisplayName            string            `yaml:"display_name"`
	Maturity               string            `yaml:"maturity,omitempty"` // modern (default) | legacy
	PRProvider             string            `yaml:"pr_provider,omitempty"`
	CharacterizationPolicy string            `yaml:"characterization_policy,omitempty"` // required (default) | best_effort | manual
	Path                   string            `yaml:"path"`
	Stack           string            `yaml:"stack"`
	DefaultBranch   string            `yaml:"default_branch"`
	RelatedProjects []string          `yaml:"related_projects"`
	Target          ProjectTarget     `yaml:"target"`
	Skills          []string          `yaml:"skills"`
	KeyFiles        []string          `yaml:"key_files"`
	IgnoreGlobs     []string          `yaml:"ignore_globs"`
	Checks          map[string]string `yaml:"checks"`
	// ScopeExempt lists globs of files rewritten by the toolchain (e.g. android/local.properties
	// after `flutter pub get`): not Diff Scope violations, hidden from the Critic diff and never
	// committed.
	ScopeExempt []string `yaml:"scope_exempt"`
	// WorktreeLinks maps repo-relative paths missing from a fresh git worktree (gitignored
	// symlinks/dirs such as library/Zend) to their symlink target: absolute, relative to path,
	// or "" for the same path in the original repo. Linked paths are implicitly scope-exempt.
	WorktreeLinks map[string]string `yaml:"worktree_links"`
	// WorktreeDirs lists repo-relative directories created empty in a fresh git worktree
	// (untracked runtime dirs such as public/tmp). Implicitly scope-exempt.
	WorktreeDirs []string `yaml:"worktree_dirs"`
	// AllowedCommands lists extra shell command prefixes the Executor may run without
	// approval (on top of the Gate 1 verification commands), e.g. "php -l", "git diff --stat".
	AllowedCommands []string `yaml:"allowed_commands,omitempty"`
	// HighRiskGlobs lists repo-relative globs that automatically promote FAST runs to
	// STANDARD (requiring Blind Critic review) when modified.
	HighRiskGlobs []string `yaml:"high_risk_globs,omitempty"`
}

// DefaultHighRiskGlobs are sensitive path patterns that always promote FAST runs to Blind Critic.
var DefaultHighRiskGlobs = []string{
	"**/auth/**",
	"**/security/**",
	"**/payment/**",
	"**/payments/**",
	"**/migrations/**",
	".github/workflows/**",
	"go.mod",
	"pubspec.yaml",
	"composer.json",
}

// EffectiveHighRiskGlobs returns DefaultHighRiskGlobs plus any project-specific HighRiskGlobs.
func (p ProjectConfig) EffectiveHighRiskGlobs() []string {
	out := make([]string, 0, len(DefaultHighRiskGlobs)+len(p.HighRiskGlobs))
	out = append(out, DefaultHighRiskGlobs...)
	for _, g := range p.HighRiskGlobs {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

// EffectiveMaturity returns "legacy" or "modern" (default when unset).
func (p ProjectConfig) EffectiveMaturity() string {
	if strings.EqualFold(strings.TrimSpace(p.Maturity), MaturityLegacy) {
		return MaturityLegacy
	}
	return MaturityModern
}

// IsLegacy reports whether the project is configured with maturity: legacy (M25).
func (p ProjectConfig) IsLegacy() bool {
	return p.EffectiveMaturity() == MaturityLegacy
}

// EffectiveCharacterizationPolicy returns "required" (default when unset), "best_effort", or "manual".
func (p ProjectConfig) EffectiveCharacterizationPolicy() string {
	switch strings.ToLower(strings.TrimSpace(p.CharacterizationPolicy)) {
	case CharacterizationBestEffort:
		return CharacterizationBestEffort
	case CharacterizationManual:
		return CharacterizationManual
	default:
		return CharacterizationRequired
	}
}

// LegacyProjects returns the subset of projectIDs (preserving order) that have maturity: legacy.
func (pf *ProjectsFile) LegacyProjects(projectIDs []string) []string {
	if pf == nil || len(projectIDs) == 0 {
		return nil
	}
	var out []string
	seen := make(map[string]bool, len(projectIDs))
	for _, id := range projectIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if pc, ok := pf.Projects[id]; ok && pc.IsLegacy() {
			out = append(out, id)
		}
	}
	return out
}

// EffectivePRProvider returns the project's pr_provider, else the global one, else "gh".
func (p ProjectConfig) EffectivePRProvider(global string) string {
	if v := strings.TrimSpace(p.PRProvider); v != "" {
		return v
	}
	if v := strings.TrimSpace(global); v != "" {
		return v
	}
	return "gh"
}

// EffectiveScopeExempt returns scope_exempt plus every worktree_links path and worktree_dirs tree.
func (p ProjectConfig) EffectiveScopeExempt() []string {
	out := make([]string, 0, len(p.ScopeExempt)+len(p.WorktreeLinks)+len(p.WorktreeDirs))
	for _, g := range p.ScopeExempt {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	keys := make([]string, 0, len(p.WorktreeLinks))
	for k := range p.WorktreeLinks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	for _, d := range p.WorktreeDirs {
		if d = strings.Trim(strings.TrimSpace(d), "/"); d != "" {
			out = append(out, d+"/**")
		}
	}
	return out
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
	// Updated lists bitrail-owned skills rewritten by `bitrail init --upgrade` (the previous
	// content is kept next to each one as <file>.bak).
	Updated []string
}

var projectIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// HomeDir returns the BitRail home directory, honoring BITRAIL_HOME if set, else ~/.bitrail.
func HomeDir() (string, error) {
	if env := strings.TrimSpace(os.Getenv("BITRAIL_HOME")); env != "" {
		return ExpandPath(env)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".bitrail"), nil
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

// Validate checks Config invariants from the BitRail spec.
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
	}

	for phase, role := range c.PhaseRouting {
		if role != "orchestrator" && role != "executor" {
			return fmt.Errorf("phase_routing.%s must be 'orchestrator' or 'executor', got %q", phase, role)
		}
	}
	for phase, ov := range c.PhaseOverrides {
		if p := strings.TrimSpace(ov.Provider); p != "" {
			if _, ok := c.Agents[p]; !ok {
				return fmt.Errorf("phase_overrides.%s.provider %q is not defined in agents", phase, p)
			}
		}
		switch strings.ToLower(strings.TrimSpace(ov.Effort)) {
		case "", "low", "medium", "high", "xhigh", "max":
		default:
			return fmt.Errorf("phase_overrides.%s.effort invalid: %q (expected low, medium, high, xhigh, or max)", phase, ov.Effort)
		}
		if ov.TimeoutSeconds < 0 {
			return fmt.Errorf("phase_overrides.%s.timeout_seconds must be >= 0, got %d", phase, ov.TimeoutSeconds)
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
	if c.Guardrails.MaxDiscoveryRounds < 0 || c.Guardrails.MaxDiscoveryRounds > MaxDiscoveryRoundsCap {
		return fmt.Errorf("guardrails.max_discovery_rounds must be between 0 and %d, got %d", MaxDiscoveryRoundsCap, c.Guardrails.MaxDiscoveryRounds)
	}
	if c.Guardrails.Legacy.MaxPlanFiles < 0 || c.Legacy.MaxPlanFiles < 0 {
		return fmt.Errorf("legacy.max_plan_files must be >= 0")
	}
	if c.Guardrails.Legacy.MaxAreas < 0 || c.Legacy.MaxAreas < 0 {
		return fmt.Errorf("legacy.max_areas must be >= 0")
	}
	if c.Guardrails.Gate1Parallelism > MaxGate1Parallelism {
		return fmt.Errorf("guardrails.gate1_parallelism must be <= %d, got %d", MaxGate1Parallelism, c.Guardrails.Gate1Parallelism)
	}
	if c.Guardrails.MaxConcurrentRuns > MaxConcurrentRunsCap {
		return fmt.Errorf("guardrails.max_concurrent_runs must be <= %d, got %d", MaxConcurrentRunsCap, c.Guardrails.MaxConcurrentRuns)
	}
	if c.Guardrails.CheckTimeoutSeconds > MaxCheckTimeoutSeconds {
		return fmt.Errorf("guardrails.check_timeout_seconds must be <= %d, got %d", MaxCheckTimeoutSeconds, c.Guardrails.CheckTimeoutSeconds)
	}
	switch strings.ToLower(strings.TrimSpace(c.Guardrails.ConsolidateMode)) {
	case "", "auto", "always_llm", "deterministic":
	default:
		return fmt.Errorf("guardrails.consolidate_mode invalid: %q (expected auto, always_llm, or deterministic)", c.Guardrails.ConsolidateMode)
	}
	eb := c.Guardrails.ExecutionBudgets
	if eb.MaxPromptBytes < 0 {
		return fmt.Errorf("guardrails.execution_budgets.max_prompt_bytes must be >= 0, got %d", eb.MaxPromptBytes)
	}
	if eb.MaxCLICallsPerRun < 0 {
		return fmt.Errorf("guardrails.execution_budgets.max_cli_calls_per_run must be >= 0, got %d", eb.MaxCLICallsPerRun)
	}
	if eb.MaxCostUSDPerRun < 0 {
		return fmt.Errorf("guardrails.execution_budgets.max_cost_usd_per_run must be >= 0, got %v", eb.MaxCostUSDPerRun)
	}
	switch strings.ToLower(strings.TrimSpace(eb.OnExceed)) {
	case "", "escalate", "abort":
	default:
		return fmt.Errorf("guardrails.execution_budgets.on_exceed invalid: %q (expected escalate or abort)", eb.OnExceed)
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
	case "gh", "tea", "auto", "none":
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
		if err := validateMaturity(proj.Maturity); err != nil {
			return fmt.Errorf("project %q: %w", id, err)
		}
		if err := validatePRProvider(proj.PRProvider); err != nil {
			return fmt.Errorf("project %q: %w", id, err)
		}
		if err := validateCharacterizationPolicy(proj.CharacterizationPolicy); err != nil {
			return fmt.Errorf("project %q: %w", id, err)
		}
		if err := validateWorktreeRelativePaths(proj.WorktreeLinks, proj.WorktreeDirs); err != nil {
			return fmt.Errorf("project %q: %w", id, err)
		}
	}
	return nil
}

func validateMaturity(v string) error {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", MaturityModern, MaturityLegacy:
		return nil
	default:
		return fmt.Errorf("maturity invalid: %q (expected modern or legacy)", v)
	}
}

func validatePRProvider(v string) error {
	switch v {
	case "", "auto", "gh", "tea", "none":
		return nil
	default:
		return fmt.Errorf("pr_provider invalid: %q", v)
	}
}

func validateCharacterizationPolicy(v string) error {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", CharacterizationRequired, CharacterizationBestEffort, CharacterizationManual:
		return nil
	default:
		return fmt.Errorf("characterization_policy invalid: %q (expected required, best_effort, or manual)", v)
	}
}

func validateWorktreeRelativePaths(links map[string]string, dirs []string) error {
	for rel := range links {
		if !isRelativeRepoPath(rel) {
			return fmt.Errorf("worktree_links key %q must be a relative path inside the repo", rel)
		}
	}
	for _, rel := range dirs {
		if !isRelativeRepoPath(rel) {
			return fmt.Errorf("worktree_dirs entry %q must be a relative path inside the repo", rel)
		}
	}
	return nil
}

func isRelativeRepoPath(rel string) bool {
	clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(rel)))
	return clean != "." && !strings.HasPrefix(clean, "/") && !filepath.IsAbs(clean) && clean != ".." && !strings.HasPrefix(clean, "../")
}

// InitHome initializes a BitRail workspace directory (~/.bitrail) using the embedded templates.
// Existing files are preserved unless force is true.
func InitHome(homeDir string, force bool) (*InitResult, error) {
	return initHome(homeDir, force, false)
}

// UpgradeHome is InitHome plus a refresh of the bitrail-owned skills (skills/phases, skills/intent):
// each one that differs from the embedded template is rewritten and its previous content kept
// as <file>.bak. config.yaml, projects.yaml and operator skills (global, stacks, projects)
// are never touched.
func UpgradeHome(homeDir string) (*InitResult, error) {
	return initHome(homeDir, false, true)
}

func initHome(homeDir string, force, upgrade bool) (*InitResult, error) {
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
		filepath.Join(expanded, "skills", "intent"),
		filepath.Join(expanded, "repo-bitrail"),
	}
	for _, dir := range requiredDirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create dir %s: %w", dir, err)
		}
	}

	res := &InitResult{HomeDir: expanded}

	err = fs.WalkDir(templates.FS, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr == nil && !d.IsDir() && upgrade && !force && isBuiltinSkillTemplate(path) {
			return upgradeBuiltinSkill(expanded, path, res)
		}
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

// Clone returns a deep copy (YAML round-trip: every field is YAML-mapped). Each run gets its
// own snapshot so TUI edits never race with running sessions (M10). nil-safe.
func (c *Config) Clone() *Config {
	if c == nil {
		return nil
	}
	var out Config
	if deepCopyYAML(c, &out) != nil {
		cp := *c
		return &cp
	}
	return &out
}

// Clone returns a deep copy of the projects file (see Config.Clone). nil-safe.
func (p *ProjectsFile) Clone() *ProjectsFile {
	if p == nil {
		return nil
	}
	var out ProjectsFile
	if deepCopyYAML(p, &out) != nil {
		cp := *p
		return &cp
	}
	return &out
}

func deepCopyYAML(in, out any) error {
	raw, err := yaml.Marshal(in)
	if err != nil {
		return err
	}
	return yaml.Unmarshal(raw, out)
}

// isBuiltinSkillTemplate reports whether an embedded template path is a bitrail-owned skill.
func isBuiltinSkillTemplate(path string) bool {
	return strings.HasPrefix(path, "skills/phases/") || strings.HasPrefix(path, "skills/intent/")
}

// upgradeBuiltinSkill writes the embedded template path into homeDir when missing or different,
// backing up a different existing file as <file>.bak first.
func upgradeBuiltinSkill(homeDir, path string, res *InitResult) error {
	data, err := templates.FS.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read embedded template %s: %w", path, err)
	}
	dest := filepath.Join(homeDir, filepath.FromSlash(path))
	current, err := os.ReadFile(dest)
	switch {
	case err == nil && string(current) == string(data):
		res.Skipped = append(res.Skipped, path)
		return nil
	case err == nil:
		if err := store.WriteFileAtomic(dest+".bak", current, 0o644); err != nil {
			return fmt.Errorf("backup %s: %w", dest, err)
		}
		if err := store.WriteFileAtomic(dest, data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", dest, err)
		}
		res.Updated = append(res.Updated, path)
		return nil
	case os.IsNotExist(err):
		if err := store.WriteFileAtomic(dest, data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", dest, err)
		}
		res.Created = append(res.Created, path)
		return nil
	default:
		return fmt.Errorf("read %s: %w", dest, err)
	}
}
