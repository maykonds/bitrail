package agents

import (
	"context"
	"time"
)

// Role selects which model slot from config.yaml is used for a phase.
type Role string

const (
	RoleOrchestrator Role = "orchestrator"
	RoleExecutor     Role = "executor"
)

// Mode controls CLI permission flags (strict read-only before Execute).
type Mode string

const (
	ModeReadOnly Mode = "read_only"
	ModeExecute  Mode = "execute"
)

// StreamEventType classifies a streamed event emitted by an agent subprocess.
type StreamEventType string

const (
	EventText   StreamEventType = "text"
	EventTool   StreamEventType = "tool"
	EventSystem StreamEventType = "system"
	EventStderr StreamEventType = "stderr"
	EventRaw    StreamEventType = "raw"
)

// StreamEvent represents a single line or parsed JSON event streamed from the CLI.
type StreamEvent struct {
	Timestamp time.Time
	Type      StreamEventType
	Text      string
	Raw       string
}

// Request configures a single-shot headless (-p) invocation of a local agent CLI.
type Request struct {
	Prompt        string
	Role          Role
	Mode          Mode
	ModelOverride string
	// Effort optionally sets reasoning effort (low|medium|high|xhigh|max) when supported by the CLI.
	Effort string
	// Ephemeral requests non-persisted single-shot sessions when supported (--no-session-persistence / --ephemeral).
	Ephemeral bool
	WorkDir   string
	AddDirs   []string
	Timeout   time.Duration
	Env       []string
	// AllowedCommands are shell command prefixes pre-authorized in either mode (rendered via
	// the agent's allowed_tools_flag/format/encoding). ModeReadOnly callers must pass only
	// non-mutating commands. Ignored when the agent has no allow-rule mechanism.
	AllowedCommands []string
	// MaxBudgetUSD optionally bounds spend for a single invocation on CLIs that support it
	// natively (e.g. claude --max-budget-usd). <= 0 means unset.
	MaxBudgetUSD float64
	// JSONSchema optionally enforces native structured output on CLIs that support it
	// (--json-schema for claude/agy; --output-schema temp file for codex).
	JSONSchema string
	// JSONSchemaFile is populated automatically by CLIRunner.Run for CLIs requiring a file path.
	JSONSchemaFile string
}

// Usage aggregates token/cost telemetry reported by a CLI in its final stream events.
// Fields stay zero when the CLI does not report them (never estimated).
type Usage struct {
	InputTokens              int64
	OutputTokens             int64
	CacheReadInputTokens     int64
	CacheCreationInputTokens int64
	ReasoningTokens          int64
	CostUSD                  float64
	NumTurns                 int
	// Calls counts agent subprocess invocations that contributed to this usage.
	Calls int
}

// ModelUsageEntry captures per-model token/cost breakdown when reported by a CLI
// (e.g. Claude stream-json result.modelUsage, which includes internal subagents).
type ModelUsageEntry struct {
	InputTokens              int64   `json:"input_tokens,omitempty"`
	OutputTokens             int64   `json:"output_tokens,omitempty"`
	CacheReadInputTokens     int64   `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int64   `json:"cache_creation_input_tokens,omitempty"`
	CostUSD                  float64 `json:"cost_usd,omitempty"`
}

// TelemetryStatus classifies how complete the CLI-reported usage telemetry is.
const (
	TelemetryObserved    = "observed"
	TelemetryPartial     = "partial"
	TelemetryUnavailable = "unavailable"
)

// Add accumulates o into u.
func (u *Usage) Add(o Usage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheReadInputTokens += o.CacheReadInputTokens
	u.CacheCreationInputTokens += o.CacheCreationInputTokens
	u.ReasoningTokens += o.ReasoningTokens
	u.CostUSD += o.CostUSD
	u.NumTurns += o.NumTurns
	u.Calls += o.Calls
}

// Result summarizes the completed execution of a local agent subprocess.
type Result struct {
	Output    string
	RawOutput string
	Stderr    string
	ExitCode  int
	Duration  time.Duration
	Model     string
	TimedOut  bool
	Cancelled bool
	Err       error
	// PromptBytes is the exact byte length of Request.Prompt sent to stdin.
	PromptBytes int
	// ToolCalls counts observed tool invocations by tool name during the stream.
	ToolCalls map[string]int
	// ModelUsage holds per-model breakdown when reported by the CLI (e.g. Claude modelUsage).
	ModelUsage map[string]ModelUsageEntry
	// TelemetryStatus is "observed", "partial", or "unavailable".
	TelemetryStatus string
	// Usage is the telemetry of this call; for RunJSON it is the sum of all attempts.
	Usage Usage
	// RepairUsage is the portion of Usage spent on JSON repair retries (RunJSON only).
	RepairUsage Usage
}

// AgentRunner abstracts headless execution of local CLIs (claude, agy, codex).
type AgentRunner interface {
	Name() string
	CheckBinary() (string, error)
	BuildArgs(req Request) (args []string, model string, err error)
	Run(ctx context.Context, req Request) (<-chan StreamEvent, <-chan Result)
}
