package config

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadRepoManifest_MissingReturnsNil(t *testing.T) {
	if m, err := LoadRepoManifest(""); err != nil || m != nil {
		t.Fatalf("LoadRepoManifest(\"\") = (%v, %v), want (nil, nil)", m, err)
	}
	dir := t.TempDir()
	m, err := LoadRepoManifest(dir)
	if err != nil || m != nil {
		t.Fatalf("LoadRepoManifest(missing) = (%v, %v), want (nil, nil)", m, err)
	}
}

func TestLoadRepoManifest_ValidAndRejectsInvalid(t *testing.T) {
	repo := t.TempDir()
	manifestPath := filepath.Join(repo, ".bitrail", "project.yaml")
	if err := os.MkdirAll(filepath.Dir(manifestPath), 0o755); err != nil {
		t.Fatal(err)
	}

	validYAML := `schema_version: 1
display_name: "Firmware Core"
stack: "c"
default_branch: "trunk"
maturity: "legacy"
pr_provider: "tea"
characterization_policy: "manual"
related_projects: ["hal"]
target:
  runtime: "arm-cortex-m4"
  budgets: "flash<=256KB"
skills: ["stacks/c.md"]
key_files: ["CMakeLists.txt", "include/board.h"]
ignore_globs: ["build/**"]
checks:
  build: "cmake --build build"
  lint: "clang-tidy src/*.c"
scope_exempt: ["build/compile_commands.json"]
worktree_links:
  vendor/sdk: "../sdk"
worktree_dirs:
  - "build"
allowed_commands: ["cmake --build build"]
high_risk_globs: ["drivers/dma/**"]
path: "/should/be/ignored"
`
	if err := os.WriteFile(manifestPath, []byte(validYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	m, err := LoadRepoManifest(repo)
	if err != nil {
		t.Fatalf("LoadRepoManifest valid: %v", err)
	}
	if m == nil {
		t.Fatal("expected non-nil RepoManifest")
	}
	if m.DisplayName != "Firmware Core" || m.Stack != "c" || m.DefaultBranch != "trunk" {
		t.Fatalf("unexpected basic fields: %+v", m)
	}
	if m.Maturity != "legacy" || m.PRProvider != "tea" || m.CharacterizationPolicy != "manual" {
		t.Fatalf("unexpected policy fields: %+v", m)
	}
	if m.Target.Runtime != "arm-cortex-m4" || m.Target.Budgets != "flash<=256KB" {
		t.Fatalf("unexpected target: %+v", m.Target)
	}
	if m.Checks["build"] != "cmake --build build" || m.WorktreeLinks["vendor/sdk"] != "../sdk" {
		t.Fatalf("unexpected maps: checks=%v links=%v", m.Checks, m.WorktreeLinks)
	}

	invalidCases := []struct {
		name    string
		content string
		wantErr string
	}{
		{
			name:    "wrong schema_version",
			content: "schema_version: 2\n",
			wantErr: "schema_version",
		},
		{
			name:    "invalid maturity",
			content: "schema_version: 1\nmaturity: ancient\n",
			wantErr: "maturity invalid",
		},
		{
			name:    "invalid pr_provider",
			content: "schema_version: 1\npr_provider: gitlab\n",
			wantErr: "pr_provider invalid",
		},
		{
			name:    "invalid characterization_policy",
			content: "schema_version: 1\ncharacterization_policy: skip\n",
			wantErr: "characterization_policy invalid",
		},
		{
			name:    "traversal worktree_links key",
			content: "schema_version: 1\nworktree_links:\n  ../escape: /tmp\n",
			wantErr: "worktree_links",
		},
		{
			name:    "absolute worktree_dirs entry",
			content: "schema_version: 1\nworktree_dirs:\n  - /abs/dir\n",
			wantErr: "worktree_dirs",
		},
		{
			name:    "malformed yaml",
			content: "schema_version: [unclosed\n",
			wantErr: "parse repo manifest",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(manifestPath, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := LoadRepoManifest(repo)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("LoadRepoManifest(%s) = (%v, %v), want error containing %q", tc.name, got, err, tc.wantErr)
			}
		})
	}
}

func TestCharacterizationPolicyAndEmptyAgentModels(t *testing.T) {
	// EffectiveCharacterizationPolicy defaults to required.
	cases := []struct {
		raw  string
		want string
	}{
		{"", CharacterizationRequired},
		{"  ", CharacterizationRequired},
		{"required", CharacterizationRequired},
		{" best_effort ", CharacterizationBestEffort},
		{"MANUAL", CharacterizationManual},
	}
	for _, tc := range cases {
		if got := (ProjectConfig{CharacterizationPolicy: tc.raw}).EffectiveCharacterizationPolicy(); got != tc.want {
			t.Fatalf("EffectiveCharacterizationPolicy(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	// ProjectsFile.Validate accepts valid policies and rejects invalid ones.
	for _, valid := range []string{"", "required", "best_effort", "manual"} {
		pf := &ProjectsFile{
			SchemaVersion: 1,
			Projects: map[string]ProjectConfig{
				"fw": {Path: "/tmp/fw", CharacterizationPolicy: valid},
			},
		}
		if err := pf.Validate(); err != nil {
			t.Fatalf("ProjectsFile.Validate(%q) failed: %v", valid, err)
		}
	}
	pfBad := &ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]ProjectConfig{
			"fw": {Path: "/tmp/fw", CharacterizationPolicy: "optional"},
		},
	}
	if err := pfBad.Validate(); err == nil || !strings.Contains(err.Error(), "characterization_policy invalid") {
		t.Fatalf("expected characterization_policy error, got %v", err)
	}

	// Config.Validate allows empty orchestrator/executor models (deferring to CLI default).
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := InitHome(home, false); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	ag := cfg.Agents[cfg.ActiveAgent]
	ag.Models.Orchestrator = ""
	ag.Models.Executor = ""
	cfg.Agents[cfg.ActiveAgent] = ag
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected empty agent models to be allowed in Config.Validate(), got: %v", err)
	}
}

func TestMergeProjectWithManifestPrecedence(t *testing.T) {
	manifest := &RepoManifest{
		SchemaVersion:          1,
		DisplayName:            "Repo Display",
		Stack:                  "c",
		DefaultBranch:          "main",
		Maturity:               "legacy",
		PRProvider:             "tea",
		CharacterizationPolicy: "manual",
		RelatedProjects:        []string{"shared"},
		Target:                 ProjectTarget{Runtime: "stm32", Budgets: "ram<=64KB"},
		Skills:                 []string{"stacks/c.md"},
		KeyFiles:               []string{"Makefile", "src/main.c"},
		IgnoreGlobs:            []string{"build/**"},
		Checks:                 map[string]string{"build": "make", "test": "make test"},
		ScopeExempt:            []string{"build/**"},
		WorktreeLinks:          map[string]string{"deps/hal": "../hal", "deps/rtos": "../rtos"},
		WorktreeDirs:           []string{"build"},
		AllowedCommands:        []string{"make"},
		HighRiskGlobs:          []string{"boot/**"},
	}

	// Nil manifest returns local untouched.
	localOnly := ProjectConfig{Path: "/local/fw", DisplayName: "Local"}
	if got := MergeProjectWithManifest(localOnly, nil); !reflect.DeepEqual(got, localOnly) {
		t.Fatalf("MergeProjectWithManifest with nil manifest mutated config: %+v", got)
	}

	// Local overrides scalars, overrides/merges map keys, overrides non-empty slices, and preserves manifest for empty local fields.
	local := ProjectConfig{
		Path:            "/home/dev/firmware",
		DisplayName:     "Dev Firmware",
		Target:          ProjectTarget{Budgets: "ram<=32KB"},
		Checks:          map[string]string{"test": "ctest --output-on-failure", "flash": "make check-elf"},
		WorktreeLinks:   map[string]string{"deps/hal": "/opt/hal"},
		AllowedCommands: []string{"make", "ctest --output-on-failure"},
	}

	merged := MergeProjectWithManifest(local, manifest)

	if merged.Path != "/home/dev/firmware" {
		t.Fatalf("Path = %q, want local path", merged.Path)
	}
	if merged.DisplayName != "Dev Firmware" {
		t.Fatalf("DisplayName = %q, want local override", merged.DisplayName)
	}
	if merged.Stack != "c" || merged.DefaultBranch != "main" || merged.Maturity != "legacy" ||
		merged.PRProvider != "tea" || merged.CharacterizationPolicy != "manual" {
		t.Fatalf("expected manifest scalar defaults, got %+v", merged)
	}
	if merged.Target.Runtime != "stm32" || merged.Target.Budgets != "ram<=32KB" {
		t.Fatalf("Target = %+v, want runtime from manifest and budgets from local", merged.Target)
	}
	wantChecks := map[string]string{
		"build": "make",
		"test":  "ctest --output-on-failure",
		"flash": "make check-elf",
	}
	if !reflect.DeepEqual(merged.Checks, wantChecks) {
		t.Fatalf("Checks = %v, want %v", merged.Checks, wantChecks)
	}
	wantLinks := map[string]string{
		"deps/hal":  "/opt/hal",
		"deps/rtos": "../rtos",
	}
	if !reflect.DeepEqual(merged.WorktreeLinks, wantLinks) {
		t.Fatalf("WorktreeLinks = %v, want %v", merged.WorktreeLinks, wantLinks)
	}
	if !reflect.DeepEqual(merged.AllowedCommands, []string{"make", "ctest --output-on-failure"}) {
		t.Fatalf("AllowedCommands = %v, want local slice", merged.AllowedCommands)
	}
	if !reflect.DeepEqual(merged.KeyFiles, []string{"Makefile", "src/main.c"}) {
		t.Fatalf("KeyFiles = %v, want manifest slice", merged.KeyFiles)
	}
	if !reflect.DeepEqual(merged.ScopeExempt, []string{"build/**"}) ||
		!reflect.DeepEqual(merged.HighRiskGlobs, []string{"boot/**"}) ||
		!reflect.DeepEqual(merged.WorktreeDirs, []string{"build"}) ||
		!reflect.DeepEqual(merged.IgnoreGlobs, []string{"build/**"}) ||
		!reflect.DeepEqual(merged.RelatedProjects, []string{"shared"}) ||
		!reflect.DeepEqual(merged.Skills, []string{"stacks/c.md"}) {
		t.Fatalf("expected manifest slices when local empty, got %+v", merged)
	}
}

func TestDetectProjectFromDir_HonorsRepoManifestAndLocalPrecedence(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "embedded-node")
	if err := os.MkdirAll(filepath.Join(repo, ".bitrail"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, repo, "init", "-b", "main")
	// Sentinel that auto-detects stack="go" and checks={"vet":"go vet ./...", "test":"go test ./..."}.
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/node\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifestYAML := `schema_version: 1
display_name: "Embedded Node"
stack: "go-legacy"
default_branch: "develop"
maturity: "legacy"
pr_provider: "tea"
characterization_policy: "best_effort"
key_files: ["go.mod", "cmd/node/main.go"]
checks:
  test: "go test -race ./..."
high_risk_globs: ["hal/**"]
`
	if err := os.WriteFile(filepath.Join(repo, ".bitrail", "project.yaml"), []byte(manifestYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	id, detected, ok := DetectProjectFromDir(context.Background(), repo)
	if !ok {
		t.Fatal("expected DetectProjectFromDir to succeed")
	}
	if id != "embedded-node" {
		t.Fatalf("id = %q, want embedded-node", id)
	}
	if !strings.EqualFold(filepath.Clean(detected.Path), filepath.Clean(repo)) {
		t.Fatalf("Path = %q, want %q", detected.Path, repo)
	}
	// Manifest must override auto-detected values.
	if detected.DisplayName != "Embedded Node" || detected.Stack != "go-legacy" ||
		detected.DefaultBranch != "develop" || detected.Maturity != "legacy" ||
		detected.PRProvider != "tea" || detected.CharacterizationPolicy != "best_effort" {
		t.Fatalf("manifest did not win over auto-detection: %+v", detected)
	}
	if !reflect.DeepEqual(detected.KeyFiles, []string{"go.mod", "cmd/node/main.go"}) {
		t.Fatalf("KeyFiles = %v, want manifest override", detected.KeyFiles)
	}
	wantDetectedChecks := map[string]string{
		"vet":  "go vet ./...",
		"test": "go test -race ./...",
	}
	if !reflect.DeepEqual(detected.Checks, wantDetectedChecks) {
		t.Fatalf("Checks = %v, want %v", detected.Checks, wantDetectedChecks)
	}
	if !reflect.DeepEqual(detected.HighRiskGlobs, []string{"hal/**"}) {
		t.Fatalf("HighRiskGlobs = %v, want [hal/**]", detected.HighRiskGlobs)
	}

	// Now verify local ~/.bitrail/projects.yaml overrides .bitrail/project.yaml (auto < manifest < local).
	manifest, err := LoadRepoManifest(repo)
	if err != nil {
		t.Fatal(err)
	}
	local := ProjectConfig{
		Path:                   repo,
		CharacterizationPolicy: "manual",
		Checks:                 map[string]string{"test": "go test -v ./..."},
	}
	final := MergeProjectWithManifest(local, manifest)
	if final.CharacterizationPolicy != "manual" {
		t.Fatalf("CharacterizationPolicy = %q, want local override manual", final.CharacterizationPolicy)
	}
	if final.Stack != "go-legacy" || final.Maturity != "legacy" {
		t.Fatalf("expected manifest fields preserved under local override: %+v", final)
	}
	if final.Checks["test"] != "go test -v ./..." {
		t.Fatalf("Checks[test] = %q, want local override", final.Checks["test"])
	}
}
