package agents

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
	// SingleCommandShell: the CLI searches via its shell tool and auto-denies, in headless mode,
	// both unlisted commands and chained ones (pipes, `;`, `&&`) even when every segment is
	// allow-listed (agy's tool safety monitor). Read-only calls then get ReadOnlyCommands as
	// allow-rules and a one-command-per-call hint in the prompt.
	SingleCommandShell bool
}

// CapabilitiesForBinary returns the verified capability set for a local agent CLI binary.
func CapabilitiesForBinary(binary string) Capabilities {
	return DriverForBinary(binary).Capabilities()
}
