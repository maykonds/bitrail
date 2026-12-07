package agents

import (
	"strings"
	"testing"

	"bitrail/internal/config"
)

func TestBuildArgsClaudeMaxBudgetUSD(t *testing.T) {
	claudeRunner, err := NewRunner("claude", config.AgentConfig{
		Binary:       "claude",
		Models:       config.AgentModelsConfig{Orchestrator: "opus", Executor: "sonnet"},
		HeadlessArgs: []string{"-p"},
		ModelFlag:    "--model",
		Modes:        config.AgentModesConfig{ReadOnly: []string{"--permission-mode", "plan"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	args, _, err := claudeRunner.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly, MaxBudgetUSD: 2.5})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--max-budget-usd 2.5000") {
		t.Fatalf("expected --max-budget-usd on claude, got %q", joined)
	}

	agyRunner, err := NewRunner("agy", config.AgentConfig{
		Binary:       "agy",
		Models:       config.AgentModelsConfig{Orchestrator: "neon", Executor: "hydrogen"},
		HeadlessArgs: []string{"--output-format", "stream-json"},
		ModelFlag:    "--model",
		Modes:        config.AgentModesConfig{ReadOnly: []string{"--mode", "plan"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	agyArgs, _, err := agyRunner.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly, MaxBudgetUSD: 2.5})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(agyArgs, " "), "--max-budget-usd") {
		t.Fatalf("did not expect --max-budget-usd on agy, got %v", agyArgs)
	}
}
