package agents

import (
	"strings"
	"testing"

	"bitrail/internal/config"
)

func TestBuildArgsNativeJSONSchema(t *testing.T) {
	schema := `{"type":"object"}`

	for _, name := range []string{"claude", "agy"} {
		r, _ := NewRunner(name, config.AgentConfig{
			Binary:       name,
			Models:       config.AgentModelsConfig{Orchestrator: "o", Executor: "e"},
			HeadlessArgs: []string{"-p"},
			ModelFlag:    "--model",
			Modes:        config.AgentModesConfig{ReadOnly: []string{"--mode", "plan"}},
		})
		args, _, err := r.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly, JSONSchema: schema})
		if err != nil {
			t.Fatalf("%s BuildArgs: %v", name, err)
		}
		if !strings.Contains(strings.Join(args, " "), "--json-schema "+schema) {
			t.Fatalf("%s missing --json-schema in %v", name, args)
		}
	}

	codex, _ := NewRunner("codex", config.AgentConfig{
		Binary:       "codex",
		Models:       config.AgentModelsConfig{Orchestrator: "o", Executor: "e"},
		HeadlessArgs: []string{"exec", "--json"},
		ModelFlag:    "-m",
		Modes:        config.AgentModesConfig{ReadOnly: []string{"--sandbox", "read-only"}},
	})
	args, _, err := codex.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly, JSONSchema: schema, JSONSchemaFile: "/tmp/s.json"})
	if err != nil {
		t.Fatalf("codex BuildArgs: %v", err)
	}
	if !strings.Contains(strings.Join(args, " "), "--output-schema /tmp/s.json") {
		t.Fatalf("codex missing --output-schema in %v", args)
	}
}
