package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"koda/internal/agents"
	"koda/internal/config"
	"koda/internal/contracts"
	"koda/internal/store"
)

// EventType classifies events emitted by the deterministic FSM to CLI or TUI consumers.
type EventType string

const (
	EventStateChanged        EventType = "state_changed"
	EventAgentStream         EventType = "agent_stream"
	EventArtifactWritten     EventType = "artifact_written"
	EventAwaitingHuman       EventType = "awaiting_human"
	EventGate1Result         EventType = "gate1_result"
	EventReviewResult        EventType = "review_result"
	EventConsolidationResult EventType = "consolidation_result"
	EventDeliveryResult      EventType = "delivery_result"
	EventLog                 EventType = "log"
	EventError               EventType = "error"
)

// Event is a typed notification streamed over RunSession.Events() (no TUI coupling).
type Event struct {
	Timestamp     time.Time
	RunID         string
	Type          EventType
	State         store.RunState
	PrevState     store.RunState
	Phase         string
	Project       string
	Artifact      string
	Message       string
	Stream        *agents.StreamEvent
	Gate1         *contracts.Gate1Report
	Review        *contracts.ReviewReport
	Consolidation *contracts.ConsolidationReport
	Delivery      *contracts.DeliveryReport
	Err           error
}

// SpecDecision represents the human operator's decision at AWAITING_SPEC_APPROVAL.
type SpecDecision struct {
	// Action is "approve", "revise", or "cancel". If empty, Approved=true maps to "approve" and false to "cancel".
	Action   string
	Approved bool
	Feedback string
}

func (d SpecDecision) normalizedAction() string {
	switch strings.ToLower(strings.TrimSpace(d.Action)) {
	case "approve":
		return "approve"
	case "revise":
		return "revise"
	case "cancel":
		return "cancel"
	default:
		if d.Approved {
			return "approve"
		}
		return "cancel"
	}
}

// DeliveryDecision represents the human operator's choice at AWAITING_DELIVERY_APPROVAL.
type DeliveryDecision struct {
	// Strategy is one of "commit_push_pr", "commit_push", "commit_only", "discard".
	// Empty falls back to config.Delivery.DefaultStrategy.
	Strategy string
}

// CheckResult captures the outcome of a single deterministic Gate 1 verification command.
type CheckResult struct {
	ExitCode   int
	DurationMs int64
	OutputTail string
}

// CheckRunner executes deterministic Gate 1 verification commands in a repository directory.
type CheckRunner interface {
	RunCheck(ctx context.Context, workDir, command string) CheckResult
}

// ShellCheckRunner is the default CheckRunner backed by the local OS shell.
type ShellCheckRunner struct {
	MaxTailBytes int
}

// RunCheck executes command in workDir and returns its exit code, duration, and output tail.
func (s ShellCheckRunner) RunCheck(ctx context.Context, workDir, command string) CheckResult {
	start := time.Now()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	cmd.Dir = workDir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}

	maxTail := s.MaxTailBytes
	if maxTail <= 0 {
		maxTail = 2000
	}
	tail := strings.TrimSpace(out.String())
	if len(tail) > maxTail {
		tail = tail[len(tail)-maxTail:]
	}

	return CheckResult{
		ExitCode:   exitCode,
		DurationMs: time.Since(start).Milliseconds(),
		OutputTail: tail,
	}
}

// Dependencies wires external collaborators into the Engine.
type Dependencies struct {
	Config       *config.Config
	ProjectsFile *config.ProjectsFile
	Store        *store.Store
	HomeDir      string
	SkillsDir    string
	Runner       agents.AgentRunner
	CheckRunner  CheckRunner
	GHBinary     string
	PushFunc     func(ctx context.Context, workDir, branch string) error
}

// StartOptions configures a single FSM run.
type StartOptions struct {
	Prompt        string
	AgentOverride string
}

// ResumeOptions configures resuming an existing non-DONE run from its last persisted artifacts.
type ResumeOptions struct {
	RunID         string
	AgentOverride string
}

// Result is delivered on RunSession.Done() once the FSM reaches a terminal state.
type Result struct {
	RunID      string
	FinalState store.RunState
	Worktrees  map[string]string
	Delivery   *contracts.DeliveryReport
	Err        error
}
