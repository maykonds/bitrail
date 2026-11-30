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
	WorkDir       string
	AddDirs       []string
	Timeout       time.Duration
	Env           []string
	// AllowedCommands are shell command prefixes pre-authorized in ModeExecute (rendered via
	// the agent's allowed_tools_flag/format). Ignored in ModeReadOnly or when unsupported.
	AllowedCommands []string
}

// Usage aggregates token/cost telemetry reported by a CLI in its final stream events.
// Fields stay zero when the CLI does not report them (never estimated).
type Usage struct {
	InputTokens              int64
	OutputTokens             int64
	CacheReadInputTokens     int64
	CacheCreationInputTokens int64
	CostUSD                  float64
	NumTurns                 int
	// Calls counts agent subprocess invocations that contributed to this usage.
	Calls int
}

// Add accumulates o into u.
func (u *Usage) Add(o Usage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheReadInputTokens += o.CacheReadInputTokens
	u.CacheCreationInputTokens += o.CacheCreationInputTokens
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
