package agents

import "testing"

func TestStreamAccumulatorTelemetryAndModelUsage(t *testing.T) {
	var acc StreamAccumulator
	acc.IngestLine(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}`)
	acc.IngestLine(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}`)
	acc.IngestLine(`{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`)
	acc.IngestLine(`{"type":"result","result":"hello","num_turns":2,"total_cost_usd":1.5,"usage":{"input_tokens":10,"output_tokens":200,"cache_read_input_tokens":5000,"cache_creation_input_tokens":1000,"reasoning_tokens":300},"modelUsage":{"claude-opus":{"inputTokens":10,"outputTokens":200,"cacheReadInputTokens":5000,"costUSD":1.5}}}`)

	if acc.TelemetryStatus() != TelemetryObserved {
		t.Fatalf("expected observed, got %q", acc.TelemetryStatus())
	}
	if acc.Usage().ReasoningTokens != 300 {
		t.Fatalf("expected reasoning_tokens=300, got %d", acc.Usage().ReasoningTokens)
	}
	if tc := acc.ToolCalls(); tc["Read"] != 2 {
		t.Fatalf("expected Read tool count 2, got %v", tc)
	}
	if mu := acc.ModelUsage(); mu["claude-opus"].CostUSD != 1.5 || mu["claude-opus"].CacheReadInputTokens != 5000 {
		t.Fatalf("unexpected modelUsage: %+v", mu)
	}

	var partial StreamAccumulator
	partial.IngestLine(`{"event":"result","result":{"response":"ok","usage":{"input_tokens":100,"output_tokens":50}}}`)
	if partial.TelemetryStatus() != TelemetryPartial {
		t.Fatalf("expected partial for agy usage, got %q", partial.TelemetryStatus())
	}

	var empty StreamAccumulator
	empty.IngestLine(`plain text`)
	if empty.TelemetryStatus() != TelemetryUnavailable {
		t.Fatalf("expected unavailable, got %q", empty.TelemetryStatus())
	}
}
