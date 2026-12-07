package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/store"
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
	EventUsage               EventType = "usage"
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
	// Usage carries the accumulated run total on EventUsage (Phase names the phase just billed).
	Usage *store.PhaseUsage
	// LegacyOversize carries the legacy slice-limit warning on EventAwaitingHuman (spec), if any.
	LegacyOversize string
	Err            error
}

// SpecDecision represents the human operator's decision at AWAITING_SPEC_APPROVAL.
type SpecDecision struct {
	// Action is "approve", "revise", or "cancel". If empty, Approved=true maps to "approve" and false to "cancel".
	Action   string
	Approved bool
	Feedback string
	// AllowOversize explicitly authorizes a legacy Spec that exceeds legacy.max_plan_files or legacy.max_areas (M25).
	AllowOversize bool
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
// Each check runs in an isolated process group (killed as a whole on timeout or
// cancellation) and only the last MaxTailBytes of combined output are kept in memory.
type ShellCheckRunner struct {
	MaxTailBytes int
	// Timeout optionally bounds a single check. The FSM additionally bounds every check
	// with guardrails.check_timeout_seconds through the context deadline.
	Timeout time.Duration
}

const (
	defaultCheckTailBytes = 2000
	checkTimeoutExitCode  = 124
)

// RunCheck executes command in workDir and returns its exit code, duration, and output tail.
func (s ShellCheckRunner) RunCheck(ctx context.Context, workDir, command string) CheckResult {
	start := time.Now()
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}

	maxTail := s.MaxTailBytes
	if maxTail <= 0 {
		maxTail = defaultCheckTailBytes
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", command)
	} else {
		cmd = exec.Command("sh", "-c", command)
	}
	cmd.Dir = workDir
	// Keep some slack over maxTail so trimming trailing whitespace still leaves a full tail.
	out := newTailBuffer(2 * maxTail)
	cmd.Stdout = out
	cmd.Stderr = out
	// A descendant that inherits the pipes must not hold Wait forever after the shell exits.
	cmd.WaitDelay = 2 * time.Second
	agents.ConfigureProcGroup(cmd)

	if err := cmd.Start(); err != nil {
		return CheckResult{
			ExitCode:   1,
			DurationMs: time.Since(start).Milliseconds(),
			OutputTail: truncateTail(err.Error(), maxTail),
		}
	}
	pg := agents.AttachProcGroup(cmd)
	defer pg.Close()

	doneWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = pg.Kill()
		case <-doneWatch:
		}
	}()

	err := cmd.Wait()
	close(doneWatch)
	// Reap any straggler left in the group (e.g. a backgrounded child): zero orphans.
	_ = pg.Kill()

	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}

	var marker string
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			exitCode = checkTimeoutExitCode
			limit := time.Since(start)
			if deadline, ok := ctx.Deadline(); ok {
				limit = deadline.Sub(start)
			}
			marker = fmt.Sprintf("[timeout after %ds]", int(limit.Round(time.Second).Seconds()))
		} else if exitCode == 0 || exitCode == -1 {
			exitCode = 1
		}
	} else if exitCode == -1 {
		exitCode = 1
	}

	tail := strings.TrimSpace(out.String())
	if marker != "" {
		budget := maxTail - len(marker) - 1
		if budget < 0 {
			budget = 0
		}
		tail = strings.TrimSpace(truncateTail(tail, budget) + "\n" + marker)
	} else {
		tail = truncateTail(tail, maxTail)
	}

	return CheckResult{
		ExitCode:   exitCode,
		DurationMs: time.Since(start).Milliseconds(),
		OutputTail: tail,
	}
}

func truncateTail(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}

// tailBuffer is an io.Writer that retains only the last max bytes written to it,
// bounding memory for checks that produce unbounded output.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func newTailBuffer(max int) *tailBuffer {
	if max <= 0 {
		max = defaultCheckTailBytes
	}
	return &tailBuffer{max: max, buf: make([]byte, 0, max)}
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	if n >= t.max {
		t.buf = append(t.buf[:0], p[n-t.max:]...)
		return n, nil
	}
	if overflow := len(t.buf) + n - t.max; overflow > 0 {
		copy(t.buf, t.buf[overflow:])
		t.buf = t.buf[:len(t.buf)-overflow]
	}
	t.buf = append(t.buf, p...)
	return n, nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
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
	// Locks serializes shared-resource work across concurrent runs of the process (one
	// table shared by every Engine; nil = package default).
	Locks *KeyedLocks
}

// StartOptions configures a single FSM run.
type StartOptions struct {
	Prompt        string
	AgentOverride string
	// Profile selects the execution profile: "inspect", "fast", "standard" (default), or "strict".
	Profile string
	// IntentMode selects intent preparation: "direct" (default, 0 tokens), "compile", or "deep".
	IntentMode string
	// PlanOnly stops the FSM after Spec approval (05-spec.md) without creating worktrees or executing.
	PlanOnly bool
	// AllowLegacyFast opts into FAST profile on legacy projects with a strict cap of LegacyFastMaxChangedFiles.
	AllowLegacyFast bool
}

// ResumeOptions configures resuming an existing non-DONE run from its last persisted artifacts.
type ResumeOptions struct {
	RunID         string
	AgentOverride string
	// Instructions are optional operator notes typed when resuming (e.g. how to unblock a
	// failed Gate 1 check). They are appended to resume-notes.md and injected into every
	// Executor prompt of the resumed session.
	Instructions string
}

// Result is delivered on RunSession.Done() once the FSM reaches a terminal state.
type Result struct {
	RunID      string
	FinalState store.RunState
	Worktrees  map[string]string
	Delivery   *contracts.DeliveryReport
	Err        error
}
