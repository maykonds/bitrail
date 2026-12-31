package memory

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bitrail/internal/adapters"
	"bitrail/internal/core/repo"
	"bitrail/internal/core/router"
	"bitrail/internal/core/worktree"
)

// DiffImpact summarizes deterministic architectural impact signals from a finished demand (RF-06).
type DiffImpact struct {
	DiffStat      string   `json:"diff_stat"`
	ChangedFiles  []string `json:"changed_files"`
	NewFiles      []string `json:"new_files,omitempty"`
	Triggers      []string `json:"triggers,omitempty"`
	NeedsSync     bool     `json:"needs_sync"`
}

// LibrarianRunner abstracts isolated execution of the librarian role.
type LibrarianRunner interface {
	RunLibrarian(ctx context.Context, spec *adapters.ExecSpec) (string, error)
}

// ExecLibrarianRunner runs the librarian CLI in headless mode with a strict timeout.
type ExecLibrarianRunner struct {
	Timeout time.Duration
}

func (r ExecLibrarianRunner) RunLibrarian(ctx context.Context, spec *adapters.ExecSpec) (string, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(rctx, spec.Binary, spec.Args...)
	cmd.Dir = spec.WorkDir
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("librarian CLI %s failed: %w (%s)", spec.Binary, err, strings.TrimSpace(errBuf.String()))
	}
	return out.String(), nil
}

// AnalyzeDiff computes `git diff --stat` and checks deterministic architectural triggers (0 tokens).
func AnalyzeDiff(ctx context.Context, workDir, base string, cfg *repo.RepoConfig, isCross bool) (*DiffImpact, error) {
	stat, _ := worktree.DiffStat(ctx, workDir, base)
	changed, err := worktree.ChangesSince(ctx, workDir, base)
	if err != nil {
		return nil, err
	}
	var exempt []string
	var critPaths []string
	if cfg != nil {
		exempt = cfg.Worktree.ScopeExempt
		critPaths = cfg.Project.CriticalPaths
	}
	kept, _ := worktree.SplitScopeExempt(changed, exempt)

	imp := &DiffImpact{
		DiffStat: strings.TrimSpace(stat),
	}
	if isCross {
		imp.Triggers = append(imp.Triggers, "cross-repo shared contract demand")
	}

	for _, f := range kept {
		imp.ChangedFiles = append(imp.ChangedFiles, f.Path)
		if strings.Contains(f.Status, "A") || f.Status == "??" {
			imp.NewFiles = append(imp.NewFiles, f.Path)
		}
		if isArchitecturalFile(f.Path, critPaths) {
			imp.Triggers = append(imp.Triggers, "architectural/contract change: "+f.Path)
		}
	}
	if len(imp.NewFiles) >= 2 {
		imp.Triggers = append(imp.Triggers, fmt.Sprintf("%d new files/modules added", len(imp.NewFiles)))
	}
	if len(imp.ChangedFiles) >= 5 {
		imp.Triggers = append(imp.Triggers, fmt.Sprintf("%d files modified", len(imp.ChangedFiles)))
	}

	imp.NeedsSync = len(imp.Triggers) > 0
	return imp, nil
}

// BuildLibrarianPrompt scopes the librarian role strictly to repository memory & guideline files (RF-06).
func BuildLibrarianPrompt(demandID, objective string, cfg *repo.RepoConfig, imp *DiffImpact, crossContract string) string {
	guidelines := "AGENTS.md"
	memDir := ".bitrail/memory"
	if cfg != nil {
		if cfg.Memory.GuidelinesFile != "" {
			guidelines = cfg.Memory.GuidelinesFile
		}
		if cfg.Memory.IndexDir != "" {
			memDir = cfg.Memory.IndexDir
		}
	}

	var b strings.Builder
	b.WriteString("You are BitRail's `librarian` agent executing Post-Demand Memory Sync (RF-06).\n")
	fmt.Fprintf(&b, "STRICT SCOPE: Edit ONLY `%s`, `%s/**`, or `.bitrail/{context,rules,decisions,areas}/*`. NEVER modify source code.\n", guidelines, memDir)
	b.WriteString("Keep files concise and within memory line budgets. Record only durable architectural changes, module boundaries, API contracts, or legacy landmines.\n\n")
	fmt.Fprintf(&b, "## Demand %s\nObjective: %s\n\n", demandID, strings.TrimSpace(objective))
	fmt.Fprintf(&b, "## Triggers\n- %s\n\n", strings.Join(imp.Triggers, "\n- "))
	if imp.DiffStat != "" {
		fmt.Fprintf(&b, "## git diff --stat\n```\n%s\n```\n\n", imp.DiffStat)
	}
	if crossContract != "" {
		fmt.Fprintf(&b, "## Shared Cross-Repo Contract Summary\n%s\n", crossContract)
	}
	return b.String()
}

// PropagateCrossContract writes/updates the shared interface contract summary in EVERY involved
// repository's memory directory so changes appear in each branch's final diff before PR/merge (RF-06).
func PropagateCrossContract(workDirs map[string]string, cfgs map[string]*repo.RepoConfig, demandID, objective, contractSummary string) ([]string, error) {
	if len(workDirs) == 0 || strings.TrimSpace(contractSummary) == "" {
		return nil, nil
	}
	aliases := make([]string, 0, len(workDirs))
	for a := range workDirs {
		aliases = append(aliases, a)
	}
	sort.Strings(aliases)

	entry := fmt.Sprintf("\n## Demand `%s` (%s)\n- **Repositories:** %s\n- **Objective:** %s\n\n%s\n",
		demandID,
		time.Now().UTC().Format("2006-01-02"),
		"@"+strings.Join(aliases, ", @"),
		strings.TrimSpace(objective),
		strings.TrimSpace(contractSummary),
	)

	var updated []string
	for _, alias := range aliases {
		wd := workDirs[alias]
		memDir := ".bitrail/memory"
		if c := cfgs[alias]; c != nil && strings.TrimSpace(c.Memory.IndexDir) != "" {
			memDir = c.Memory.IndexDir
		}
		target := filepath.Join(wd, filepath.FromSlash(memDir), "cross-contracts.md")
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return updated, fmt.Errorf("mkdir %s: %w", filepath.Dir(target), err)
		}
		existing := "# Cross-Repository Contracts\n"
		if raw, err := os.ReadFile(target); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			existing = strings.TrimRight(string(raw), "\r\n") + "\n"
		}
		if err := os.WriteFile(target, []byte(existing+entry), 0o644); err != nil {
			return updated, fmt.Errorf("write %s: %w", target, err)
		}
		updated = append(updated, target)
	}
	return updated, nil
}

// SyncRequest configures RF-06 post-demand memory sync for a repository worktree.
type SyncRequest struct {
	DemandID      string
	Objective     string
	WorkDir       string
	Base          string // diff base; empty means only uncommitted changes
	RepoCfg       *repo.RepoConfig
	Plan          *router.ExecutionPlan
	Adapter       adapters.AgentAdapter
	Runner        LibrarianRunner
	CrossContract string
}

// SyncResult reports whether memory sync ran or was cleanly skipped (0 tokens).
type SyncResult struct {
	Impact    *DiffImpact `json:"impact"`
	Skipped   bool        `json:"skipped"`
	Output    string      `json:"output,omitempty"`
}

// Sync executes RF-06 post-demand memory sync if architectural impact was detected.
func Sync(ctx context.Context, req SyncRequest) (*SyncResult, error) {
	if req.Plan != nil && (!req.Plan.MemorySync || req.Plan.ReadOnly) {
		return &SyncResult{Skipped: true}, nil
	}
	isCross := req.Plan != nil && req.Plan.Lane == router.LaneCross
	imp, err := AnalyzeDiff(ctx, req.WorkDir, req.Base, req.RepoCfg, isCross)
	if err != nil {
		return nil, fmt.Errorf("analyze diff for memory sync: %w", err)
	}
	if !imp.NeedsSync {
		return &SyncResult{Impact: imp, Skipped: true}, nil
	}
	if req.Adapter == nil {
		return &SyncResult{Impact: imp, Skipped: true}, nil
	}

	tierHint := "fast"
	if req.Plan != nil && req.Plan.RoleTiers[router.RoleLibrarian] != "" {
		tierHint = req.Plan.RoleTiers[router.RoleLibrarian]
	}

	spec, err := req.Adapter.BuildCommand(adapters.LaunchRequest{
		Role:     router.RoleLibrarian,
		TierHint: tierHint,
		Lane:     router.LaneFast,
		WorkDir:  req.WorkDir,
		Prompt:   BuildLibrarianPrompt(req.DemandID, req.Objective, req.RepoCfg, imp, req.CrossContract),
		ReadOnly: false,
		Headless: true,
	})
	if err != nil {
		return nil, fmt.Errorf("build librarian command: %w", err)
	}

	runner := req.Runner
	if runner == nil {
		runner = ExecLibrarianRunner{}
	}
	out, err := runner.RunLibrarian(ctx, spec)
	if err != nil {
		return &SyncResult{Impact: imp}, err
	}
	return &SyncResult{Impact: imp, Skipped: false, Output: out}, nil
}

func isArchitecturalFile(relPath string, criticalGlobs []string) bool {
	norm := strings.ToLower(strings.ReplaceAll(relPath, "\\", "/"))
	base := path.Base(norm)
	switch base {
	case "go.mod", "package.json", "pubspec.yaml", "composer.json", "cargo.toml", "config.yaml", "schema.sql":
		return true
	}
	if strings.Contains(norm, "migrations/") || strings.Contains(norm, "openapi") || strings.Contains(norm, "proto/") || strings.HasSuffix(norm, ".proto") {
		return true
	}
	for _, g := range criticalGlobs {
		gn := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(g, "\\", "/"), "./"))
		if strings.HasSuffix(gn, "/**") {
			pref := strings.TrimSuffix(gn, "/**")
			if norm == pref || strings.HasPrefix(norm, pref+"/") {
				return true
			}
		} else if ok, _ := path.Match(gn, norm); ok {
			return true
		}
	}
	return false
}
