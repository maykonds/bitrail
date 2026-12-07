package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"bitrail/internal/config"
)

const maxScannerLineBytes = 4 * 1024 * 1024 // 4 MiB per streamed line

// CLIRunner executes a local agent CLI (claude, agy, codex) in headless mode.
type CLIRunner struct {
	name string
	cfg  config.AgentConfig
}

// NewRunner constructs an AgentRunner from a named config.AgentConfig entry.
func NewRunner(name string, cfg config.AgentConfig) (*CLIRunner, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("agent name is required")
	}
	if strings.TrimSpace(cfg.Binary) == "" {
		return nil, fmt.Errorf("agent %q: binary is required", name)
	}
	return &CLIRunner{
		name: name,
		cfg:  cfg,
	}, nil
}

// Name returns the configured agent identifier (e.g. "claude", "agy", "codex").
func (r *CLIRunner) Name() string {
	return r.name
}

// CheckBinary verifies that the configured CLI binary exists in PATH or as a direct path.
func (r *CLIRunner) CheckBinary() (string, error) {
	path, err := exec.LookPath(r.cfg.Binary)
	if err != nil {
		return "", fmt.Errorf("agent %q binary %q not found: %w", r.name, r.cfg.Binary, err)
	}
	return path, nil
}

// BuildArgs constructs the CLI argument list from config.yaml, role, mode, and extra directories.
func (r *CLIRunner) BuildArgs(req Request) ([]string, string, error) {
	role := req.Role
	if role == "" {
		role = RoleOrchestrator
	}

	model := strings.TrimSpace(req.ModelOverride)
	if model == "" {
		switch role {
		case RoleOrchestrator:
			model = r.cfg.Models.Orchestrator
		case RoleExecutor:
			model = r.cfg.Models.Executor
		default:
			return nil, "", fmt.Errorf("invalid role %q", role)
		}
	}

	// Defense in depth: default to strict read_only if mode is omitted.
	mode := req.Mode
	if mode == "" {
		mode = ModeReadOnly
	}
	var modeArgs []string
	switch mode {
	case ModeReadOnly:
		modeArgs = r.cfg.Modes.ReadOnly
	case ModeExecute:
		modeArgs = r.cfg.Modes.Execute
	default:
		return nil, "", fmt.Errorf("invalid mode %q", mode)
	}

	args := make([]string, 0, len(r.cfg.HeadlessArgs)+len(modeArgs)+2+len(req.AddDirs)*2)
	args = append(args, r.cfg.HeadlessArgs...)

	caps := CapabilitiesForBinary(r.cfg.Binary)

	if r.cfg.ModelFlag != "" && model != "" {
		args = append(args, r.cfg.ModelFlag, model)
	}

	if effort := strings.ToLower(strings.TrimSpace(req.Effort)); effort != "" && caps.SupportsEffort {
		args = append(args, caps.EffortFlag, effort)
	}

	args = append(args, modeArgs...)

	// Pre-authorized commands apply in both modes; read-only callers pass only
	// non-mutating commands (e.g. INSPECT) and most pass none.
	allowed, _ := effectiveAllowedCommands(req, caps)
	args = append(args, r.allowedToolArgs(allowed)...)

	if req.MaxBudgetUSD > 0 && caps.SupportsMaxBudgetUSD {
		args = append(args, "--max-budget-usd", fmt.Sprintf("%.4f", req.MaxBudgetUSD))
	}

	if req.Ephemeral && caps.SupportsNoSessionPersistence {
		args = append(args, caps.NoSessionPersistenceFlag)
	}

	if schema := strings.TrimSpace(req.JSONSchema); schema != "" && caps.SupportsJSONSchema {
		if caps.JSONSchemaRequiresFile {
			if f := strings.TrimSpace(req.JSONSchemaFile); f != "" {
				args = append(args, caps.JSONSchemaFlag, f)
			}
		} else {
			args = append(args, caps.JSONSchemaFlag, schema)
		}
	}

	if r.cfg.AddDirFlag != "" {
		for _, dir := range req.AddDirs {
			trimmed := strings.TrimSpace(dir)
			if trimmed == "" {
				continue
			}
			args = append(args, r.cfg.AddDirFlag, trimmed)
		}
	}

	return args, model, nil
}

// allowedToolArgs renders cmds as `<flag> <rule>...` (one rule per argv element, deduped), or
// as `<flag> <settings JSON>` for the settings_json encoding. Commands that would break the
// rule syntax (parentheses, newlines) are skipped.
func (r *CLIRunner) allowedToolArgs(cmds []string) []string {
	flag, format, encoding := r.cfg.EffectiveAllowedTools()
	if flag == "" || len(cmds) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(cmds))
	var rules []string
	for _, c := range cmds {
		c = strings.Join(strings.Fields(c), " ")
		if c == "" || seen[c] || strings.ContainsAny(c, "()\n\r") {
			continue
		}
		seen[c] = true
		rules = append(rules, strings.ReplaceAll(format, "{cmd}", c))
	}
	if len(rules) == 0 {
		return nil
	}
	if encoding == config.AllowedToolsEncodingSettingsJSON {
		settings := map[string]any{"permissions": map[string]any{"allow": rules}}
		raw, err := json.Marshal(settings)
		if err != nil {
			return nil
		}
		return []string{flag, string(raw)}
	}
	return append([]string{flag}, rules...)
}

// Run spawns the CLI in an isolated process group, streams events, and returns the final Result.
func (r *CLIRunner) Run(ctx context.Context, req Request) (<-chan StreamEvent, <-chan Result) {
	events := make(chan StreamEvent, 64)
	resultCh := make(chan Result, 1)

	go func() {
		defer close(resultCh)
		start := time.Now()

		runCtx := ctx
		var cancel context.CancelFunc
		if req.Timeout > 0 {
			runCtx, cancel = context.WithTimeout(ctx, req.Timeout)
			defer cancel()
		}

		// Materialize JSON Schema to a temp file for CLIs whose flag requires a file path (e.g. codex).
		caps := CapabilitiesForBinary(r.cfg.Binary)
		if schema := strings.TrimSpace(req.JSONSchema); schema != "" && caps.SupportsJSONSchema && caps.JSONSchemaRequiresFile && strings.TrimSpace(req.JSONSchemaFile) == "" {
			tmp, tmpErr := os.CreateTemp("", "bitrail-schema-*.json")
			if tmpErr == nil {
				_, _ = tmp.WriteString(schema)
				_ = tmp.Close()
				req.JSONSchemaFile = tmp.Name()
				defer os.Remove(tmp.Name())
			}
		}

		args, model, err := r.BuildArgs(req)
		if err != nil {
			close(events)
			resultCh <- Result{Duration: time.Since(start), Err: err}
			return
		}

		cmd := exec.Command(r.cfg.Binary, args...)
		configureProcGroup(cmd)
		if req.WorkDir != "" {
			cmd.Dir = req.WorkDir
		}
		cmd.Env = append(SanitizeEnv(os.Environ()), req.Env...)
		prompt := req.Prompt
		if allowed, injected := effectiveAllowedCommands(req, caps); injected {
			if flag, _, _ := r.cfg.EffectiveAllowedTools(); flag != "" {
				prompt += singleCommandShellHint(allowed)
			}
		}
		cmd.Stdin = strings.NewReader(prompt)

		stdoutPipe, err := cmd.StdoutPipe()
		if err != nil {
			close(events)
			resultCh <- Result{Duration: time.Since(start), Model: model, Err: fmt.Errorf("stdout pipe: %w", err)}
			return
		}
		stderrPipe, err := cmd.StderrPipe()
		if err != nil {
			close(events)
			resultCh <- Result{Duration: time.Since(start), Model: model, Err: fmt.Errorf("stderr pipe: %w", err)}
			return
		}

		if err := cmd.Start(); err != nil {
			close(events)
			resultCh <- Result{Duration: time.Since(start), Model: model, Err: fmt.Errorf("start %s: %w", r.cfg.Binary, err)}
			return
		}
		pg := attachProcGroup(cmd)
		defer pg.Close()

		// Watch context cancellation/timeout and kill the entire process group (-pgid / Job Object).
		doneWatch := make(chan struct{})
		var termMu sync.Mutex
		var timedOut, cancelled bool
		go func() {
			select {
			case <-runCtx.Done():
				termMu.Lock()
				if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
					timedOut = true
				} else {
					cancelled = true
				}
				termMu.Unlock()
				_ = pg.Kill()
			case <-doneWatch:
			}
		}()

		var acc StreamAccumulator
		var stderrBuf strings.Builder
		var stdoutReadErr, stderrReadErr error
		var ioWG sync.WaitGroup
		ioWG.Add(2)

		go func() {
			defer ioWG.Done()
			stdoutReadErr = scanLines(stdoutPipe, func(line string) {
				ev := acc.IngestLine(line)
				select {
				case events <- ev:
				case <-runCtx.Done():
				}
			})
		}()

		go func() {
			defer ioWG.Done()
			stderrReadErr = scanLines(stderrPipe, func(line string) {
				if stderrBuf.Len() > 0 {
					stderrBuf.WriteByte('\n')
				}
				stderrBuf.WriteString(line)
				ev := StreamEvent{
					Timestamp: time.Now().UTC(),
					Type:      EventStderr,
					Text:      line,
					Raw:       line,
				}
				select {
				case events <- ev:
				case <-runCtx.Done():
				}
			})
		}()

		ioWG.Wait()
		for _, readErr := range []struct {
			name string
			err  error
		}{{"stdout", stdoutReadErr}, {"stderr", stderrReadErr}} {
			if readErr.err == nil {
				continue
			}
			if stderrBuf.Len() > 0 {
				stderrBuf.WriteByte('\n')
			}
			fmt.Fprintf(&stderrBuf, "bitrail: %s read error: %v", readErr.name, readErr.err)
		}
		waitErr := cmd.Wait()
		close(doneWatch)
		close(events)

		termMu.Lock()
		wasTimedOut := timedOut
		wasCancelled := cancelled
		termMu.Unlock()

		exitCode := 0
		if waitErr != nil {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				exitCode = exitErr.ExitCode()
			} else {
				exitCode = -1
			}
		}

		resErr := waitErr
		if wasTimedOut {
			resErr = fmt.Errorf("agent %q timed out after %s: %w", r.name, req.Timeout, context.DeadlineExceeded)
		} else if wasCancelled {
			resErr = fmt.Errorf("agent %q cancelled: %w", r.name, context.Canceled)
		}

		resultCh <- Result{
			Output:          acc.Output(),
			RawOutput:       acc.RawOutput(),
			Stderr:          stderrBuf.String(),
			ExitCode:        exitCode,
			Duration:        time.Since(start),
			Model:           model,
			TimedOut:        wasTimedOut,
			Cancelled:       wasCancelled,
			Err:             resErr,
			PromptBytes:     len(req.Prompt),
			ToolCalls:       acc.ToolCalls(),
			ModelUsage:      acc.ModelUsage(),
			TelemetryStatus: acc.TelemetryStatus(),
			Usage:           acc.Usage(),
		}
	}()

	return events, resultCh
}

// deniedEnvKeys lists high-risk non-CLI credential variables stripped from agent subprocess
// environments by default so secrets in the operator's shell are not leaked to agents.
var deniedEnvKeys = map[string]bool{
	"AWS_SECRET_ACCESS_KEY": true,
	"AWS_SESSION_TOKEN":     true,
	"DATABASE_URL":          true,
	"PGPASSWORD":            true,
	"MYSQL_PWD":             true,
	"REDIS_PASSWORD":        true,
	"GITHUB_TOKEN":          true,
	"GH_TOKEN":              true,
	"GITLAB_TOKEN":          true,
	"NPM_TOKEN":             true,
	"STRIPE_SECRET_KEY":     true,
	"SLACK_TOKEN":           true,
}

// SanitizeEnv returns a copy of env with high-risk non-CLI credential variables removed.
func SanitizeEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, _, ok := strings.Cut(kv, "=")
		if ok && deniedEnvKeys[strings.ToUpper(strings.TrimSpace(key))] {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// scanLines reads newline-delimited lines and NEVER stops draining r: lines longer than
// maxScannerLineBytes are truncated (with a "…[truncated N bytes]" suffix) and still emitted,
// so a huge line can never fill the pipe and block the subprocess. On a read error the rest
// of r is discarded and the error is returned (io.EOF is not an error).
func scanLines(r io.Reader, onLine func(string)) error {
	return scanLinesLimit(r, maxScannerLineBytes, onLine)
}

func scanLinesLimit(r io.Reader, maxLine int, onLine func(string)) error {
	br := bufio.NewReaderSize(r, 64*1024)
	line := make([]byte, 0, 4096)
	dropped := 0
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 {
			room := maxLine - len(line)
			if room < 0 {
				room = 0
			}
			take := len(chunk)
			if take > room {
				take = room
			}
			line = append(line, chunk[:take]...)
			dropped += len(chunk) - take
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err == nil || len(line) > 0 || dropped > 0 {
			if err == nil {
				// The line ended with '\n': strip it whether it was kept or dropped.
				if dropped > 0 {
					dropped--
				} else {
					line = line[:len(line)-1]
				}
			}
			text := string(line)
			if dropped > 0 {
				text += fmt.Sprintf("…[truncated %d bytes]", dropped)
			} else {
				text = strings.TrimSuffix(text, "\r")
			}
			onLine(text)
		}
		line = line[:0]
		dropped = 0
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			_, _ = io.Copy(io.Discard, r)
			return err
		}
	}
}
