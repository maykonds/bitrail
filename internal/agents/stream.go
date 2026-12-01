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

	if agyEvent, ok := obj["event"].(string); ok && agyEvent != "" {
		ev, delta, final := parseAgyStreamEvent(now, line, agyEvent, obj)
		var usage *Usage
		if agyEvent == "result" {
			if res, ok := obj["result"].(map[string]any); ok {
				usage = parseUsageObject(res["usage"], nil)
			}
		}
		return ev, delta, final, usage, nil
	}

	evType, hasType := obj["type"].(string)
	if !hasType || evType == "" {
		// Not a stream-json protocol envelope (e.g. raw JSON contract payload): preserve as plain text.
		return StreamEvent{Timestamp: now, Type: EventText, Text: line, Raw: line}, line + "\n", "", nil, nil
	}

	switch evType {
	case "content_block_delta":
		if d, ok := obj["delta"].(map[string]any); ok {
			if txt, ok := d["text"].(string); ok && txt != "" {
				return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, "", nil, nil
			}
		}

	case "assistant":
		// Claude stream-json assistant message: {"type":"assistant","message":{"content":[{"type":"text","text":"..."}]}}
		if msg, ok := obj["message"].(map[string]any); ok {
			if txt := extractContentArrayText(msg["content"]); txt != "" {
				return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, "", nil, nil
			}
			if toolName := extractContentArrayToolUse(msg["content"]); toolName != "" {
				return StreamEvent{Timestamp: now, Type: EventTool, Text: toolName, Raw: line}, "", "", nil, nil
			}
		}
		if txt, ok := obj["text"].(string); ok && txt != "" {
			return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, "", nil, nil
		}

	case "result":
		// Claude / generic final summary event:
		// {"type":"result","result":"...","num_turns":N,"total_cost_usd":X,"usage":{...},"modelUsage":{...}}
		usage := parseUsageObject(obj["usage"], obj)
		mu := parseModelUsageMap(obj["modelUsage"])
		if res, ok := obj["result"].(string); ok && res != "" {
			return StreamEvent{Timestamp: now, Type: EventSystem, Text: res, Raw: line}, "", res, usage, mu
		}
		if usage != nil || len(mu) > 0 {
			return StreamEvent{Timestamp: now, Type: EventSystem, Text: "result", Raw: line}, "", "", usage, mu
		}

	case "turn.completed":
		// Codex --json: {"type":"turn.completed","usage":{"input_tokens":..,"cached_input_tokens":..,"output_tokens":..}}
		return StreamEvent{Timestamp: now, Type: EventSystem, Text: evType, Raw: line}, "", "", parseUsageObject(obj["usage"], nil), nil

	case "item.completed", "item.updated":
		// Codex --json format: {"type":"item.completed","item":{"type":"agent_message","text":"..."}}
		if item, ok := obj["item"].(map[string]any); ok {
			itemType, _ := item["type"].(string)
			if itemType == "agent_message" || itemType == "message" {
				if txt, ok := item["text"].(string); ok && txt != "" {
					return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt + "\n", "", nil, nil
				}
			}
			if itemType == "command_execution" || itemType == "tool_call" {
				return StreamEvent{Timestamp: now, Type: EventTool, Text: itemType, Raw: line}, "", "", nil, nil
			}
		}

	case "text", "delta", "message", "output":
		for _, key := range []string{"text", "delta", "content"} {
			if txt, ok := obj[key].(string); ok && txt != "" {
				return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, "", nil, nil
			}
		}

	case "tool_use", "tool_call", "tool_result":
		name, _ := obj["name"].(string)
		return StreamEvent{Timestamp: now, Type: EventTool, Text: name, Raw: line}, "", "", nil, nil

	case "system", "init", "thread.started", "turn.started":
		return StreamEvent{Timestamp: now, Type: EventSystem, Text: evType, Raw: line}, "", "", nil, nil
	}

	// Generic fallback for unknown JSON objects carrying a top-level text/content field.
	if txt, ok := obj["text"].(string); ok && txt != "" {
		return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, "", nil, nil
	}

	return StreamEvent{Timestamp: now, Type: EventRaw, Raw: line}, "", "", nil, nil
}

func parseAgyStreamEvent(now time.Time, line, agyEvent string, obj map[string]any) (StreamEvent, string, string) {
	switch agyEvent {
	case "init":
		return StreamEvent{Timestamp: now, Type: EventSystem, Text: "init", Raw: line}, "", ""

	case "step_update":
		if su, ok := obj["step_update"].(map[string]any); ok {
			if td, ok := su["text_delta"].(string); ok && td != "" {
				return StreamEvent{Timestamp: now, Type: EventText, Text: td, Raw: line}, td, ""
			}
			stepType, _ := su["step_type"].(string)
			if stepType != "" && stepType != "user_input" && stepType != "agent_response" {
				label := stepType
				if toolName, _ := su["tool_name"].(string); toolName != "" {
					label = toolName
				}
				return StreamEvent{Timestamp: now, Type: EventTool, Text: label, Raw: line}, "", ""
			}
			return StreamEvent{Timestamp: now, Type: EventSystem, Text: stepType, Raw: line}, "", ""
		}

	case "result":
		if res, ok := obj["result"].(map[string]any); ok {
			if status, _ := res["status"].(string); status == "ERROR" {
				if errMsg, _ := res["error"].(string); errMsg != "" {
					return StreamEvent{Timestamp: now, Type: EventStderr, Text: errMsg, Raw: line}, "", ""
				}
			}
			if resp, ok := res["response"].(string); ok && resp != "" {
				return StreamEvent{Timestamp: now, Type: EventSystem, Text: resp, Raw: line}, "", resp
			}
		}
		return StreamEvent{Timestamp: now, Type: EventSystem, Text: "result", Raw: line}, "", ""
	}
	return StreamEvent{Timestamp: now, Type: EventSystem, Text: agyEvent, Raw: line}, "", ""
}

func extractContentArrayText(raw any) string {
	arr, ok := raw.([]any)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, elem := range arr {
		m, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := m["type"].(string); t == "text" {
			if txt, ok := m["text"].(string); ok {
				b.WriteString(txt)
			}
		}
	}
	return b.String()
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

func extractContentArrayToolUse(raw any) string {
	arr, ok := raw.([]any)
	if !ok {
		return ""
	}
	for _, elem := range arr {
		m, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := m["type"].(string); t == "tool_use" {
			if name, _ := m["name"].(string); name != "" {
				return name
			}
		}
	}
	return ""
}

func parseModelUsageMap(raw any) map[string]ModelUsageEntry {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	out := make(map[string]ModelUsageEntry, len(m))
	for model, val := range m {
		entryMap, ok := val.(map[string]any)
		if !ok {
			continue
		}
		var e ModelUsageEntry
		if v, ok := entryMap["inputTokens"].(float64); ok {
			e.InputTokens = int64(v)
		}
		if v, ok := entryMap["outputTokens"].(float64); ok {
			e.OutputTokens = int64(v)
		}
		if v, ok := entryMap["cacheReadInputTokens"].(float64); ok {
			e.CacheReadInputTokens = int64(v)
		}
		if v, ok := entryMap["cacheCreationInputTokens"].(float64); ok {
			e.CacheCreationInputTokens = int64(v)
		}
		if v, ok := entryMap["costUSD"].(float64); ok {
			e.CostUSD = v
		}
		out[model] = e
	}
	return out
}
