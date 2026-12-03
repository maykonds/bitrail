package agents

import (
	"context"
	"strings"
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
	// non-mutating commands; when they pass none, ReadOnlyCommands is used. Ignored when the
	// agent has no allow-rule mechanism.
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

// ReadOnlyCommands are the shell command prefixes pre-authorized for read-only calls that do
// not pass their own AllowedCommands (on CLIs that search via the shell). Headless agents cannot prompt for permission, so
// without them agents that search via the shell (agy) get every call denied and the phase
// returns empty output. Deliberately excluded because they can write or execute: find
// (-delete/-exec), sed (-i), awk (system), sort/uniq/tree (output files), xargs.
var ReadOnlyCommands = []string{
	"ls", "cat", "head", "tail", "wc", "grep", "cut", "stat", "file", "pwd",
	"git grep", "git ls-files", "git log", "git show", "git blame", "git status",
}

// effectiveAllowedCommands returns req.AllowedCommands, or ReadOnlyCommands for a read-only
// request that passes none on a CLI that searches via the shell (caps.SingleCommandShell;
// claude's plan mode has native read/search tools and keeps its args unchanged). The bool
// reports whether the default list was injected.
func effectiveAllowedCommands(req Request, caps Capabilities) ([]string, bool) {
	if len(req.AllowedCommands) > 0 || !caps.SingleCommandShell || (req.Mode != "" && req.Mode != ModeReadOnly) {
		return req.AllowedCommands, false
	}
	return ReadOnlyCommands, true
}

// singleCommandShellHint tells agents whose CLI denies chained shell commands in headless mode
// (agy flags pipes/`;`/`&&` as unsafe and auto-denies them) how to use the pre-approved list.
func singleCommandShellHint(cmds []string) string {
	var b strings.Builder
	b.WriteString("\n\n---\n\n## Shell (headless, read-only)\n")
	b.WriteString("Run ONE simple command per shell call: no pipes, `;`, `&&`, redirections or subshells " +
		"(chained commands are auto-denied and the turn is wasted). Pre-approved prefixes:")
	for _, c := range cmds {
		b.WriteString(" `" + c + "`")
	}
	b.WriteString(". Prefer `git grep` / `git ls-files` over `find`; prefer built-in read/search tools when available.\n")
	return b.String()
}
