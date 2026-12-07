package agents

import (
	"encoding/json"
	"strings"
	"time"
)

// StreamAccumulator collects streamed text output from stream-json or plain-text lines
// without duplicating a final summary event when incremental text was already emitted.
type StreamAccumulator struct {
	streamed   strings.Builder
	final      string
	raw        strings.Builder
	usage      Usage
	toolCalls  map[string]int
	modelUsage map[string]ModelUsageEntry
}

// IngestLine parses one stdout line, updates the accumulator, and returns a StreamEvent.
func (a *StreamAccumulator) IngestLine(line string) StreamEvent {
	if a.raw.Len() > 0 {
		a.raw.WriteByte('\n')
	}
	a.raw.WriteString(line)

	ev, delta, finalText, usage, mu := parseStreamLine(line)
	if usage != nil {
		a.usage.Add(*usage)
	}
	if len(mu) > 0 {
		if a.modelUsage == nil {
			a.modelUsage = make(map[string]ModelUsageEntry, len(mu))
		}
		for k, v := range mu {
			cur := a.modelUsage[k]
			cur.InputTokens += v.InputTokens
			cur.OutputTokens += v.OutputTokens
			cur.CacheReadInputTokens += v.CacheReadInputTokens
			cur.CacheCreationInputTokens += v.CacheCreationInputTokens
			cur.CostUSD += v.CostUSD
			a.modelUsage[k] = cur
		}
	}
	if ev.Type == EventTool {
		if a.toolCalls == nil {
			a.toolCalls = make(map[string]int)
		}
		name := strings.TrimSpace(ev.Text)
		if name == "" {
			name = "unknown"
		}
		a.toolCalls[name]++
	}
	if delta != "" {
		a.streamed.WriteString(delta)
	}
	if finalText != "" {
		a.final = finalText
	}
	return ev
}

// Output returns the reconstructed assistant output text.
func (a *StreamAccumulator) Output() string {
	if a.streamed.Len() > 0 {
		return a.streamed.String()
	}
	return a.final
}

// Usage returns the token/cost telemetry reported by the CLI (zero when absent).
func (a *StreamAccumulator) Usage() Usage {
	u := a.usage
	u.Calls = 1
	return u
}

// ToolCalls returns a copy of observed tool invocation counts by tool name.
func (a *StreamAccumulator) ToolCalls() map[string]int {
	if len(a.toolCalls) == 0 {
		return nil
	}
	out := make(map[string]int, len(a.toolCalls))
	for k, v := range a.toolCalls {
		out[k] = v
	}
	return out
}

// ModelUsage returns a copy of per-model usage breakdown when reported by the CLI.
func (a *StreamAccumulator) ModelUsage() map[string]ModelUsageEntry {
	if len(a.modelUsage) == 0 {
		return nil
	}
	out := make(map[string]ModelUsageEntry, len(a.modelUsage))
	for k, v := range a.modelUsage {
		out[k] = v
	}
	return out
}

// TelemetryStatus classifies the completeness of the accumulated CLI telemetry.
func (a *StreamAccumulator) TelemetryStatus() string {
	u := a.usage
	hasTokens := u.InputTokens > 0 || u.OutputTokens > 0 || u.CacheReadInputTokens > 0 || u.CacheCreationInputTokens > 0
	if !hasTokens && u.CostUSD == 0 && u.NumTurns == 0 {
		return TelemetryUnavailable
	}
	if u.CostUSD > 0 || u.CacheReadInputTokens > 0 || u.NumTurns > 0 {
		return TelemetryObserved
	}
	return TelemetryPartial
}

// RawOutput returns the unmodified stdout stream joined by newlines.
func (a *StreamAccumulator) RawOutput() string {
	return a.raw.String()
}

// parseStreamLine parses stream-json events from claude, agy, or codex with plain-text fallback.
// The fourth value carries usage telemetry when the line is a final result/turn event.
func parseStreamLine(line string) (ev StreamEvent, delta string, finalText string, usage *Usage, modelUsage map[string]ModelUsageEntry) {
	now := time.Now().UTC()
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return StreamEvent{Timestamp: now, Type: EventRaw, Raw: line}, "", "", nil, nil
	}

	if !strings.HasPrefix(trimmed, "{") {
		return StreamEvent{Timestamp: now, Type: EventText, Text: line, Raw: line}, line + "\n", "", nil, nil
	}

	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		// Fallback to plain text when line is not valid JSON.
		return StreamEvent{Timestamp: now, Type: EventText, Text: line, Raw: line}, line + "\n", "", nil, nil
	}

	if ev, delta, final, usage, mu, ok := (agyDriver{}).ParseStreamObject(now, line, obj); ok {
		return ev, delta, final, usage, mu
	}

	evType, hasType := obj["type"].(string)
	if !hasType || evType == "" {
		// Not a stream-json protocol envelope (e.g. raw JSON contract payload): preserve as plain text.
		return StreamEvent{Timestamp: now, Type: EventText, Text: line, Raw: line}, line + "\n", "", nil, nil
	}

	for _, drv := range []Driver{claudeDriver{}, codexDriver{}, genericDriver{}} {
		if ev, delta, final, usage, mu, ok := drv.ParseStreamObject(now, line, obj); ok {
			return ev, delta, final, usage, mu
		}
	}

	return StreamEvent{Timestamp: now, Type: EventRaw, Raw: line}, "", "", nil, nil
}

// parseUsageObject reads token usage from a CLI "usage" object (claude/codex key names) and,
// when envelope is given, the claude result envelope fields total_cost_usd and num_turns.
// Returns nil when nothing is reported.
func parseUsageObject(raw any, envelope map[string]any) *Usage {
	var u Usage
	found := false
	num := func(m map[string]any, key string) (float64, bool) {
		v, ok := m[key].(float64)
		return v, ok
	}
	if m, ok := raw.(map[string]any); ok {
		if v, ok := num(m, "input_tokens"); ok {
			u.InputTokens, found = int64(v), true
		}
		if v, ok := num(m, "output_tokens"); ok {
			u.OutputTokens, found = int64(v), true
		}
		if v, ok := num(m, "cache_read_input_tokens"); ok {
			u.CacheReadInputTokens, found = int64(v), true
		} else if v, ok := num(m, "cached_input_tokens"); ok {
			u.CacheReadInputTokens, found = int64(v), true
		}
		if v, ok := num(m, "cache_creation_input_tokens"); ok {
			u.CacheCreationInputTokens, found = int64(v), true
		}
		for _, rk := range []string{"reasoning_tokens", "thinking_tokens", "thoughts_token_count"} {
			if v, ok := num(m, rk); ok {
				u.ReasoningTokens, found = int64(v), true
				break
			}
		}
	}
	if envelope != nil {
		if v, ok := num(envelope, "total_cost_usd"); ok {
			u.CostUSD, found = v, true
		}
		if v, ok := num(envelope, "num_turns"); ok {
			u.NumTurns, found = int(v), true
		}
	}
	if !found {
		return nil
	}
	return &u
}
