package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"bitrail/internal/config"
	"bitrail/internal/store"
)

func TestCLIInitAndPreflight(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	repo := filepath.Join(t.TempDir(), "my-repo")
	if err := os.MkdirAll(filepath.Join(repo, ".bitrail"), 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".bitrail", "context.md"), []byte("Repo context\n"), 0o644); err != nil {
		t.Fatalf("write context: %v", err)
	}

	if err := run([]string{"init", "--home", home}); err != nil {
		t.Fatalf("bitrail init: %v", err)
	}

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"demo": {
				DisplayName: "Demo Repo",
				Path:        repo,
				Stack:       "go",
				Checks:      map[string]string{"test": "go test ./..."},
			},
		},
	}
	if err := config.SaveProjects(filepath.Join(home, "projects.yaml"), pf); err != nil {
		t.Fatalf("SaveProjects: %v", err)
	}

	if err := run([]string{"preflight", "--home", home, "@demo implementar parser"}); err != nil {
		t.Fatalf("bitrail preflight: %v", err)
	}

	st := store.New(home)
	runs, err := st.ListRuns()
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(runs))
	}
	ctxBytes, err := st.ReadArtifact(runs[0].RunID, "01-context.md")
	if err != nil {
		t.Fatalf("ReadArtifact 01-context.md: %v", err)
	}
	if !strings.Contains(string(ctxBytes), "Repo context") {
		t.Fatalf("expected 01-context.md to include repo context")
	}
}

func TestCLIUnknownSubcommand(t *testing.T) {
	err := run([]string{"does-not-exist"})
	if err == nil || !strings.Contains(err.Error(), "unknown subcommand") {
		t.Fatalf("expected unknown subcommand error, got %v", err)
	}
}

func TestCLIInitAutoDetectsAgent(t *testing.T) {
	createFakeBin := func(dir, name string) {
		t.Helper()
		filename := name
		content := "#!/bin/sh\nexit 0\n"
		if runtime.GOOS == "windows" {
			filename = name + ".bat"
			content = "@echo off\r\nexit /b 0\r\n"
		}
		if err := os.WriteFile(filepath.Join(dir, filename), []byte(content), 0o755); err != nil {
			t.Fatalf("write fake binary %s: %v", filename, err)
		}
	}

	t.Run("detects codex when claude and agy absent", func(t *testing.T) {
		binDir := t.TempDir()
		createFakeBin(binDir, "codex")
		t.Setenv("PATH", binDir)

		home := filepath.Join(t.TempDir(), ".bitrail")
		if err := run([]string{"init", "--home", home}); err != nil {
			t.Fatalf("bitrail init: %v", err)
		}

		cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		if cfg.ActiveAgent != "codex" {
			t.Fatalf("ActiveAgent = %q, want %q", cfg.ActiveAgent, "codex")
		}
		if !cfg.Agents["codex"].Enabled {
			t.Fatalf("expected codex agent to be enabled")
		}
	})

	t.Run("detects agy when claude absent", func(t *testing.T) {
		binDir := t.TempDir()
		createFakeBin(binDir, "agy")
		createFakeBin(binDir, "codex")
		t.Setenv("PATH", binDir)

		home := filepath.Join(t.TempDir(), ".bitrail")
		if err := run([]string{"init", "--home", home}); err != nil {
			t.Fatalf("bitrail init: %v", err)
		}

		cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		if cfg.ActiveAgent != "agy" {
			t.Fatalf("ActiveAgent = %q, want %q", cfg.ActiveAgent, "agy")
		}
		if !cfg.Agents["agy"].Enabled {
			t.Fatalf("expected agy agent to be enabled")
		}
	})

	t.Run("keeps claude fallback when no agent in PATH", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())

		home := filepath.Join(t.TempDir(), ".bitrail")
		if err := run([]string{"init", "--home", home}); err != nil {
			t.Fatalf("bitrail init: %v", err)
		}

		cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		if cfg.ActiveAgent != "claude" {
			t.Fatalf("ActiveAgent = %q, want %q", cfg.ActiveAgent, "claude")
		}
	})
}

func TestResolveZeroConfigPrompt(t *testing.T) {
	regDir := filepath.Join(t.TempDir(), "registered-repo")
	regSubdir := filepath.Join(regDir, "internal", "svc")
	if err := os.MkdirAll(regSubdir, 0o755); err != nil {
		t.Fatalf("mkdir registered subdir: %v", err)
	}

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"reg": {
				DisplayName: "Reg",
				Path:        regDir,
				Stack:       "go",
			},
		},
	}

	// 1. Explicit @mention returns prompt unchanged.
	gotPrompt, gotPF, gotNote := resolveZeroConfigPrompt(context.Background(), "@custom fix bug", pf, regDir)
	if gotPrompt != "@custom fix bug" || gotPF != pf || gotNote != "" {
		t.Fatalf("explicit mention mismatch: prompt=%q pfSame=%v note=%q", gotPrompt, gotPF == pf, gotNote)
	}

	// 2. Registered project subdir matches registered @reg.
	gotPrompt, gotPF, gotNote = resolveZeroConfigPrompt(context.Background(), "fix bug", pf, regSubdir)
	if gotPrompt != "@reg fix bug" || gotPF != pf || gotNote != "matched registered @reg" {
		t.Fatalf("registered match mismatch: prompt=%q pfSame=%v note=%q", gotPrompt, gotPF == pf, gotNote)
	}

	// 3. Unregistered git repo auto-detects without mutating original pf.
	unregRepo := filepath.Join(t.TempDir(), "my-go-repo")
	if err := os.MkdirAll(unregRepo, 0o755); err != nil {
		t.Fatalf("mkdir unreg: %v", err)
	}
	initGitRepo(t, unregRepo)
	if err := os.WriteFile(filepath.Join(unregRepo, "go.mod"), []byte("module example.com/mygo\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	gotPrompt, gotPF, gotNote = resolveZeroConfigPrompt(context.Background(), "fix bug", pf, unregRepo)
	if gotPrompt != "@my-go-repo fix bug" {
		t.Fatalf("auto-detect prompt = %q, want %q", gotPrompt, "@my-go-repo fix bug")
	}
	if gotPF == pf {
		t.Fatalf("expected cloned ProjectsFile, got original pointer")
	}
	if _, exists := pf.Projects["my-go-repo"]; exists {
		t.Fatalf("original ProjectsFile must not be mutated")
	}
	proj, exists := gotPF.Projects["my-go-repo"]
	if !exists || proj.Stack != "go" {
		t.Fatalf("expected my-go-repo with stack go in cloned PF, got exists=%v proj=%+v", exists, proj)
	}
	if !strings.HasPrefix(gotNote, "auto-detected @my-go-repo (go) from ") {
		t.Fatalf("unexpected note: %q", gotNote)
	}

	// 4. Non-git directory leaves prompt unchanged.
	nonGit := t.TempDir()
	gotPrompt, gotPF, gotNote = resolveZeroConfigPrompt(context.Background(), "fix bug", pf, nonGit)
	if gotPrompt != "fix bug" || gotPF != pf || gotNote != "" {
		t.Fatalf("non-git mismatch: prompt=%q pfSame=%v note=%q", gotPrompt, gotPF == pf, gotNote)
	}
}

func TestCLIPreflightZeroConfigFromCwd(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if err := run([]string{"init", "--home", home}); err != nil {
		t.Fatalf("bitrail init: %v", err)
	}

	repo := filepath.Join(t.TempDir(), "zero-cfg-repo")
	if err := os.MkdirAll(filepath.Join(repo, ".bitrail"), 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	initGitRepo(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/zero\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".bitrail", "context.md"), []byte("Zero config repo context\n"), 0o644); err != nil {
		t.Fatalf("write context.md: %v", err)
	}

	t.Chdir(repo)

	if err := run([]string{"preflight", "--home", home, "fix bug"}); err != nil {
		t.Fatalf("bitrail preflight zero-config: %v", err)
	}

	st := store.New(home)
	runs, err := st.ListRuns()
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(runs))
	}
	if len(runs[0].Projects) != 1 || runs[0].Projects[0] != "zero-cfg-repo" {
		t.Fatalf("expected run projects [zero-cfg-repo], got %v", runs[0].Projects)
	}
	ctxBytes, err := st.ReadArtifact(runs[0].RunID, "01-context.md")
	if err != nil {
		t.Fatalf("ReadArtifact 01-context.md: %v", err)
	}
	if !strings.Contains(string(ctxBytes), "Zero config repo context") {
		t.Fatalf("expected 01-context.md to include repo context")
	}
}

func TestCLIRunZeroConfigFailsOutsideRepo(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if err := run([]string{"init", "--home", home}); err != nil {
		t.Fatalf("bitrail init: %v", err)
	}

	t.Chdir(t.TempDir())
	err := run([]string{"run", "--home", home, "fix bug"})
	if err == nil || !strings.Contains(err.Error(), "no @project mentioned in prompt") {
		t.Fatalf("expected no @project error, got %v", err)
	}
}

func TestCLIRunPlanOnlyAndOutSpec(t *testing.T) {
	opts, err := parseRunHeadlessArgs([]string{
		"--home", "/tmp/bitrail",
		"--profile", "fast",
		"--plan-only",
		"--out-spec", "docs/spec.md",
		"--auto-approve",
		"@demo", "planejar", "feature",
	})
	if err != nil {
		t.Fatalf("parseRunHeadlessArgs: %v", err)
	}
	if !opts.planOnly {
		t.Fatalf("expected planOnly=true")
	}
	if opts.outSpec != "docs/spec.md" {
		t.Fatalf("outSpec = %q, want %q", opts.outSpec, "docs/spec.md")
	}
	if opts.profile != "fast" || !opts.autoApprove {
		t.Fatalf("unexpected parsed flags: %+v", opts)
	}
	if opts.prompt != "@demo planejar feature" {
		t.Fatalf("prompt = %q, want %q", opts.prompt, "@demo planejar feature")
	}

	home := filepath.Join(t.TempDir(), ".bitrail")
	st := store.New(home)
	meta, err := st.CreateRun("@demo test", []string{"demo"}, "claude", "opus", "sonnet")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	// Missing 05-spec.md with --plan-only alone succeeds silently (e.g., inspect profile).
	if err := emitSpecOutput(st, meta.RunID, true, ""); err != nil {
		t.Fatalf("emitSpecOutput without 05-spec.md and without outSpec: %v", err)
	}
	// Missing 05-spec.md with --out-spec fails loudly.
	outPath := filepath.Join(t.TempDir(), "nested", "dir", "plan.md")
	if err := emitSpecOutput(st, meta.RunID, true, outPath); err == nil {
		t.Fatalf("expected error when --out-spec is set and 05-spec.md is missing")
	}

	wantSpec := "# Spec\n\nObjective: test --out-spec.\n"
	if err := st.WriteArtifact(meta.RunID, "05-spec.md", []byte(wantSpec)); err != nil {
		t.Fatalf("WriteArtifact 05-spec.md: %v", err)
	}
	if err := emitSpecOutput(st, meta.RunID, false, outPath); err != nil {
		t.Fatalf("emitSpecOutput with --out-spec: %v", err)
	}
	gotSpec, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("ReadFile out-spec: %v", err)
	}
	if string(gotSpec) != wantSpec {
		t.Fatalf("out-spec content = %q, want %q", string(gotSpec), wantSpec)
	}
}

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "init")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v\n%s", err, out)
	}
}
