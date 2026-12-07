package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bitrail/internal/contracts"
	"bitrail/internal/tui/panes"
)

func TestBuildFailureItems(t *testing.T) {
	wt := t.TempDir()
	if err := os.MkdirAll(filepath.Join(wt, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "lib", "main.dart"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	art := panes.RunArtifacts{
		Gate1: &contracts.Gate1Report{
			ProjectChecks: []contracts.ProjectCheck{
				{Project: "app", Command: "go vet ./...", ExitCode: 0},
				{Project: "app", Command: "flutter analyze", ExitCode: 1, OutputTail: "error • Target of URI • lib/main.dart:12:8 • uri_does_not_exist"},
			},
			ScopeViolations: []contracts.ScopeViolation{{Project: "app", File: "pubspec.yaml", Status: "M"}},
		},
		Review: &contracts.ReviewReport{Defects: []contracts.Defect{{ID: "D1", Severity: "major", Project: "app", File: "lib/main.dart", LineHint: "40-42", Issue: "bug"}}},
	}
	items := buildFailureItems(art, "run1", func(_, _ string) string { return wt })
	if len(items) != 4 {
		t.Fatalf("want 4 items, got %d", len(items))
	}
	first := items[0]
	if !first.Failed || first.Copy != "cd "+wt+" && flutter analyze" {
		t.Fatalf("failed check must come first with repro command, got %+v", first)
	}
	if first.File != filepath.Join(wt, "lib", "main.dart") || first.Line != 12 {
		t.Fatalf("expected file ref from output, got %s:%d", first.File, first.Line)
	}
	if items[2].Line != 40 || items[3].Failed {
		t.Fatalf("defect line / passed-last ordering wrong: %+v", items)
	}
	if !strings.Contains(items[1].Copy, "git diff -- pubspec.yaml") {
		t.Fatalf("scope violation repro: %q", items[1].Copy)
	}
}

func TestShellQuoteAndEditorArgs(t *testing.T) {
	if got := shellQuote("/a b/it's"); got != `'/a b/it'\''s'` {
		t.Fatalf("shellQuote: %s", got)
	}
	if got := editorFileArgs("code", "f.go", 3); strings.Join(got, " ") != "-g f.go:3" {
		t.Fatalf("code args: %v", got)
	}
	if got := editorFileArgs("nvim", "f.go", 3); strings.Join(got, " ") != "+3 f.go" {
		t.Fatalf("nvim args: %v", got)
	}
	if got := editorFileArgs("nvim", "f.go", 0); strings.Join(got, " ") != "f.go" {
		t.Fatalf("no line args: %v", got)
	}
}

func TestEscalationSummary(t *testing.T) {
	g := &contracts.Gate1Report{
		ProjectChecks: []contracts.ProjectCheck{
			{Project: "mm", Command: "composer test:unit", ExitCode: 0},
			{Project: "mm", Command: "composer test:functional", ExitCode: 2,
				OutputTail: "There was 1 error:\n\nZend_Db_Statement_Exception: SQLSTATE[22P02]\n\nTests: 139"},
		},
		ScopeViolations: []contracts.ScopeViolation{{Project: "pos", File: "analysis_options.yaml"}},
	}
	got := escalationSummary(g)
	if len(got) != 2 {
		t.Fatalf("summary=%v, want 2 lines", got)
	}
	if !strings.Contains(got[0], "composer test:functional") || !strings.Contains(got[0], "SQLSTATE[22P02]") {
		t.Fatalf("check line=%q", got[0])
	}
	if !strings.Contains(got[1], "analysis_options.yaml") {
		t.Fatalf("scope line=%q", got[1])
	}
	if s := escalationSummary(&contracts.Gate1Report{Passed: true}); len(s) != 1 || !strings.Contains(s[0], "Blind Critic") {
		t.Fatalf("critic summary=%v", s)
	}
}
