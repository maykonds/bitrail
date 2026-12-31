package critic

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"bitrail/internal/adapters"
	"bitrail/internal/core/repo"
	"bitrail/internal/core/router"
	"bitrail/internal/core/worktree"
)

const defaultMaxDiffBytes = 96 * 1024

// Evidence holds strictly neutral, conversation-free artifacts inspected by the Blind Critic.
type Evidence struct {
	Objective    string
	ChangedFiles []worktree.ChangedFile
	DiffLines    int
	DiffExcerpt  string
	RulesMD      string
	AgentsMD     string
}

// Verdict represents the parsed outcome of an isolated Blind Critic review.
type Verdict struct {
	Approved  bool     `json:"approved"`
	RawOutput string   `json:"raw_output"`
	Findings  []string `json:"findings,omitempty"`
	DiffLines int      `json:"diff_lines"`
	Skipped   bool     `json:"skipped,omitempty"`
}

// Runner abstracts executing an isolated headless ExecSpec (injectable for deterministic tests).
type Runner interface {
	RunHeadless(ctx context.Context, spec *adapters.ExecSpec) (string, error)
}

// ExecRunner runs an isolated CLI subprocess with timeout.
type ExecRunner struct {
	Timeout time.Duration
}

func (r ExecRunner) RunHeadless(ctx context.Context, spec *adapters.ExecSpec) (string, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(rctx, spec.Binary, spec.Args...)
	cmd.Dir = spec.WorkDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if out == "" {
		out = strings.TrimSpace(stderr.String())
	}
	if err != nil {
		return out, fmt.Errorf("blind critic CLI %s failed: %w (%s)", spec.Binary, err, truncateStr(stderr.String(), 400))
	}
	return out, nil
}

// ShouldRun decides whether the Blind Critic must run based on plan, repo config, and actual diff size (RF-02).
func ShouldRun(plan *router.ExecutionPlan, cfg *repo.RepoConfig, diffLines int) bool {
	if plan == nil || plan.ReadOnly {
		return false
	}
	mode := "auto"
	threshold := 250
	if cfg != nil {
		if m := strings.ToLower(strings.TrimSpace(cfg.Routing.BlindCritic.Mode)); m != "" {
			mode = m
		}
		if cfg.Routing.BlindCritic.DiffLinesThreshold > 0 {
			threshold = cfg.Routing.BlindCritic.DiffLinesThreshold
		}
	}
	switch mode {
	case "off":
		return false
	case "always":
		return true
	default: // auto
		return plan.BlindCritic || diffLines >= threshold
	}
}

// CollectEvidence extracts neutral git diff + repo rules from workDir (zero conversation history).
func CollectEvidence(ctx context.Context, workDir, base, objective string, cfg *repo.RepoConfig) (*Evidence, error) {
	changed, err := worktree.ChangesSince(ctx, workDir, base)
	if err != nil {
		return nil, err
	}
	var exempt []string
	if cfg != nil {
		exempt = cfg.Worktree.ScopeExempt
	}
	kept, _ := worktree.SplitScopeExempt(changed, exempt)

	diffOut, diffLines := collectGitDiff(ctx, workDir, base, defaultMaxDiffBytes)
	ev := &Evidence{
		Objective:    strings.TrimSpace(objective),
		ChangedFiles: kept,
		DiffLines:    diffLines,
		DiffExcerpt:  diffOut,
		RulesMD:      readOptionalFile(filepath.Join(workDir, ".bitrail", "rules.md"), 8192),
		AgentsMD:     readOptionalFile(filepath.Join(workDir, "AGENTS.md"), 4096),
	}
	return ev, nil
}

// BuildBlindPrompt creates a strict confirmation-bias-free prompt for the isolated critic session.
func BuildBlindPrompt(ev *Evidence) string {
	var b strings.Builder
	b.WriteString("You are an isolated, read-only Blind Critic reviewing a change with ZERO prior conversation context.\n")
	b.WriteString("Inspect ONLY the objective, repository rules, and git diff below.\n")
	b.WriteString("Start your response with `Verdict: APPROVE` (zero BLOCKER/MAJOR) or `Verdict: REJECT` followed by concise [BLOCKER]/[MAJOR]/[MINOR] findings.\n\n")
	fmt.Fprintf(&b, "## Objective\n%s\n\n", ev.Objective)
	if ev.RulesMD != "" {
		fmt.Fprintf(&b, "## Repository Rules (.bitrail/rules.md)\n%s\n\n", ev.RulesMD)
	}
	if len(ev.ChangedFiles) > 0 {
		b.WriteString("## Changed Files\n")
		for _, f := range ev.ChangedFiles {
			fmt.Fprintf(&b, "- [%s] %s\n", f.Status, f.Path)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "## Git Diff (%d changed lines)\n```diff\n%s\n```\n", ev.DiffLines, ev.DiffExcerpt)
	return b.String()
}

var verdictRe = regexp.MustCompile(`(?im)^\s*(?:#+\s*)?verdict\s*:\s*(approve|reject)\b`)
var findingRe = regexp.MustCompile(`(?im)^\s*[-*]\s*\[(BLOCKER|MAJOR|MINOR)\].+$`)

// ParseVerdict extracts structured APPROVE/REJECT status and concrete findings from critic output.
func ParseVerdict(raw string, diffLines int) *Verdict {
	v := &Verdict{
		RawOutput: strings.TrimSpace(raw),
		DiffLines: diffLines,
	}
	if m := verdictRe.FindStringSubmatch(raw); len(m) >= 2 {
		v.Approved = strings.EqualFold(m[1], "APPROVE")
	} else {
		// Fail-safe: only auto-approve if explicitly approved or zero BLOCKER/MAJOR markers.
		low := strings.ToLower(raw)
		v.Approved = !strings.Contains(low, "reject") && !strings.Contains(low, "[blocker]") && !strings.Contains(low, "[major]")
	}
	for _, f := range findingRe.FindAllString(raw, -1) {
		v.Findings = append(v.Findings, strings.TrimSpace(f))
	}
	return v
}

// ReviewRequest configures an isolated Blind Critic pass.
type ReviewRequest struct {
	WorkDir   string
	Base      string // diff base; empty means only uncommitted changes
	Objective string
	Plan      *router.ExecutionPlan
	RepoCfg   *repo.RepoConfig
	Adapter   adapters.AgentAdapter
	Runner    Runner
}

// Review runs an isolated read-only Blind Critic session when triggered by policy or diff threshold.
func Review(ctx context.Context, req ReviewRequest) (*Verdict, error) {
	ev, err := CollectEvidence(ctx, req.WorkDir, req.Base, req.Objective, req.RepoCfg)
	if err != nil {
		return nil, fmt.Errorf("collect critic evidence: %w", err)
	}
	if !ShouldRun(req.Plan, req.RepoCfg, ev.DiffLines) {
		return &Verdict{Approved: true, DiffLines: ev.DiffLines, Skipped: true}, nil
	}
	if len(ev.ChangedFiles) == 0 && ev.DiffLines == 0 {
		return &Verdict{Approved: true, DiffLines: 0, Skipped: true}, nil
	}
	if req.Adapter == nil {
		return nil, fmt.Errorf("critic adapter is required")
	}

	tierHint := "strong"
	if req.Plan != nil && req.Plan.RoleTiers[router.RoleCritic] != "" {
		tierHint = req.Plan.RoleTiers[router.RoleCritic]
	}

	// Strict isolation: Headless=true, ReadOnly=true, ResumeSessionID="" (zero executor bias).
	spec, err := req.Adapter.BuildCommand(adapters.LaunchRequest{
		Role:            router.RoleCritic,
		TierHint:        tierHint,
		Lane:            router.LaneInspect,
		WorkDir:         req.WorkDir,
		Prompt:          BuildBlindPrompt(ev),
		ReadOnly:        true,
		Headless:        true,
		ResumeSessionID: "",
	})
	if err != nil {
		return nil, fmt.Errorf("build critic command: %w", err)
	}

	runner := req.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	raw, err := runner.RunHeadless(ctx, spec)
	if err != nil {
		return nil, err
	}
	return ParseVerdict(raw, ev.DiffLines), nil
}

func collectGitDiff(ctx context.Context, workDir, base string, maxBytes int) (string, int) {
	if base == "" {
		base = "HEAD"
	}
	cmd := exec.CommandContext(ctx, "git", "diff", base, "--", ".", ":!*lock*", ":!go.sum")
	cmd.Dir = workDir
	var out bytes.Buffer
	cmd.Stdout = &out
	_ = cmd.Run()
	raw := out.String()

	lines := 0
	for _, ln := range strings.Split(raw, "\n") {
		if (strings.HasPrefix(ln, "+") && !strings.HasPrefix(ln, "+++")) ||
			(strings.HasPrefix(ln, "-") && !strings.HasPrefix(ln, "---")) {
			lines++
		}
	}
	if len(raw) > maxBytes {
		raw = raw[:maxBytes] + "\n... [diff truncated to budget]\n"
	}
	return raw, lines
}

func readOptionalFile(path string, maxBytes int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > maxBytes {
		return string(data[:maxBytes])
	}
	return string(data)
}

func truncateStr(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
