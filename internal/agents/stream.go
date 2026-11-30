package agents

import (
	"encoding/json"
	"strings"
	"time"
)

// StreamAccumulator collects streamed text output from stream-json or plain-text lines
// without duplicating a final summary event when incremental text was already emitted.
type StreamAccumulator struct {
	streamed strings.Builder
	final    string
	raw      strings.Builder
}

// IngestLine parses one stdout line, updates the accumulator, and returns a StreamEvent.
func (a *StreamAccumulator) IngestLine(line string) StreamEvent {
	if a.raw.Len() > 0 {
		a.raw.WriteByte('\n')
	}
	a.raw.WriteString(line)

	ev, delta, finalText := parseStreamLine(line)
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

// RawOutput returns the unmodified stdout stream joined by newlines.
func (a *StreamAccumulator) RawOutput() string {
	return a.raw.String()
}

// parseStreamLine parses stream-json events from claude, agy, or codex with plain-text fallback.
func parseStreamLine(line string) (ev StreamEvent, delta string, finalText string) {
	now := time.Now().UTC()
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return StreamEvent{Timestamp: now, Type: EventRaw, Raw: line}, "", ""
	}

	if !strings.HasPrefix(trimmed, "{") {
		return StreamEvent{Timestamp: now, Type: EventText, Text: line, Raw: line}, line + "\n", ""
	}

	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		// Fallback to plain text when line is not valid JSON.
		return StreamEvent{Timestamp: now, Type: EventText, Text: line, Raw: line}, line + "\n", ""
	}

	if agyEvent, ok := obj["event"].(string); ok && agyEvent != "" {
		return parseAgyStreamEvent(now, line, agyEvent, obj)
	}

	evType, hasType := obj["type"].(string)
	if !hasType || evType == "" {
		// Not a stream-json protocol envelope (e.g. raw JSON contract payload): preserve as plain text.
		return StreamEvent{Timestamp: now, Type: EventText, Text: line, Raw: line}, line + "\n", ""
	}

	switch evType {
	case "content_block_delta":
		if d, ok := obj["delta"].(map[string]any); ok {
			if txt, ok := d["text"].(string); ok && txt != "" {
				return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, ""
			}
		}

	case "assistant":
		// Claude stream-json assistant message: {"type":"assistant","message":{"content":[{"type":"text","text":"..."}]}}
		if msg, ok := obj["message"].(map[string]any); ok {
			if txt := extractContentArrayText(msg["content"]); txt != "" {
				return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, ""
			}
		}
		if txt, ok := obj["text"].(string); ok && txt != "" {
			return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, ""
		}

	case "result":
		// Claude / generic final summary event: {"type":"result","result":"..."}
		if res, ok := obj["result"].(string); ok && res != "" {
			return StreamEvent{Timestamp: now, Type: EventSystem, Text: res, Raw: line}, "", res
		}

	case "item.completed", "item.updated":
		// Codex --json format: {"type":"item.completed","item":{"type":"agent_message","text":"..."}}
		if item, ok := obj["item"].(map[string]any); ok {
			itemType, _ := item["type"].(string)
			if itemType == "agent_message" || itemType == "message" {
				if txt, ok := item["text"].(string); ok && txt != "" {
					return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt + "\n", ""
				}
			}
			if itemType == "command_execution" || itemType == "tool_call" {
				return StreamEvent{Timestamp: now, Type: EventTool, Text: itemType, Raw: line}, "", ""
			}
		}

	case "text", "delta", "message", "output":
		for _, key := range []string{"text", "delta", "content"} {
			if txt, ok := obj[key].(string); ok && txt != "" {
				return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, ""
			}
		}

	case "tool_use", "tool_call", "tool_result":
		name, _ := obj["name"].(string)
		return StreamEvent{Timestamp: now, Type: EventTool, Text: name, Raw: line}, "", ""

	case "system", "init", "thread.started", "turn.started", "turn.completed":
		return StreamEvent{Timestamp: now, Type: EventSystem, Text: evType, Raw: line}, "", ""
	}

	// Generic fallback for unknown JSON objects carrying a top-level text/content field.
	if txt, ok := obj["text"].(string); ok && txt != "" {
		return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, ""
	}

	return StreamEvent{Timestamp: now, Type: EventRaw, Raw: line}, "", ""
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
