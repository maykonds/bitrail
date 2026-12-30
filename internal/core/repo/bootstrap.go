package repo

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// HealthStatus summarizes RF-01 pre-demand validation for a target repository.
type HealthStatus struct {
	RepoPath       string      `json:"repo_path"`
	Healthy        bool        `json:"healthy"`
	ConfigPresent  bool        `json:"config_present"`
	FromLegacyV1   bool        `json:"from_legacy_v1"`
	SchemaValid    bool        `json:"schema_valid"`
	AgentsPresent  bool        `json:"agents_present"`
	MemoryPresent  bool        `json:"memory_present"`
	Issues         []string    `json:"issues,omitempty"`
	Config         *RepoConfig `json:"config,omitempty"`
}

// HealthCheck inspects repoDir for .bitrail/config.yaml (and schema), AGENTS.md, and memory index.
func HealthCheck(repoDir string) *HealthStatus {
	abs, err := filepath.Abs(repoDir)
	if err == nil {
		repoDir = abs
	}
	st := &HealthStatus{RepoPath: repoDir}

	cfg, fromLegacy, err := LoadRepoConfig(repoDir)
	if err != nil {
		st.Issues = append(st.Issues, fmt.Sprintf("invalid repo config: %v", err))
	} else if cfg != nil {
		st.Config = cfg
		st.ConfigPresent = !fromLegacy
		st.FromLegacyV1 = fromLegacy
		st.SchemaValid = true
		if fromLegacy {
			st.Issues = append(st.Issues, "found legacy .bitrail/project.yaml; run bootstrap to emit .bitrail/config.yaml")
		}
	} else {
		st.Issues = append(st.Issues, "missing .bitrail/config.yaml")
	}

	guidelinesRel := "AGENTS.md"
	memDirRel := ".bitrail/memory"
	if cfg != nil {
		guidelinesRel = cfg.Memory.GuidelinesFile
		memDirRel = cfg.Memory.IndexDir
	}

	if fileExists(filepath.Join(repoDir, filepath.FromSlash(guidelinesRel))) {
		st.AgentsPresent = true
	} else {
		st.Issues = append(st.Issues, fmt.Sprintf("missing %s", guidelinesRel))
	}

	// Accept either .bitrail/memory/ or v2.2's .bitrail/context.md as valid architectural memory.
	if dirExists(filepath.Join(repoDir, filepath.FromSlash(memDirRel))) ||
		fileExists(filepath.Join(repoDir, ".bitrail", "context.md")) {
		st.MemoryPresent = true
	} else {
		st.Issues = append(st.Issues, fmt.Sprintf("missing architectural memory (%s or .bitrail/context.md)", memDirRel))
	}

	st.Healthy = st.ConfigPresent && st.SchemaValid && st.AgentsPresent && st.MemoryPresent
	return st
}

// BootstrapOptions configures idempotent RF-01 repo initialization.
type BootstrapOptions struct {
	Force bool
}

// BootstrapResult reports what was created or preserved during bootstrap.
type BootstrapResult struct {
	Config  *RepoConfig `json:"config"`
	Created []string    `json:"created,omitempty"`
	Kept    []string    `json:"kept,omitempty"`
}

// Bootstrap inspects repoDir with 0 LLM tokens, detects stacks & real gate commands,
// and creates missing Repo-as-Authority artifacts (.bitrail/config.yaml, AGENTS.md, .bitrail/memory/README.md).
func Bootstrap(ctx context.Context, repoDir string, opts BootstrapOptions) (*BootstrapResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	abs, err := filepath.Abs(repoDir)
	if err != nil {
		return nil, err
	}
	repoDir = abs
	if !dirExists(repoDir) {
		return nil, fmt.Errorf("repository directory does not exist: %s", repoDir)
	}

	res := &BootstrapResult{}
	existingCfg, fromLegacy, _ := LoadRepoConfig(repoDir)
	detected := DetectConfig(ctx, repoDir)

	var finalCfg *RepoConfig
	if existingCfg != nil && !fromLegacy && !opts.Force {
		finalCfg = existingCfg
		res.Kept = append(res.Kept, ConfigRelPath)
	} else {
		if existingCfg != nil && fromLegacy && !opts.Force {
			finalCfg = existingCfg
		} else {
			finalCfg = detected
		}
		if err := SaveRepoConfig(repoDir, finalCfg); err != nil {
			return nil, fmt.Errorf("write %s: %w", ConfigRelPath, err)
		}
		res.Created = append(res.Created, ConfigRelPath)
	}
	res.Config = finalCfg

	// Ensure AGENTS.md
	agentsRel := finalCfg.Memory.GuidelinesFile
	agentsPath := filepath.Join(repoDir, filepath.FromSlash(agentsRel))
	if !fileExists(agentsPath) || opts.Force {
		body := renderInitialAgentsMD(finalCfg)
		if err := os.WriteFile(agentsPath, []byte(body), 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", agentsRel, err)
		}
		res.Created = append(res.Created, agentsRel)
	} else {
		res.Kept = append(res.Kept, agentsRel)
	}

	// Ensure architectural memory index directory + initial map
	memDirRel := finalCfg.Memory.IndexDir
	memDir := filepath.Join(repoDir, filepath.FromSlash(memDirRel))
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir %s: %w", memDirRel, err)
	}
	indexRel := filepath.ToSlash(filepath.Join(memDirRel, "architecture.md"))
	indexPath := filepath.Join(repoDir, filepath.FromSlash(indexRel))
	if !fileExists(indexPath) || opts.Force {
		body := renderInitialArchMap(repoDir, finalCfg)
		if err := os.WriteFile(indexPath, []byte(body), 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", indexRel, err)
		}
		res.Created = append(res.Created, indexRel)
	} else {
		res.Kept = append(res.Kept, indexRel)
	}

	return res, nil
}

// DetectConfig inspects repoDir sentinel files (0 tokens) and returns a suggested RepoConfig.
func DetectConfig(ctx context.Context, repoDir string) *RepoConfig {
	name := sanitizeProjectName(filepath.Base(repoDir))
	var stacks []string
	var gates []GateCommand
	var scopeExempt []string

	if fileExists(filepath.Join(repoDir, "go.mod")) {
		stacks = append(stacks, "go")
		gates = append(gates,
			GateCommand{Name: "vet", Cmd: "go vet ./..."},
			GateCommand{Name: "test", Cmd: "go test ./..."},
		)
	}
	if fileExists(filepath.Join(repoDir, "pubspec.yaml")) {
		stacks = append(stacks, "flutter", "dart")
		gates = append(gates,
			GateCommand{Name: "analyze", Cmd: "dart analyze"},
			GateCommand{Name: "test", Cmd: "flutter test"},
		)
		scopeExempt = append(scopeExempt,
			"android/local.properties",
			"ios/Flutter/Generated.xcconfig",
			"ios/Flutter/flutter_export_environment.sh",
		)
	}
	if fileExists(filepath.Join(repoDir, "package.json")) {
		stacks = append(stacks, "node", "ts")
		gates = append(gates, GateCommand{Name: "test", Cmd: "npm test"})
	}
	if fileExists(filepath.Join(repoDir, "composer.json")) {
		stacks = append(stacks, "php")
	}
	if fileExists(filepath.Join(repoDir, "pyproject.toml")) || fileExists(filepath.Join(repoDir, "requirements.txt")) {
		stacks = append(stacks, "python")
	}
	if fileExists(filepath.Join(repoDir, "Cargo.toml")) {
		stacks = append(stacks, "rust")
		gates = append(gates, GateCommand{Name: "test", Cmd: "cargo test"})
	}

	cfg := DefaultConfig(name, stacks)
	cfg.Project.DefaultBranch = detectDefaultBranch(ctx, repoDir)
	cfg.Gates.Commands = gates
	cfg.Worktree.ScopeExempt = scopeExempt
	return cfg
}

func detectDefaultBranch(ctx context.Context, repoDir string) string {
	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for _, args := range [][]string{
		{"symbolic-ref", "--short", "refs/remotes/origin/HEAD"},
		{"rev-parse", "--abbrev-ref", "HEAD"},
	} {
		cmd := exec.CommandContext(cmdCtx, "git", args...)
		cmd.Dir = repoDir
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err == nil {
			b := strings.TrimPrefix(strings.TrimSpace(out.String()), "origin/")
			if b != "" && b != "HEAD" {
				return b
			}
		}
	}
	return "main"
}

func renderInitialAgentsMD(cfg *RepoConfig) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s — Repository Guidelines\n\n", cfg.Project.Name)
	if len(cfg.Project.Stack) > 0 {
		fmt.Fprintf(&b, "- **Stack:** %s\n", strings.Join(cfg.Project.Stack, ", "))
	}
	fmt.Fprintf(&b, "- **Config:** `%s`\n", ConfigRelPath)
	fmt.Fprintf(&b, "- **Architectural Memory:** `%s/`\n\n", cfg.Memory.IndexDir)
	b.WriteString("## Verification Gates\n")
	if len(cfg.Gates.Commands) == 0 {
		b.WriteString("- *(Configure real lint/test/build commands in `.bitrail/config.yaml`)*\n")
	} else {
		for _, g := range cfg.Gates.Commands {
			fmt.Fprintf(&b, "- **%s:** `%s`\n", g.Name, g.Cmd)
		}
	}
	return b.String()
}

func renderInitialArchMap(repoDir string, cfg *RepoConfig) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s — Architectural Map\n\n", cfg.Project.Name)
	b.WriteString("## Top-Level Structure\n")
	entries, err := os.ReadDir(repoDir)
	if err == nil {
		count := 0
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" {
				continue
			}
			kind := "file"
			if e.IsDir() {
				kind = "dir"
			}
			fmt.Fprintf(&b, "- `%s` (%s)\n", name, kind)
			count++
			if count >= 25 {
				break
			}
		}
	}
	return b.String()
}

func sanitizeProjectName(name string) string {
	clean := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range clean {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "repo"
	}
	return res
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
