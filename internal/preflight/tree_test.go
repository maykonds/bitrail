package preflight

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bitrail/internal/config"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestLeanTreeBreadthFirstAndGitignore(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "flutter-app")
	write := func(rel, content string) {
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 300; i++ {
		write(fmt.Sprintf("android/app/src/f%03d.kt", i), "x")
	}
	write("lib/main.dart", "void main() {}")
	write(".gitignore", "build/\n")
	write("build/outputs/IGNORED_ARTIFACT.apk", "bin")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "init", "-b", "main")
	gitIn(t, repo, "config", "user.email", "koda@test.local")
	gitIn(t, repo, "config", "user.name", "BitRail Test")
	gitIn(t, repo, "config", "core.autocrlf", "false")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "init")
	// 80 modified files -> git status must be capped.
	for i := 0; i < 80; i++ {
		write(fmt.Sprintf("android/app/src/f%03d.kt", i), "changed")
	}

	lines, _, err := buildLeanTree(context.Background(), repo, nil, DefaultMaxTreeDepth, DefaultMaxTreeEntries)
	if err != nil {
		t.Fatal(err)
	}
	tree := strings.Join(lines, "\n")
	if !strings.Contains(tree, "lib/") || !strings.Contains(tree, "  main.dart") {
		t.Fatalf("lib/ must appear despite a large android/:\n%s", tree)
	}
	if strings.Contains(tree, "build/") || strings.Contains(tree, "IGNORED_ARTIFACT") {
		t.Fatalf(".gitignore'd build/ must not appear:\n%s", tree)
	}
	if !strings.Contains(tree, "… (+275)") {
		t.Fatalf("expected per-directory cap marker for android/app/src:\n%s", tree)
	}

	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, false); err != nil {
		t.Fatal(err)
	}
	pf := &config.ProjectsFile{SchemaVersion: 1, Projects: map[string]config.ProjectConfig{
		"app": {Path: repo, Stack: "flutter", DefaultBranch: "main"},
	}}
	res, err := Run(context.Background(), Request{RunID: "r", Prompt: "@app x", ProjectsFile: pf, SkillsDir: filepath.Join(home, "skills")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.ContextMarkdown, "… (+30 arquivos)") {
		t.Fatal("git status --short must be capped at 50 lines")
	}
	if res.Duration >= 500*time.Millisecond {
		t.Fatalf("preflight exceeded 500ms budget: %s", res.Duration)
	}
}

func TestPreflightLargeRepoUnder500ms(t *testing.T) {
	if testing.Short() {
		t.Skip("large repo setup")
	}
	repo := filepath.Join(t.TempDir(), "big")
	for d := 0; d < 50; d++ {
		dir := filepath.Join(repo, fmt.Sprintf("pkg%02d", d), "sub")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for f := 0; f < 100; f++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.go", f)), []byte("package sub\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "config", "user.email", "koda@test.local")
	gitIn(t, repo, "config", "user.name", "BitRail Test")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "init")

	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, false); err != nil {
		t.Fatal(err)
	}
	pf := &config.ProjectsFile{SchemaVersion: 1, Projects: map[string]config.ProjectConfig{"big": {Path: repo, Stack: "go"}}}
	res, err := Run(context.Background(), Request{RunID: "r", Prompt: "@big x", ProjectsFile: pf, SkillsDir: filepath.Join(home, "skills")})
	if err != nil {
		t.Fatal(err)
	}
	if res.Duration >= 500*time.Millisecond {
		t.Fatalf("preflight on a 5000-file repo took %s (budget 500ms)", res.Duration)
	}
}
