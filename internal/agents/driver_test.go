package agents

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestDriverForBinary(t *testing.T) {
	tests := []struct {
		binary   string
		wantName string
	}{
		{binary: "claude", wantName: "claude"},
		{binary: "claude.exe", wantName: "claude"},
		{binary: "CLAUDE.EXE", wantName: "claude"},
		{binary: "/usr/local/bin/claude", wantName: "claude"},
		{binary: filepath.Join("C:\\", "Tools", "claude.exe"), wantName: "claude"},
		{binary: "  agy  ", wantName: "agy"},
		{binary: "agy.exe", wantName: "agy"},
		{binary: filepath.Join("/opt", "agy", "AGY.EXE"), wantName: "agy"},
		{binary: "codex", wantName: "codex"},
		{binary: "codex.exe", wantName: "codex"},
		{binary: filepath.Join("D:\\", "bin", "codex.exe"), wantName: "codex"},
		{binary: "", wantName: "generic"},
		{binary: ".exe", wantName: "generic"},
		{binary: "custom-agent", wantName: "generic"},
		{binary: "/usr/bin/other.exe", wantName: "generic"},
	}

	for _, tc := range tests {
		drv := DriverForBinary(tc.binary)
		if drv.Name() != tc.wantName {
			t.Errorf("DriverForBinary(%q).Name() = %q, want %q", tc.binary, drv.Name(), tc.wantName)
		}
		if got, want := CapabilitiesForBinary(tc.binary), drv.Capabilities(); !reflect.DeepEqual(got, want) {
			t.Errorf("CapabilitiesForBinary(%q) != DriverForBinary(%q).Capabilities(): got %+v, want %+v", tc.binary, tc.binary, got, want)
		}
	}
}

func TestDriverCapabilities(t *testing.T) {
	claudeCaps := (claudeDriver{}).Capabilities()
	wantClaude := Capabilities{
		SupportsEffort:               true,
		EffortFlag:                   "--effort",
		SupportsJSONSchema:           true,
		JSONSchemaFlag:               "--json-schema",
		JSONSchemaRequiresFile:       false,
		SupportsMaxBudgetUSD:         true,
		SupportsNoSessionPersistence: true,
		NoSessionPersistenceFlag:     "--no-session-persistence",
	}
	if !reflect.DeepEqual(claudeCaps, wantClaude) {
		t.Fatalf("claude Capabilities = %+v, want %+v", claudeCaps, wantClaude)
	}

	agyCaps := (agyDriver{}).Capabilities()
	wantAgy := Capabilities{
		SupportsEffort:         true,
		EffortFlag:             "--effort",
		SupportsJSONSchema:     true,
		JSONSchemaFlag:         "--json-schema",
		JSONSchemaRequiresFile: false,
		SingleCommandShell:     true,
	}
	if !reflect.DeepEqual(agyCaps, wantAgy) {
		t.Fatalf("agy Capabilities = %+v, want %+v", agyCaps, wantAgy)
	}

	codexCaps := (codexDriver{}).Capabilities()
	wantCodex := Capabilities{
		SupportsJSONSchema:           true,
		JSONSchemaFlag:               "--output-schema",
		JSONSchemaRequiresFile:       true,
		SupportsNoSessionPersistence: true,
		NoSessionPersistenceFlag:     "--ephemeral",
	}
	if !reflect.DeepEqual(codexCaps, wantCodex) {
		t.Fatalf("codex Capabilities = %+v, want %+v", codexCaps, wantCodex)
	}

	if got := (genericDriver{}).Capabilities(); !reflect.DeepEqual(got, Capabilities{}) {
		t.Fatalf("generic Capabilities = %+v, want zero Capabilities", got)
	}
}

func mustUnmarshalObj(t *testing.T, line string) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		t.Fatalf("json.Unmarshal(%q): %v", line, err)
	}
	return obj
}

func TestClaudeDriverParseStreamObject(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	drv := claudeDriver{}

	// content_block_delta
	line := `{"type":"content_block_delta","delta":{"type":"text_delta","text":"hi "}}`
	ev, delta, final, usage, mu, ok := drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventText || ev.Text != "hi " || delta != "hi " || final != "" || usage != nil || mu != nil {
		t.Fatalf("content_block_delta unexpected: ok=%v ev=%+v delta=%q final=%q usage=%+v mu=%+v", ok, ev, delta, final, usage, mu)
	}

	// assistant text content array
	line = `{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`
	ev, delta, _, _, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventText || ev.Text != "hello" || delta != "hello" {
		t.Fatalf("assistant text unexpected: ok=%v ev=%+v delta=%q", ok, ev, delta)
	}

	// assistant tool_use content array
	line = `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}`
	ev, delta, _, _, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventTool || ev.Text != "Read" || delta != "" {
		t.Fatalf("assistant tool_use unexpected: ok=%v ev=%+v delta=%q", ok, ev, delta)
	}

	// result with text, usage, and modelUsage
	line = `{"type":"result","result":"done","num_turns":3,"total_cost_usd":0.42,"usage":{"input_tokens":10,"output_tokens":20},"modelUsage":{"claude-opus":{"inputTokens":10,"outputTokens":20,"costUSD":0.42}}}`
	ev, delta, final, usage, mu, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventSystem || final != "done" || delta != "" || usage == nil || usage.CostUSD != 0.42 || usage.NumTurns != 3 || mu["claude-opus"].OutputTokens != 20 {
		t.Fatalf("result unexpected: ok=%v ev=%+v final=%q usage=%+v mu=%+v", ok, ev, final, usage, mu)
	}

	// result usage-only
	line = `{"type":"result","num_turns":1,"total_cost_usd":0.1,"usage":{"input_tokens":5,"output_tokens":2}}`
	ev, _, final, usage, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventSystem || ev.Text != "result" || final != "" || usage == nil || usage.InputTokens != 5 {
		t.Fatalf("result usage-only unexpected: ok=%v ev=%+v final=%q usage=%+v", ok, ev, final, usage)
	}

	// unhandled envelope
	line = `{"type":"turn.completed","usage":{"input_tokens":1}}`
	if _, _, _, _, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line)); ok {
		t.Fatalf("expected claudeDriver to ignore codex turn.completed")
	}
}

func TestAgyDriverParseStreamObject(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	drv := agyDriver{}

	// init
	line := `{"event":"init","conversation_id":"c1"}`
	ev, delta, final, usage, _, ok := drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventSystem || ev.Text != "init" || delta != "" || final != "" || usage != nil {
		t.Fatalf("init unexpected: ok=%v ev=%+v", ok, ev)
	}

	// step_update text_delta
	line = `{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"chunk"}}`
	ev, delta, _, _, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventText || ev.Text != "chunk" || delta != "chunk" {
		t.Fatalf("step_update text_delta unexpected: ok=%v ev=%+v delta=%q", ok, ev, delta)
	}

	// step_update tool
	line = `{"event":"step_update","step_update":{"step_type":"tool","tool_name":"grep"}}`
	ev, _, _, _, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventTool || ev.Text != "grep" {
		t.Fatalf("step_update tool unexpected: ok=%v ev=%+v", ok, ev)
	}

	// result success with usage
	line = `{"event":"result","result":{"status":"SUCCESS","response":"ok","usage":{"input_tokens":100,"output_tokens":25}}}`
	ev, _, final, usage, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventSystem || final != "ok" || usage == nil || usage.InputTokens != 100 || usage.OutputTokens != 25 {
		t.Fatalf("result success unexpected: ok=%v ev=%+v final=%q usage=%+v", ok, ev, final, usage)
	}

	// result error
	line = `{"event":"result","result":{"status":"ERROR","error":"boom"}}`
	ev, _, final, _, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventStderr || ev.Text != "boom" || final != "" {
		t.Fatalf("result error unexpected: ok=%v ev=%+v final=%q", ok, ev, final)
	}

	// non-agy object
	line = `{"type":"assistant","text":"hi"}`
	if _, _, _, _, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line)); ok {
		t.Fatalf("expected agyDriver to ignore object without event field")
	}
}

func TestCodexDriverParseStreamObject(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	drv := codexDriver{}

	// thread.started & turn.started
	for _, evType := range []string{"thread.started", "turn.started"} {
		line := `{"type":"` + evType + `"}`
		ev, delta, final, usage, _, ok := drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
		if !ok || ev.Type != EventSystem || ev.Text != evType || delta != "" || final != "" || usage != nil {
			t.Fatalf("%s unexpected: ok=%v ev=%+v", evType, ok, ev)
		}
	}

	// item.completed agent_message
	line := `{"type":"item.completed","item":{"type":"agent_message","text":"codex out"}}`
	ev, delta, _, _, _, ok := drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventText || ev.Text != "codex out" || delta != "codex out\n" {
		t.Fatalf("item.completed agent_message unexpected: ok=%v ev=%+v delta=%q", ok, ev, delta)
	}

	// item.updated command_execution
	line = `{"type":"item.updated","item":{"type":"command_execution"}}`
	ev, delta, _, _, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventTool || ev.Text != "command_execution" || delta != "" {
		t.Fatalf("item.updated command_execution unexpected: ok=%v ev=%+v delta=%q", ok, ev, delta)
	}

	// turn.completed usage
	line = `{"type":"turn.completed","usage":{"input_tokens":50,"cached_input_tokens":20,"output_tokens":10}}`
	ev, _, _, usage, _, ok := drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line))
	if !ok || ev.Type != EventSystem || ev.Text != "turn.completed" || usage == nil || usage.InputTokens != 50 || usage.CacheReadInputTokens != 20 || usage.OutputTokens != 10 {
		t.Fatalf("turn.completed unexpected: ok=%v ev=%+v usage=%+v", ok, ev, usage)
	}

	// unhandled envelope
	line = `{"type":"assistant","text":"hi"}`
	if _, _, _, _, _, ok = drv.ParseStreamObject(now, line, mustUnmarshalObj(t, line)); ok {
		t.Fatalf("expected codexDriver to ignore claude assistant event")
	}
}

func TestParseStreamLinePreservesGenericFallbacks(t *testing.T) {
	// Generic text/delta/message/output
	ev, delta, _, _, _ := parseStreamLine(`{"type":"delta","delta":"abc"}`)
	if ev.Type != EventText || ev.Text != "abc" || delta != "abc" {
		t.Fatalf("generic delta unexpected: ev=%+v delta=%q", ev, delta)
	}

	// Generic tool_use
	ev, _, _, _, _ = parseStreamLine(`{"type":"tool_use","name":"bash"}`)
	if ev.Type != EventTool || ev.Text != "bash" {
		t.Fatalf("generic tool_use unexpected: ev=%+v", ev)
	}

	// Raw JSON payload without event or type stays EventText
	rawPayload := `{"schema_version":1,"status":"ready_for_spec"}`
	ev, delta, _, _, _ = parseStreamLine(rawPayload)
	if ev.Type != EventText || ev.Text != rawPayload || delta != rawPayload+"\n" {
		t.Fatalf("raw JSON contract payload unexpected: ev=%+v delta=%q", ev, delta)
	}

	// Plain text fallback
	ev, delta, _, _, _ = parseStreamLine("plain output line")
	if ev.Type != EventText || ev.Text != "plain output line" || delta != "plain output line\n" {
		t.Fatalf("plain text unexpected: ev=%+v delta=%q", ev, delta)
	}
}
