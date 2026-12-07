package preflight

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"bitrail/internal/config"
)

func TestParseProjectMentions(t *testing.T) {
	prompt := "@api corrigir webhook com @mobile-app e email dev@example.com e repetir @api"
	got := ParseProjectMentions(prompt)
	want := []string{"api", "mobile-app"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseProjectMentions = %v, want %v", got, want)
	}
}

func TestPreflightRunDeterministicAndProgressiveDisclosure(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, false); err != nil {
		t.Fatalf("InitHome: %v", err)
	}

	// Create a fake target repository with .bitrail/ memory and ignored directories.
	repo := filepath.Join(t.TempDir(), "sample-repo")
	write := func(rel, content string) {
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	write(".bitrail/context.md", "Contexto do sample-repo")
	write(".bitrail/rules.md", "Regra invariante do sample-repo")
	write(".bitrail/decisions.md", "ADR-001: decisão teste")
	write(".bitrail/specs/INDEX.md", "| 2026-11-20 | `2026-11-20_01-old` | Old spec | main.go | `2026-11-20_01-old.md` |")
	write(".bitrail/specs/2026-11-20_01-old.md", "SECRET_OLD_SPEC_BODY_MUST_NOT_BE_LOADED")
	write("go.mod", "module sample\n\ngo 1.22\n"+strings.Repeat("x", 200))
	write("cmd/app/main.go", "package main\n")
	write("vendor/ignored/lib.go", "package ignored\n")
	write("a/b/c/d/too_deep.txt", "depth 5")

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"sample": {
				DisplayName:   "Sample Go Repo",
				Path:          repo,
				Stack:         "go",
				DefaultBranch: "main",
				KeyFiles:      []string{"go.mod"},
				IgnoreGlobs:   []string{"vendor/**"},
				Checks: map[string]string{
					"test": "go test ./...",
				},
			},
		},
	}

	res, err := Run(context.Background(), Request{
		RunID:           "2026-11-28_01-teste",
		Timestamp:       time.Date(2026, 11, 28, 1, 0, 0, 0, time.UTC),
		Prompt:          "@sample adicionar endpoint de healthcheck",
		ProjectsFile:    pf,
		SkillsDir:       filepath.Join(home, "skills"),
		MaxKeyFileBytes: 64,
	})
	if err != nil {
		t.Fatalf("preflight.Run: %v", err)
	}

	md := res.ContextMarkdown
	for _, want := range []string{
		"# DEMANDA",
		"# REGRAS GLOBAIS E DE STACK",
		"# CONTEXTO POR PROJETO",
		"Contexto do sample-repo",
		"Regra invariante do sample-repo",
		"ADR-001: decisão teste",
		"2026-11-20_01-old",
		"_(truncado em 64 bytes)_",
		"main.go",
		"`go test ./...`",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("01-context.md missing %q", want)
		}
	}

	// Progressive disclosure invariant: never embed old spec bodies.
	if strings.Contains(md, "SECRET_OLD_SPEC_BODY_MUST_NOT_BE_LOADED") {
		t.Fatal("progressive disclosure violated: old spec body was loaded into 01-context.md")
	}
	// Ignore globs and max depth 4.
	if strings.Contains(md, "vendor/") || strings.Contains(md, "too_deep.txt") {
		t.Fatal("tree did not respect ignore_globs or max depth 4")
	}
	// Performance budget < 500ms.
	if res.Duration >= 500*time.Millisecond {
		t.Fatalf("preflight exceeded 500ms budget: %s", res.Duration)
	}
}
