package config

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDetectAvailableAgent(t *testing.T) {
	mkLookPath := func(avail ...string) func(string) (string, error) {
		set := make(map[string]bool, len(avail))
		for _, a := range avail {
			set[a] = true
		}
		return func(name string) (string, error) {
			if set[name] {
				return "/usr/local/bin/" + name, nil
			}
			return "", errors.New("not found")
		}
	}

	tests := []struct {
		name  string
		avail []string
		want  string
	}{
		{name: "all available prefers claude", avail: []string{"claude", "agy", "codex"}, want: "claude"},
		{name: "agy and codex prefers agy", avail: []string{"agy", "codex"}, want: "agy"},
		{name: "only codex", avail: []string{"codex"}, want: "codex"},
		{name: "none available falls back to claude", avail: nil, want: "claude"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectAvailableAgent(mkLookPath(tc.avail...))
			if got != tc.want {
				t.Fatalf("DetectAvailableAgent() = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("nil lookPath uses exec.LookPath", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if got := DetectAvailableAgent(nil); got != "claude" {
			t.Fatalf("DetectAvailableAgent(nil) with empty PATH = %q, want %q", got, "claude")
		}
	})
}

func TestDetectProjectFromDir_NonGitAndEmpty(t *testing.T) {
	if id, _, ok := DetectProjectFromDir(context.Background(), ""); ok || id != "" {
		t.Fatalf("expected false for empty dir, got ok=%v id=%q", ok, id)
	}

	nonGit := t.TempDir()
	if id, _, ok := DetectProjectFromDir(context.Background(), nonGit); ok || id != "" {
		t.Fatalf("expected false for non-git dir, got ok=%v id=%q", ok, id)
	}
}

func TestDetectProjectFromDir_Stacks(t *testing.T) {
	tests := []struct {
		name        string
		sentinel    string
		wantStack   string
		wantKeys    []string
		wantIgnores []string
		wantChecks  map[string]string
		useSubdir   bool
	}{
		{
			name:       "go repo from subdir",
			sentinel:   "go.mod",
			wantStack:  "go",
			wantKeys:   []string{"go.mod"},
			wantChecks: map[string]string{"vet": "go vet ./...", "test": "go test ./..."},
			useSubdir:  true,
		},
		{
			name:        "flutter repo",
			sentinel:    "pubspec.yaml",
			wantStack:   "flutter",
			wantKeys:    []string{"pubspec.yaml"},
			wantIgnores: []string{"build/**", ".dart_tool/**", "*.g.dart", "*.freezed.dart"},
			wantChecks:  map[string]string{"lint": "dart analyze", "test": "flutter test"},
		},
		{
			name:        "php repo",
			sentinel:    "composer.json",
			wantStack:   "php",
			wantKeys:    []string{"composer.json"},
			wantIgnores: []string{"vendor/**"},
		},
		{
			name:        "c repo cmake",
			sentinel:    "CMakeLists.txt",
			wantStack:   "c",
			wantKeys:    []string{"CMakeLists.txt"},
			wantIgnores: []string{"build/**"},
		},
		{
			name:        "c repo makefile",
			sentinel:    "Makefile",
			wantStack:   "c",
			wantKeys:    []string{"Makefile"},
			wantIgnores: []string{"build/**"},
		},
		{
			name:        "ts repo",
			sentinel:    "package.json",
			wantStack:   "ts",
			wantKeys:    []string{"package.json"},
			wantIgnores: []string{"node_modules/**", "dist/**"},
		},
		{
			name:      "plain git repo",
			wantStack: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			repo := filepath.Join(parent, "sample-project")
			if err := os.MkdirAll(repo, 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			runGitTestCmd(t, repo, "init")
			if tc.sentinel != "" {
				if err := os.WriteFile(filepath.Join(repo, tc.sentinel), []byte("# sentinel\n"), 0o644); err != nil {
					t.Fatalf("write sentinel: %v", err)
				}
			}

			queryDir := repo
			if tc.useSubdir {
				queryDir = filepath.Join(repo, "internal", "pkg")
				if err := os.MkdirAll(queryDir, 0o755); err != nil {
					t.Fatalf("mkdir subdir: %v", err)
				}
			}

			id, proj, ok := DetectProjectFromDir(context.Background(), queryDir)
			if !ok {
				t.Fatalf("expected DetectProjectFromDir to succeed")
			}
			if id != "sample-project" {
				t.Fatalf("id = %q, want %q", id, "sample-project")
			}
			if proj.DisplayName != id {
				t.Fatalf("DisplayName = %q, want %q", proj.DisplayName, id)
			}
			if proj.PRProvider != "auto" {
				t.Fatalf("PRProvider = %q, want %q", proj.PRProvider, "auto")
			}
			if !strings.EqualFold(filepath.Clean(proj.Path), filepath.Clean(repo)) {
				t.Fatalf("Path = %q, want %q", proj.Path, repo)
			}
			if proj.Stack != tc.wantStack {
				t.Fatalf("Stack = %q, want %q", proj.Stack, tc.wantStack)
			}
			if !reflect.DeepEqual(proj.KeyFiles, tc.wantKeys) {
				t.Fatalf("KeyFiles = %v, want %v", proj.KeyFiles, tc.wantKeys)
			}
			if !reflect.DeepEqual(proj.IgnoreGlobs, tc.wantIgnores) {
				t.Fatalf("IgnoreGlobs = %v, want %v", proj.IgnoreGlobs, tc.wantIgnores)
			}
			if !reflect.DeepEqual(proj.Checks, tc.wantChecks) {
				t.Fatalf("Checks = %v, want %v", proj.Checks, tc.wantChecks)
			}
			if proj.DefaultBranch == "" {
				t.Fatalf("expected non-empty DefaultBranch")
			}
		})
	}
}

func TestDetectProjectFromDir_SanitizeIDAndBranches(t *testing.T) {
	if got := sanitizeProjectID("---..."); got != "repo" {
		t.Fatalf("sanitizeProjectID(---...) = %q, want %q", got, "repo")
	}

	parent := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.WalkDir(parent, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				_ = os.Chmod(path, 0o644)
			}
			return nil
		})
	})
	repo := filepath.Join(parent, "My App.v2")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	runGitTestCmd(t, repo, "init", "-b", "develop")
	runGitTestCmd(t, repo, "config", "user.email", "test@example.com")
	runGitTestCmd(t, repo, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	runGitTestCmd(t, repo, "add", "README.md")
	runGitTestCmd(t, repo, "commit", "-m", "init")

	id, proj, ok := DetectProjectFromDir(context.Background(), repo)
	if !ok {
		t.Fatalf("expected DetectProjectFromDir ok=true")
	}
	if id != "My-App-v2" {
		t.Fatalf("id = %q, want %q", id, "My-App-v2")
	}
	if proj.DefaultBranch != "develop" {
		t.Fatalf("DefaultBranch = %q, want %q", proj.DefaultBranch, "develop")
	}

	// Simulate refs/remotes/origin/HEAD -> origin/trunk
	runGitTestCmd(t, repo, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	runGitTestCmd(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	_, proj2, ok := DetectProjectFromDir(context.Background(), repo)
	if !ok {
		t.Fatalf("expected DetectProjectFromDir ok=true")
	}
	if proj2.DefaultBranch != "trunk" {
		t.Fatalf("DefaultBranch with origin/HEAD = %q, want %q", proj2.DefaultBranch, "trunk")
	}

	// Unborn repo without commits falls back to "main".
	unborn := filepath.Join(t.TempDir(), "unborn")
	if err := os.MkdirAll(unborn, 0o755); err != nil {
		t.Fatalf("mkdir unborn: %v", err)
	}
	runGitTestCmd(t, unborn, "init")
	_, proj3, ok := DetectProjectFromDir(context.Background(), unborn)
	if !ok {
		t.Fatalf("expected DetectProjectFromDir ok=true for unborn repo")
	}
	if proj3.DefaultBranch != "main" {
		t.Fatalf("DefaultBranch for unborn repo = %q, want %q", proj3.DefaultBranch, "main")
	}
}

func runGitTestCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}
