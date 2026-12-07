package config

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const gitDetectTimeout = 2 * time.Second

// DetectAvailableAgent checks "claude", "agy", and "codex" in order and returns
// the first one found by lookPath, falling back to "claude" if none succeed.
func DetectAvailableAgent(lookPath func(string) (string, error)) string {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	for _, name := range []string{"claude", "agy", "codex"} {
		if _, err := lookPath(name); err == nil {
			return name
		}
	}
	return "claude"
}

// DetectProjectFromDir inspects dir using git and sentinel files to build a
// zero-config ProjectConfig without modifying disk or calling an LLM.
func DetectProjectFromDir(ctx context.Context, dir string) (id string, proj ProjectConfig, ok bool) {
	if strings.TrimSpace(dir) == "" {
		return "", ProjectConfig{}, false
	}
	if ctx == nil {
		ctx = context.Background()
	}

	topLevel, err := runGitDetect(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil || topLevel == "" {
		return "", ProjectConfig{}, false
	}

	repoRoot := filepath.Clean(topLevel)
	id = sanitizeProjectID(filepath.Base(repoRoot))
	defaultBranch := detectDefaultBranch(ctx, repoRoot)

	proj = ProjectConfig{
		DisplayName:   id,
		Path:          repoRoot,
		DefaultBranch: defaultBranch,
		PRProvider:    "auto",
	}
	detectStackMetadata(repoRoot, &proj)
	if manifest, err := LoadRepoManifest(repoRoot); err == nil && manifest != nil {
		proj = mergeProjectConfigs(proj, manifest.toProjectConfig())
	}
	return id, proj, true
}

func runGitDetect(ctx context.Context, dir string, args ...string) (string, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, gitDetectTimeout)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, "git", args...)
	cmd.Dir = dir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

func detectDefaultBranch(ctx context.Context, repoRoot string) string {
	if out, err := runGitDetect(ctx, repoRoot, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		branch := strings.TrimPrefix(out, "origin/")
		if branch != "" {
			return branch
		}
	}
	if out, err := runGitDetect(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		if out != "" && out != "HEAD" {
			return out
		}
	}
	return "main"
}

func sanitizeProjectID(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	id := strings.Trim(b.String(), "-")
	if id == "" || !projectIDRe.MatchString(id) {
		return "repo"
	}
	return id
}

func detectStackMetadata(repoRoot string, proj *ProjectConfig) {
	switch {
	case sentinelFileExists(repoRoot, "go.mod"):
		proj.Stack = "go"
		proj.KeyFiles = []string{"go.mod"}
		proj.Checks = map[string]string{
			"vet":  "go vet ./...",
			"test": "go test ./...",
		}
	case sentinelFileExists(repoRoot, "pubspec.yaml"):
		proj.Stack = "flutter"
		proj.KeyFiles = []string{"pubspec.yaml"}
		proj.IgnoreGlobs = []string{"build/**", ".dart_tool/**", "*.g.dart", "*.freezed.dart"}
		proj.Checks = map[string]string{
			"lint": "dart analyze",
			"test": "flutter test",
		}
	case sentinelFileExists(repoRoot, "composer.json"):
		proj.Stack = "php"
		proj.KeyFiles = []string{"composer.json"}
		proj.IgnoreGlobs = []string{"vendor/**"}
	case sentinelFileExists(repoRoot, "CMakeLists.txt"):
		proj.Stack = "c"
		proj.KeyFiles = []string{"CMakeLists.txt"}
		proj.IgnoreGlobs = []string{"build/**"}
	case sentinelFileExists(repoRoot, "Makefile"):
		proj.Stack = "c"
		proj.KeyFiles = []string{"Makefile"}
		proj.IgnoreGlobs = []string{"build/**"}
	case sentinelFileExists(repoRoot, "package.json"):
		proj.Stack = "ts"
		proj.KeyFiles = []string{"package.json"}
		proj.IgnoreGlobs = []string{"node_modules/**", "dist/**"}
	}
}

func sentinelFileExists(dir, name string) bool {
	info, err := os.Stat(filepath.Join(dir, name))
	return err == nil && !info.IsDir()
}
