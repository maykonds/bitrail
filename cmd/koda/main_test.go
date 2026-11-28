package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"koda/internal/config"
	"koda/internal/store"
)

func TestCLIInitAndPreflight(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".koda")
	repo := filepath.Join(t.TempDir(), "my-repo")
	if err := os.MkdirAll(filepath.Join(repo, ".koda"), 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".koda", "context.md"), []byte("Repo context\n"), 0o644); err != nil {
		t.Fatalf("write context: %v", err)
	}

	if err := run([]string{"init", "--home", home}); err != nil {
		t.Fatalf("koda init: %v", err)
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
		t.Fatalf("koda preflight: %v", err)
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
