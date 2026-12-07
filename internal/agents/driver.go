package agents

import (
	"path/filepath"
	"strings"
	"time"
)

// Driver encapsulates provider-specific CLI capabilities and stream-json envelope parsing.
type Driver interface {
	Name() string
	Capabilities() Capabilities
	ParseStreamObject(now time.Time, line string, obj map[string]any) (ev StreamEvent, delta string, finalText string, usage *Usage, modelUsage map[string]ModelUsageEntry, handled bool)
}

var (
	_ Driver = claudeDriver{}
	_ Driver = agyDriver{}
	_ Driver = codexDriver{}
	_ Driver = genericDriver{}
)

type genericDriver struct{}

func (genericDriver) Name() string { return "generic" }

func (genericDriver) Capabilities() Capabilities { return Capabilities{} }

func (genericDriver) ParseStreamObject(now time.Time, line string, obj map[string]any) (StreamEvent, string, string, *Usage, map[string]ModelUsageEntry, bool) {
	evType, hasType := obj["type"].(string)
	if !hasType || evType == "" {
		return StreamEvent{}, "", "", nil, nil, false
	}

	switch evType {
	case "text", "delta", "message", "output":
		for _, key := range []string{"text", "delta", "content"} {
			if txt, ok := obj[key].(string); ok && txt != "" {
				return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, "", nil, nil, true
			}
		}

	case "tool_use", "tool_call", "tool_result":
		name, _ := obj["name"].(string)
		return StreamEvent{Timestamp: now, Type: EventTool, Text: name, Raw: line}, "", "", nil, nil, true

	case "system", "init":
		return StreamEvent{Timestamp: now, Type: EventSystem, Text: evType, Raw: line}, "", "", nil, nil, true
	}

	// Generic fallback for unknown JSON objects carrying a top-level text field.
	if txt, ok := obj["text"].(string); ok && txt != "" {
		return StreamEvent{Timestamp: now, Type: EventText, Text: txt, Raw: line}, txt, "", nil, nil, true
	}

	return StreamEvent{}, "", "", nil, nil, false
}

// DriverForBinary resolves the provider Driver for a local CLI binary path or name.
func DriverForBinary(binary string) Driver {
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(strings.TrimSpace(binary))), ".exe")
	switch base {
	case "claude":
		return claudeDriver{}
	case "agy":
		return agyDriver{}
	case "codex":
		return codexDriver{}
	default:
		return genericDriver{}
	}
}
