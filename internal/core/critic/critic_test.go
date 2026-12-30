package critic

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"bitrail/internal/adapters"
	"bitrail/internal/core/repo"
	"bitrail/internal/core/router"
)

type captureCriticRunner struct {
	lastSpec *adapters.ExecSpec
	reply    string
}

func (c *captureCriticRunner) RunHeadless(_ context.Context, spec *adapters.ExecSpec) (string, error) {
	c.lastSpec = spec
	return c.reply, nil
}

func initCriticRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				_ = os.Chmod(p, 0o644)
			}
			return nil
		})
	})
	run := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "critic@bitrail.dev")
	run("config", "user.name", "BitRail Critic")
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	run("add", "main.go")
	run("commit", "-m", "init")
	return dir
}

func TestBlindCriticIsolationAndThresholdTrigger(t *testing.T) {
	dir := initCriticRepo(t)

	// Create a 12-line change and configure threshold=10 so auto-mode triggers Blind Critic even in fast lane.
	var sb strings.Builder
	sb.WriteString("package main\n")
	for i := 0; i < 12; i++ {
		sb.WriteString("// line\n")
	}
	sb.WriteString("func main() {}\n")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := repo.DefaultConfig("demo", []string{"go"})
	cfg.Routing.BlindCritic.Mode = "auto"
	cfg.Routing.BlindCritic.DiffLinesThreshold = 10

	plan := &router.ExecutionPlan{
		Lane:        router.LaneFast,
		BlindCritic: false, // off initially, must activate via diff_lines_threshold!
		RoleTiers:   map[router.LogicalRole]string{router.RoleCritic: "strong"},
	}

	runner := &captureCriticRunner{
		reply: "## Verdict: REJECT\n- [MAJOR] main.go:5 missing error check",
	}
	ad := adapters.NewClaudeAdapter(map[string]string{"strong_model": "opus", "strong_effort": "high"})

	v, err := Review(context.Background(), ReviewRequest{
		WorkDir:   dir,
		Objective: "add safe handler",
		Plan:      plan,
		RepoCfg:   cfg,
		Adapter:   ad,
		Runner:    runner,
	})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if v.Skipped || v.Approved || len(v.Findings) != 1 {
		t.Fatalf("expected REJECT verdict with 1 finding, got %+v", v)
	}
	if runner.lastSpec == nil || runner.lastSpec.Model != "opus" || runner.lastSpec.AssignedSession != "" {
		t.Fatalf("expected isolated strong session (no resume), got %+v", runner.lastSpec)
	}
}
