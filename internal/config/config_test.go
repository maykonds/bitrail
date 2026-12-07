package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInitHomeAndLoadDefaults(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")

	res, err := InitHome(home, false)
	if err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	if len(res.Created) == 0 {
		t.Fatal("expected InitHome to create template files")
	}

	// Default templates must pass strict validation.
	cfgPath := filepath.Join(home, "config.yaml")
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig default: %v", err)
	}
	if cfg.ActiveAgent != "claude" || cfg.Guardrails.MaxFixPasses != 1 {
		t.Fatalf("unexpected default config: %+v", cfg)
	}

	projPath := filepath.Join(home, "projects.yaml")
	pf, err := LoadProjects(projPath)
	if err != nil {
		t.Fatalf("LoadProjects default: %v", err)
	}
	if len(pf.Projects) < 2 {
		t.Fatalf("expected example projects in default projects.yaml, got %d", len(pf.Projects))
	}

	// Second call without force skips existing files.
	res2, err := InitHome(home, false)
	if err != nil {
		t.Fatalf("InitHome second call: %v", err)
	}
	if len(res2.Created) != 0 || len(res2.Skipped) != len(res.Created) {
		t.Fatalf("expected all files skipped on second init: created=%d skipped=%d", len(res2.Created), len(res2.Skipped))
	}

	// Round-trip atomic save.
	cfg.ActiveAgent = "agy"
	if err := SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	reloaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if reloaded.ActiveAgent != "agy" {
		t.Fatalf("expected active_agent agy, got %q", reloaded.ActiveAgent)
	}
}

func TestConfigValidationInvariants(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := InitHome(home, false); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	cfgPath := filepath.Join(home, "config.yaml")

	loadFresh := func() *Config {
		c, err := LoadConfig(cfgPath)
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		return c
	}

	// Constraint: max_fix_passes <= 1.
	c := loadFresh()
	c.Guardrails.MaxFixPasses = 2
	if err := c.Validate(); err == nil {
		t.Fatal("expected validation error when max_fix_passes > 1")
	}

	// Constraint: max_json_repair_retries <= 2.
	c = loadFresh()
	c.Guardrails.MaxJSONRepairRetries = 3
	if err := c.Validate(); err == nil {
		t.Fatal("expected validation error when max_json_repair_retries > 2")
	}

	// Constraint: max_compaction_passes <= 1.
	c = loadFresh()
	c.Guardrails.MaxCompactionPasses = 2
	if err := c.Validate(); err == nil {
		t.Fatal("expected validation error when max_compaction_passes > 1")
	}

	// Constraint: memory budget caps.
	c = loadFresh()
	c.MemoryBudgets.AgentsMDMaxLines = 81
	if err := c.Validate(); err == nil {
		t.Fatal("expected validation error when agents_md_max_lines > 80")
	}

	// Constraint: active_agent must exist.
	c = loadFresh()
	c.ActiveAgent = "nonexistent"
	if err := c.Validate(); err == nil {
		t.Fatal("expected validation error for unknown active_agent")
	}
}

func TestProjectsValidationAndSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "projects.yaml")

	invalid := &ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]ProjectConfig{
			"bad id!": {Path: "/tmp/repo"},
		},
	}
	if err := SaveProjects(path, invalid); err == nil {
		t.Fatal("expected error for invalid project id")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("invalid projects file should not be written")
	}

	valid := &ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]ProjectConfig{
			"bitrail-core": {Path: "/tmp/koda", Stack: "go"},
		},
	}
	if err := SaveProjects(path, valid); err != nil {
		t.Fatalf("SaveProjects valid: %v", err)
	}
	loaded, err := LoadProjects(path)
	if err != nil {
		t.Fatalf("LoadProjects: %v", err)
	}
	if loaded.Projects["bitrail-core"].Stack != "go" {
		t.Fatalf("unexpected loaded project: %+v", loaded.Projects["bitrail-core"])
	}
}

func TestCheckTimeoutDefaultsAndValidation(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := InitHome(home, false); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	cfg, err := LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Guardrails.CheckTimeout(); got != 600*time.Second {
		t.Fatalf("template check timeout = %s, want 600s", got)
	}
	for _, v := range []int{0, -5} {
		cfg.Guardrails.CheckTimeoutSeconds = v
		if got := cfg.Guardrails.CheckTimeout(); got != DefaultCheckTimeoutSeconds*time.Second {
			t.Fatalf("check_timeout_seconds=%d -> %s, want default", v, got)
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("check_timeout_seconds=%d must be accepted as default: %v", v, err)
		}
	}
	cfg.Guardrails.CheckTimeoutSeconds = MaxCheckTimeoutSeconds + 1
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation error for absurd check_timeout_seconds")
	}
}

func TestDiffBudgetDefaults(t *testing.T) {
	var g GuardrailsConfig
	if f, tot := g.EffectiveDiffBudget(); f != DefaultDiffMaxFileBytes || tot != DefaultDiffMaxTotalBytes {
		t.Fatalf("defaults = %d/%d", f, tot)
	}
	if got := g.EffectiveDiffExcludeGlobs(); len(got) != len(DefaultDiffExcludeGlobs) {
		t.Fatalf("nil globs must use defaults, got %v", got)
	}
	g.DiffExcludeGlobs = []string{}
	if got := g.EffectiveDiffExcludeGlobs(); len(got) != 0 {
		t.Fatalf("explicit empty list disables exclusion, got %v", got)
	}

	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := InitHome(home, false); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if f, tot := cfg.Guardrails.EffectiveDiffBudget(); f != 16384 || tot != 122880 {
		t.Fatalf("template budget = %d/%d", f, tot)
	}
	if len(cfg.Guardrails.EffectiveDiffExcludeGlobs()) != len(DefaultDiffExcludeGlobs) {
		t.Fatalf("template globs = %v", cfg.Guardrails.DiffExcludeGlobs)
	}
}

func TestGate1ParallelismDefaultsAndCap(t *testing.T) {
	var g GuardrailsConfig
	for _, tc := range []struct{ cfg, projects, want int }{{0, 2, 2}, {0, 7, 4}, {-1, 3, 3}, {2, 5, 2}, {4, 1, 1}, {0, 0, 1}} {
		g.Gate1Parallelism = tc.cfg
		if got := g.EffectiveGate1Parallelism(tc.projects); got != tc.want {
			t.Fatalf("parallelism(%d, %d projects) = %d, want %d", tc.cfg, tc.projects, got, tc.want)
		}
	}
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := InitHome(home, false); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Guardrails.Gate1Parallelism = MaxGate1Parallelism + 1
	if err := cfg.Validate(); err == nil {
		t.Fatal("gate1_parallelism above the cap must be rejected")
	}
}

func TestEffectiveScopeExemptAndWorktreeValidation(t *testing.T) {
	p := ProjectConfig{
		ScopeExempt:   []string{"android/local.properties", " "},
		WorktreeLinks: map[string]string{"library/Zend": "/x"},
		WorktreeDirs:  []string{"public/tmp/"},
	}
	got := strings.Join(p.EffectiveScopeExempt(), ",")
	if got != "android/local.properties,library/Zend,public/tmp/**" {
		t.Fatalf("EffectiveScopeExempt = %q", got)
	}
	for _, bad := range []ProjectConfig{
		{Path: "/r", WorktreeLinks: map[string]string{"../x": ""}},
		{Path: "/r", WorktreeDirs: []string{"/abs"}},
	} {
		pf := &ProjectsFile{SchemaVersion: 1, Projects: map[string]ProjectConfig{"p": bad}}
		if err := pf.Validate(); err == nil {
			t.Fatalf("expected validation error for %+v", bad)
		}
	}
}

func TestProjectPRProviderValidation(t *testing.T) {
	for _, v := range []string{"", "auto", "gh", "tea", "none"} {
		pf := &ProjectsFile{SchemaVersion: 1, Projects: map[string]ProjectConfig{"p": {Path: "/r", PRProvider: v}}}
		if err := pf.Validate(); err != nil {
			t.Fatalf("pr_provider %q should be valid: %v", v, err)
		}
	}
	pf := &ProjectsFile{SchemaVersion: 1, Projects: map[string]ProjectConfig{"p": {Path: "/r", PRProvider: "gitlab"}}}
	err := pf.Validate()
	if err == nil || !strings.Contains(err.Error(), `project "p": pr_provider invalid: "gitlab"`) {
		t.Fatalf("expected pr_provider error, got %v", err)
	}
}

func TestEffectivePRProviderAndPRBinary(t *testing.T) {
	cases := []struct {
		proj, global, want string
	}{
		{"", "", "gh"},
		{"", "tea", "tea"},
		{" auto ", "gh", "auto"},
		{"none", "tea", "none"},
	}
	for _, c := range cases {
		if got := (ProjectConfig{PRProvider: c.proj}).EffectivePRProvider(c.global); got != c.want {
			t.Fatalf("EffectivePRProvider(%q,%q) = %q, want %q", c.proj, c.global, got, c.want)
		}
	}

	var d DeliveryConfig
	if d.PRBinary("gh") != "gh" || d.PRBinary("tea") != "tea" || d.PRBinary("none") != "" || d.PRBinary("auto") != "" {
		t.Fatalf("unexpected default binaries")
	}
	d.GHBinary, d.TeaBinary = "/opt/gh", "/opt/tea"
	if d.PRBinary("gh") != "/opt/gh" || d.PRBinary("tea") != "/opt/tea" {
		t.Fatalf("unexpected overridden binaries")
	}
}

func TestPRProviderGlobalValidationAndClone(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := InitHome(home, false); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	cfg, err := LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	for _, v := range []string{"gh", "tea", "auto", "none"} {
		c := cfg.Clone()
		c.Delivery.PRProvider = v
		if err := c.Validate(); err != nil {
			t.Fatalf("delivery.pr_provider %q should be valid: %v", v, err)
		}
	}
	bad := cfg.Clone()
	bad.Delivery.PRProvider = "gitlab"
	if err := bad.Validate(); err == nil {
		t.Fatalf("expected error for delivery.pr_provider gitlab")
	}

	cfg.Delivery.GiteaHosts = []string{"gitea.example.com"}
	if got := cfg.Clone().Delivery.GiteaHosts; len(got) != 1 || got[0] != "gitea.example.com" {
		t.Fatalf("Clone lost gitea_hosts: %v", got)
	}
	pf := &ProjectsFile{SchemaVersion: 1, Projects: map[string]ProjectConfig{"p": {Path: "/r", PRProvider: "tea"}}}
	if got := pf.Clone().Projects["p"].PRProvider; got != "tea" {
		t.Fatalf("Clone lost pr_provider: %q", got)
	}
}

func TestUpgradeHomeRefreshesOnlyBuiltinSkills(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := InitHome(home, false); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(home, "skills", "phases", "consolidate.md")
	cfgPath := filepath.Join(home, "config.yaml")
	base := filepath.Join(home, "skills", "global", "base.md")
	triage := filepath.Join(home, "skills", "phases", "triage.md")
	for p, content := range map[string]string{stale: "old consolidate\n", cfgPath: "active_agent: mine\n", base: "my rules\n"} {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Remove(triage)

	res, err := UpgradeHome(home)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Updated, ",") != "skills/phases/consolidate.md" {
		t.Fatalf("updated = %v", res.Updated)
	}
	if bak, _ := os.ReadFile(stale + ".bak"); string(bak) != "old consolidate\n" {
		t.Fatalf("backup = %q", bak)
	}
	if now, _ := os.ReadFile(stale); string(now) == "old consolidate\n" {
		t.Fatal("stale built-in skill not refreshed")
	}
	if _, err := os.Stat(triage); err != nil {
		t.Fatalf("missing built-in skill not created: %v", err)
	}
	for p, want := range map[string]string{cfgPath: "active_agent: mine\n", base: "my rules\n"} {
		if got, _ := os.ReadFile(p); string(got) != want {
			t.Fatalf("%s overwritten: %q", p, got)
		}
	}
	again, _ := UpgradeHome(home)
	if len(again.Updated) != 0 || len(again.Created) != 0 {
		t.Fatalf("second upgrade must be a no-op: %+v", again)
	}
}

func TestProjectMaturityAndLegacyGuardrails(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := InitHome(home, false); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Guardrails.EffectiveMaxDiscoveryRounds() != 2 {
		t.Fatalf("expected default max_discovery_rounds=2, got %d", cfg.Guardrails.EffectiveMaxDiscoveryRounds())
	}
	maxFiles, maxAreas := cfg.EffectiveLegacyLimits()
	if maxFiles != 8 || maxAreas != 2 {
		t.Fatalf("expected default legacy limits (8, 2), got (%d, %d)", maxFiles, maxAreas)
	}

	badRounds := cfg.Clone()
	badRounds.Guardrails.MaxDiscoveryRounds = 3
	if err := badRounds.Validate(); err == nil {
		t.Fatal("expected max_discovery_rounds > 2 to fail validation")
	}

	pf := &ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]ProjectConfig{
			"mod": {Path: "/r1"},
			"leg": {Path: "/r2", Maturity: "legacy"},
		},
	}
	if err := pf.Validate(); err != nil {
		t.Fatalf("valid maturity failed: %v", err)
	}
	if pf.Projects["mod"].EffectiveMaturity() != MaturityModern || pf.Projects["mod"].IsLegacy() {
		t.Fatal("default maturity must be modern")
	}
	if !pf.Projects["leg"].IsLegacy() {
		t.Fatal("maturity: legacy must report IsLegacy() == true")
	}
	if got := strings.Join(pf.LegacyProjects([]string{"mod", "leg", "leg"}), ","); got != "leg" {
		t.Fatalf("LegacyProjects = %q, want leg", got)
	}

	pfBad := &ProjectsFile{SchemaVersion: 1, Projects: map[string]ProjectConfig{"x": {Path: "/r", Maturity: "vintage"}}}
	if err := pfBad.Validate(); err == nil {
		t.Fatal("expected invalid maturity to fail validation")
	}
}

func TestEffectiveConsolidateModeDefaultsAndValidation(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", "auto"},
		{"   ", "auto"},
		{"auto", "auto"},
		{" AUTO ", "auto"},
		{"always_llm", "always_llm"},
		{"ALWAYS_LLM", "always_llm"},
		{"deterministic", "deterministic"},
		{" deterministic ", "deterministic"},
	}
	for _, tc := range cases {
		g := GuardrailsConfig{ConsolidateMode: tc.raw}
		if got := g.EffectiveConsolidateMode(); got != tc.want {
			t.Fatalf("EffectiveConsolidateMode(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := InitHome(home, false); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Guardrails.EffectiveConsolidateMode(); got != "auto" {
		t.Fatalf("default template consolidate_mode = %q, want auto", got)
	}
	for _, valid := range []string{"", "auto", "always_llm", "deterministic"} {
		c := cfg.Clone()
		c.Guardrails.ConsolidateMode = valid
		if err := c.Validate(); err != nil {
			t.Fatalf("consolidate_mode %q should be valid: %v", valid, err)
		}
	}
	bad := cfg.Clone()
	bad.Guardrails.ConsolidateMode = "manual"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected invalid consolidate_mode to fail validation")
	}
}
