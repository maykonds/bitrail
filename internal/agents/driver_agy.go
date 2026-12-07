package agents

import "time"

type agyDriver struct{}

func (agyDriver) Name() string { return "agy" }

func (agyDriver) Capabilities() Capabilities {
	return Capabilities{
		SupportsEffort:         true,
		EffortFlag:             "--effort",
		SupportsJSONSchema:     true,
		JSONSchemaFlag:         "--json-schema",
		JSONSchemaRequiresFile: false,
		SingleCommandShell:     true,
	}
}

func (agyDriver) ParseStreamObject(now time.Time, line string, obj map[string]any) (StreamEvent, string, string, *Usage, map[string]ModelUsageEntry, bool) {
	agyEvent, ok := obj["event"].(string)
	if !ok || agyEvent == "" {
		return StreamEvent{}, "", "", nil, nil, false
	}
	ev, delta, final := parseAgyStreamEvent(now, line, agyEvent, obj)
	var usage *Usage
	if agyEvent == "result" {
		if res, ok := obj["result"].(map[string]any); ok {
			usage = parseUsageObject(res["usage"], nil)
		}
	}
	return ev, delta, final, usage, nil, true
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
