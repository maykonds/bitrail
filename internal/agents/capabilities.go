package agents

import (
	"path/filepath"
	"strings"
)

// Capabilities describes verified CLI flags supported by a local agent binary.
// Never guess or invent flags; values here are derived from local CLI `--help` inspection.
type Capabilities struct {
	SupportsEffort               bool
	EffortFlag                   string
	SupportsJSONSchema           bool
	JSONSchemaFlag               string
	JSONSchemaRequiresFile       bool
	SupportsMaxBudgetUSD         bool
	SupportsNoSessionPersistence bool
	NoSessionPersistenceFlag     string
}

// CapabilitiesForBinary returns the verified capability set for a local agent CLI binary.
func CapabilitiesForBinary(binary string) Capabilities {
	switch strings.ToLower(filepath.Base(strings.TrimSpace(binary))) {
	case "claude":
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
	case "agy":
		return Capabilities{
			SupportsEffort:         true,
			EffortFlag:             "--effort",
			SupportsJSONSchema:     true,
			JSONSchemaFlag:         "--json-schema",
			JSONSchemaRequiresFile: false,
		}
	case "codex":
		return Capabilities{
			SupportsJSONSchema:           true,
			JSONSchemaFlag:               "--output-schema",
			JSONSchemaRequiresFile:       true,
			SupportsNoSessionPersistence: true,
			NoSessionPersistenceFlag:     "--ephemeral",
		}
	default:
		return Capabilities{}
	}
}
