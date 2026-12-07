package agents

import (
	"strings"
	"testing"

	"bitrail/internal/config"
)

func TestBuildArgsEffortAndEphemeralByCapabilities(t *testing.T) {
	claude, _ := NewRunner("claude", config.AgentConfig{
		Binary:       "claude",
		Models:       config.AgentModelsConfig{Orchestrator: "opus", Executor: "sonnet"},
		HeadlessArgs: []string{"-p"},
		ModelFlag:    "--model",
		Modes:        config.AgentModesConfig{ReadOnly: []string{"--permission-mode", "plan"}},
	})
	args, _, err := claude.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly, Effort: "high", Ephemeral: true})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--effort high", "--no-session-persistence"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("claude missing %q in %q", want, joined)
		}
	}

	agy, _ := NewRunner("agy", config.AgentConfig{
		Binary:       "agy",
		Models:       config.AgentModelsConfig{Orchestrator: "gemini-4-neon-medium", Executor: "gemini-4-hydrogen-medium"},
		HeadlessArgs: []string{"--output-format", "stream-json"},
		ModelFlag:    "--model",
		Modes:        config.AgentModesConfig{ReadOnly: []string{"--mode", "plan"}},
	})
	agyArgs, _, err := agy.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly, Effort: "low", Ephemeral: true})
	if err != nil {
		t.Fatal(err)
	}
	agyJoined := strings.Join(agyArgs, " ")
	if !strings.Contains(agyJoined, "--effort low") {
		t.Fatalf("agy missing --effort low in %q", agyJoined)
	}
	if strings.Contains(agyJoined, "--no-session-persistence") || strings.Contains(agyJoined, "--ephemeral") {
		t.Fatalf("agy must not receive unsupported ephemeral flag: %q", agyJoined)
	}

	codex, _ := NewRunner("codex", config.AgentConfig{
		Binary:       "codex",
		Models:       config.AgentModelsConfig{Orchestrator: "gpt-astra", Executor: "sol"},
		HeadlessArgs: []string{"exec", "--json"},
		ModelFlag:    "-m",
		Modes:        config.AgentModesConfig{ReadOnly: []string{"--sandbox", "read-only"}},
	})
	codexArgs, _, err := codex.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly, Effort: "high", Ephemeral: true})
	if err != nil {
		t.Fatal(err)
	}
	codexJoined := strings.Join(codexArgs, " ")
	if !strings.Contains(codexJoined, "--ephemeral") {
		t.Fatalf("codex missing --ephemeral in %q", codexJoined)
	}
	if strings.Contains(codexJoined, "--effort") {
		t.Fatalf("codex must not receive unsupported --effort flag: %q", codexJoined)
	}
}
