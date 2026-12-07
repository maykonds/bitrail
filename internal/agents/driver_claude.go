package agents

import (
	"strings"
	"time"
)

type claudeDriver struct{}

func (claudeDriver) Name() string { return "claude" }

func (claudeDriver) Capabilities() Capabilities {
	return Capabilities{
		SupportsEffort:               true,
		EffortFlag:                   "--effort",
		SupportsJSONSchema:           true,
		JSONSchemaFlag:               "--json-schema",
		JSONSchemaRequiresFile:       false,
		SupportsMaxBudgetUSD:         true,
		SupportsNoSessionPersistence: true,
		NoSessionPersistenceFlag:     "--no-session-persistence",
	}
}

func (claudeDriver) ParseStreamObject(now time.Time, line string, obj map[string]any) (StreamEvent, string, string, *Usage, map[string]ModelUsageEntry, bool) {
	evType, _ := obj["type"].(string)
	switch evType {
	case "content_block_delta":
		if d, ok := obj["delta"].(map[string]any); ok {
			if txt, ok := d["text"].(string); ok && txt != "" {
				return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, "", nil, nil, true
			}
		}

	case "assistant":
		// Claude stream-json assistant message: {"type":"assistant","message":{"content":[{"type":"text","text":"..."}]}}
		if msg, ok := obj["message"].(map[string]any); ok {
			if txt := extractContentArrayText(msg["content"]); txt != "" {
				return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, "", nil, nil, true
			}
			if toolName := extractContentArrayToolUse(msg["content"]); toolName != "" {
				return StreamEvent{Timestamp: now, Type: EventTool, Text: toolName, Raw: line}, "", "", nil, nil, true
			}
		}
		if txt, ok := obj["text"].(string); ok && txt != "" {
			return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, "", nil, nil, true
		}

	case "result":
		// Claude / generic final summary event:
		// {"type":"result","result":"...","num_turns":N,"total_cost_usd":X,"usage":{...},"modelUsage":{...}}
		usage := parseUsageObject(obj["usage"], obj)
		mu := parseModelUsageMap(obj["modelUsage"])
		if res, ok := obj["result"].(string); ok && res != "" {
			return StreamEvent{Timestamp: now, Type: EventSystem, Text: res, Raw: line}, "", res, usage, mu, true
		}
		if usage != nil || len(mu) > 0 {
			return StreamEvent{Timestamp: now, Type: EventSystem, Text: "result", Raw: line}, "", "", usage, mu, true
		}
	}
	return StreamEvent{}, "", "", nil, nil, false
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
