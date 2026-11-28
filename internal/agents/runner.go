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
}

// AgentRunner abstracts headless execution of local CLIs (claude, agy, codex).
type AgentRunner interface {
	Name() string
	CheckBinary() (string, error)
	BuildArgs(req Request) (args []string, model string, err error)
	Run(ctx context.Context, req Request) (<-chan StreamEvent, <-chan Result)
}
