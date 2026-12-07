package agents

import "time"

type codexDriver struct{}

func (codexDriver) Name() string { return "codex" }

func (codexDriver) Capabilities() Capabilities {
	return Capabilities{
		SupportsJSONSchema:           true,
		JSONSchemaFlag:               "--output-schema",
		JSONSchemaRequiresFile:       true,
		SupportsNoSessionPersistence: true,
		NoSessionPersistenceFlag:     "--ephemeral",
	}
}

func (codexDriver) ParseStreamObject(now time.Time, line string, obj map[string]any) (StreamEvent, string, string, *Usage, map[string]ModelUsageEntry, bool) {
	evType, _ := obj["type"].(string)
	switch evType {
	case "turn.completed":
		// Codex --json: {"type":"turn.completed","usage":{"input_tokens":..,"cached_input_tokens":..,"output_tokens":..}}
		return StreamEvent{Timestamp: now, Type: EventSystem, Text: evType, Raw: line}, "", "", parseUsageObject(obj["usage"], nil), nil, true

	case "item.completed", "item.updated":
		// Codex --json format: {"type":"item.completed","item":{"type":"agent_message","text":"..."}}
		if item, ok := obj["item"].(map[string]any); ok {
			itemType, _ := item["type"].(string)
			if itemType == "agent_message" || itemType == "message" {
				if txt, ok := item["text"].(string); ok && txt != "" {
					return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt + "\n", "", nil, nil, true
				}
			}
			if itemType == "command_execution" || itemType == "tool_call" {
				return StreamEvent{Timestamp: now, Type: EventTool, Text: itemType, Raw: line}, "", "", nil, nil, true
			}
		}

	case "thread.started", "turn.started":
		return StreamEvent{Timestamp: now, Type: EventSystem, Text: evType, Raw: line}, "", "", nil, nil, true
	}
	return StreamEvent{}, "", "", nil, nil, false
}
