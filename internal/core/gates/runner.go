package gates

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"bitrail/internal/core/bus"
	"bitrail/internal/core/repo"
	"bitrail/internal/store"
)

const (
	defaultMaxTailBytes = 2000
	defaultGateTimeout  = 5 * time.Minute
)

// CommandResult captures the outcome of one deterministic verification gate command.
type CommandResult struct {
	Name       string
	Command    string
	ExitCode   int
	DurationMs int64
	OutputTail string
}

// CommandRunner abstracts shell command execution for deterministic tests.
type CommandRunner interface {
	Run(ctx context.Context, workDir, command string) CommandResult
}

// ShellRunner executes verification gate commands inside a demand's worktree
// with bounded memory (tailBuffer) and timeout isolation.
type ShellRunner struct {
	Timeout      time.Duration
	MaxTailBytes int
}

// Run executes command in workDir and returns its exit code, duration, and relevant stderr/stdout tail.
func (s ShellRunner) Run(ctx context.Context, workDir, command string) CommandResult {
	start := time.Now()
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = defaultGateTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	maxTail := s.MaxTailBytes
	if maxTail <= 0 {
		maxTail = defaultMaxTailBytes
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(runCtx, "cmd.exe", "/C", command)
	} else {
		cmd = exec.CommandContext(runCtx, "sh", "-c", command)
	}
	cmd.Dir = workDir
	buf := newTailBuffer(maxTail * 2)
	cmd.Stdout = buf
	cmd.Stderr = buf

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			exitCode = 124
		} else {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				exitCode = ee.ExitCode()
			} else {
				exitCode = 1
			}
		}
	}

	tail := strings.TrimSpace(buf.String())
	if len(tail) > maxTail {
		tail = tail[len(tail)-maxTail:]
	}
	return CommandResult{
		Command:    command,
		ExitCode:   exitCode,
		DurationMs: time.Since(start).Milliseconds(),
		OutputTail: tail,
	}
}

// ResumeFunc injects a concise failure excerpt back into the agent session via session_id (RF-05).
type ResumeFunc func(ctx context.Context, attempt int, failureSummary string) error

// VerifyRequest configures the RF-05 Verification Gate loop with circuit breaker.
type VerifyRequest struct {
	DemandID   string
	WorkDir    string
	Commands   []repo.GateCommand
	MaxRetries int
	Runner     CommandRunner
	Store      *store.Store
	Bus        *bus.Bus
	ResumeFn   ResumeFunc
}

// VerifyOutcome summarizes the verification loop result.
type VerifyOutcome struct {
	Passed        bool
	CircuitBroken bool
	Attempts      int
	RetriesUsed   int
	LastFailures  []CommandResult
}

// VerifyAndRetry executes deterministic gates in workDir. On failure, it extracts the relevant
// error tail and invokes ResumeFn up to MaxRetries times; once exhausted, it trips the circuit breaker.
func VerifyAndRetry(ctx context.Context, req VerifyRequest) (*VerifyOutcome, error) {
	if len(req.Commands) == 0 {
		return &VerifyOutcome{Passed: true}, nil
	}
	runner := req.Runner
	if runner == nil {
		runner = ShellRunner{}
	}
	maxRetries := req.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}

	outcome := &VerifyOutcome{}
	for attempt := 1; attempt <= maxRetries+1; attempt++ {
		outcome.Attempts = attempt
		var failures []CommandResult

		for _, g := range req.Commands {
			if req.Bus != nil {
				req.Bus.Publish(bus.Event{
					Type:     bus.EventGateStarted,
					DemandID: req.DemandID,
					Phase:    string(store.PhaseVerifying),
					Message:  fmt.Sprintf("gate %s (attempt %d/%d): %s", g.Name, attempt, maxRetries+1, g.Cmd),
				})
			}

			res := runner.Run(ctx, req.WorkDir, g.Cmd)
			res.Name = g.Name
			if req.Store != nil && req.DemandID != "" {
				_ = req.Store.RecordGateRun(ctx, &store.GateRun{
					DemandID:   req.DemandID,
					Attempt:    attempt,
					GateName:   g.Name,
					Command:    g.Cmd,
					ExitCode:   res.ExitCode,
					DurationMs: res.DurationMs,
					OutputTail: res.OutputTail,
				})
			}
			if req.Bus != nil {
				req.Bus.Publish(bus.Event{
					Type:     bus.EventGateResult,
					DemandID: req.DemandID,
					Phase:    string(store.PhaseVerifying),
					Message:  fmt.Sprintf("gate %s exit=%d (%dms)", g.Name, res.ExitCode, res.DurationMs),
					Data:     map[string]any{"gate": g.Name, "exit_code": res.ExitCode, "attempt": attempt},
				})
			}
			if res.ExitCode != 0 {
				failures = append(failures, res)
			}
		}

		if len(failures) == 0 {
			outcome.Passed = true
			return outcome, nil
		}

		outcome.LastFailures = failures
		if attempt > maxRetries {
			outcome.CircuitBroken = true
			return outcome, nil
		}

		// Circuit breaker allows another retry: inject only concise failure excerpt into agent session.
		outcome.RetriesUsed++
		if req.ResumeFn == nil {
			outcome.CircuitBroken = true
			return outcome, nil
		}
		summary := FormatFailureSummary(attempt, maxRetries, failures)
		if err := req.ResumeFn(ctx, attempt, summary); err != nil {
			outcome.CircuitBroken = true
			return outcome, fmt.Errorf("gate retry resume attempt %d: %w", attempt, err)
		}
	}

	outcome.CircuitBroken = true
	return outcome, nil
}

// FormatFailureSummary builds a focused, token-efficient error excerpt for Resume injection.
func FormatFailureSummary(attempt, maxRetries int, failures []CommandResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "BitRail Verification Gate failed (retry %d/%d). Fix ONLY the reported failures below:\n\n", attempt, maxRetries)
	for _, f := range failures {
		fmt.Fprintf(&b, "### Gate `%s` (`%s`, exit %d)\n```\n%s\n```\n\n", f.Name, f.Command, f.ExitCode, f.OutputTail)
	}
	return b.String()
}

type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func newTailBuffer(max int) *tailBuffer {
	return &tailBuffer{max: max, buf: make([]byte, 0, min(max, 4096))}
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
