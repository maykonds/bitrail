package tui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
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

// AttachWaiting lets the foreground "run" command handle a native trust
// prompt. A redirected command cannot safely collect a human confirmation.
func AttachWaiting(cp *engine.ControlPlane, demandID string) error {
	sess, ok := cp.Sessions().LatestForDemand(demandID)
	if !ok || sess.Status() != "waiting_input" {
		return nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return fmt.Errorf("use um terminal interativo para confirmar a pasta no Claude")
	}
	for {
		if err := (&ptyAttachCommand{cp: cp, demandID: demandID}).Run(); err != nil {
			return err
		}
		// Unlike the cockpit, foreground run has no list to reattach from.
		// Do not wait for another event for the same unanswered question.
		sess, ok = cp.Sessions().LatestForDemand(demandID)
		if !ok || sess.Status() != "waiting_input" {
			return nil
		}
		fmt.Print("Confirmação pendente. Enter para reabrir o Claude ou q para cancelar a demanda. ")
		answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return err
		}
		if strings.EqualFold(strings.TrimSpace(answer), "q") {
			return cp.CancelDemand(demandID)
		}
	}
}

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

	sess, ok := c.cp.Sessions().LatestForDemand(c.demandID)
	if !ok || (sess.Status() != "running" && sess.Status() != "waiting_input") {
		return fmt.Errorf("nenhuma sessão ativa para %s", c.demandID)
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

	_, _ = fmt.Fprintf(out, "\x1b[?1049h\x1b[2J\x1b[H\x1b[38;5;117m[BitRail Attached: %s · Detach: Ctrl+\\ ou Ctrl+]]\x1b[0m\r\n", c.demandID)

	if cols > 0 && rows > 0 {
		_ = c.cp.Sessions().Resize(sess.ID, cols, rows)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if outFile, ok := out.(*os.File); ok && cols > 0 && rows > 0 {
		go func() {
			ticker := time.NewTicker(200 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					w, h, err := term.GetSize(int(outFile.Fd()))
					if err == nil && w > 0 && h > 0 && (w != cols || h != rows) {
						cols, rows = w, h
						_ = c.cp.Sessions().Resize(sess.ID, w, h)
					}
				}
			}
		}()
	}
	return c.cp.Sessions().Attach(ctx, sess.ID, in, out)
}
