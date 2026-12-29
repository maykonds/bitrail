package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/term"

	"bitrail/internal/core/engine"
)

// ptyAttachCommand implements tea.ExecCommand so Bubble Tea cleanly releases and restores
// the terminal (alt screen, raw mode, mouse tracking) around an interactive PTY attach/detach
// session without terminating the background child process (mitigates Risco 1).
type ptyAttachCommand struct {
	cp       *engine.ControlPlane
	demandID string
	stdin    io.Reader
	stdout   io.Writer
	stderr   io.Writer
}

func (c *ptyAttachCommand) SetStdin(r io.Reader)  { c.stdin = r }
func (c *ptyAttachCommand) SetStdout(w io.Writer) { c.stdout = w }
func (c *ptyAttachCommand) SetStderr(w io.Writer) { c.stderr = w }

func (c *ptyAttachCommand) Run() error {
	in := c.stdin
	if in == nil {
		in = os.Stdin
	}
	out := c.stdout
	if out == nil {
		out = os.Stdout
	}

	// Wait briefly if the demand is still allocating its worktree / spawning the PTY.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := c.cp.Sessions().LatestForDemand(c.demandID); ok {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// On Windows, GetConsoleScreenBufferInfo only succeeds on stdout (not stdin),
	// and stdout needs ENABLE_VIRTUAL_TERMINAL_PROCESSING to render ConPTY ANSI frames.
	cols, rows := 0, 0
	if outFile, ok := out.(*os.File); ok {
		restoreOut := enableVTOutput(outFile)
		defer restoreOut()
		if w, h, err := term.GetSize(int(outFile.Fd())); err == nil && w > 0 && h > 0 {
			cols, rows = w, h
		}
	}
	if inFile, ok := in.(*os.File); ok && term.IsTerminal(int(inFile.Fd())) {
		fd := int(inFile.Fd())
		if cols == 0 || rows == 0 {
			if w, h, err := term.GetSize(fd); err == nil && w > 0 && h > 0 {
				cols, rows = w, h
			}
		}
		if oldState, err := term.MakeRaw(fd); err == nil {
			defer term.Restore(fd, oldState)
		}
	}

	_, _ = fmt.Fprintf(out, "\x1b[2J\x1b[H\x1b[38;5;117m[BitRail Attached: %s · Detach: Ctrl+\\ ou Ctrl+]]\x1b[0m\r\n", c.demandID)

	// Resize nudge forces interactive full-screen CLIs (Claude Code / Ink / Bubble Tea)
	// to repaint their live screen immediately upon Attach.
	if cols > 20 && rows > 5 {
		_ = c.cp.ResizeSession(c.demandID, cols-1, rows)
		go func() {
			time.Sleep(40 * time.Millisecond)
			_ = c.cp.ResizeSession(c.demandID, cols, rows)
		}()
	}

	return c.cp.AttachSession(context.Background(), c.demandID, in, out)
}
