package session

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// terminalScreen mirrors the PTY independently of whether a host is attached.
// All operations except draining terminal replies run under ManagedSession.mu.
type terminalScreen struct {
	*vt.Emulator
	modes   map[ansi.Mode]bool
	pending []byte
}

func newTerminalScreen(cols, rows int) *terminalScreen {
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 36
	}
	s := &terminalScreen{Emulator: vt.NewEmulator(cols, rows), modes: make(map[ansi.Mode]bool)}
	s.SetScrollbackSize(1) // history already lives in the bounded ring and raw log
	s.SetCallbacks(vt.Callbacks{
		EnableMode: func(m ansi.Mode) {
			switch m {
			case ansi.ModeBracketedPaste, ansi.ModeCursorKeys, ansi.ModeFocusEvent, ansi.ModeMouseNormal, ansi.ModeMouseButtonEvent, ansi.ModeMouseAnyEvent, ansi.ModeMouseExtSgr:
				s.modes[m] = true
			}
		},
		DisableMode: func(m ansi.Mode) { delete(s.modes, m) },
	})
	// VT replies use an unbuffered pipe. The PTY pump handles queries separately.
	go io.Copy(io.Discard, s.Emulator)
	return s
}

// Preserve sequence boundaries at attach and detach, even if a ConPTY read
// splits a private mode switch or a UTF-8 code point.
func (s *terminalScreen) feed(chunk []byte) []byte {
	if len(s.pending) > 0 {
		chunk = append(s.pending, chunk...)
		s.pending = nil
	}
	for i := 0; i < len(chunk); {
		if chunk[i] >= utf8.RuneSelf && !utf8.FullRune(chunk[i:]) {
			s.pending = bytes.Clone(chunk[i:])
			chunk = chunk[:i]
			break
		}
		_, _, n, state := ansi.DecodeSequence(chunk[i:], 0, nil)
		if state != ansi.NormalState && len(chunk)-i < 65536 {
			s.pending = bytes.Clone(chunk[i:])
			chunk = chunk[:i]
			break
		}
		i += n
	}
	_, _ = s.Write(chunk)
	return chunk
}

func (s *terminalScreen) forward(out io.Writer, chunk []byte) {
	_, _ = out.Write(sanitizeHostPTYOutput(chunk))
	// The host remains in the attach buffer. Restore the child's primary
	// buffer and saved cursor when it leaves its own alternate screen.
	if bytes.Contains(chunk, []byte("\x1b[?1049l")) {
		s.paint(out)
	}
}

func (s *terminalScreen) paint(out io.Writer) {
	var frame strings.Builder
	frame.WriteString("\x1b[?25l\x1b[0m\x1b[2J\x1b[H")
	for m := range s.modes {
		frame.WriteString(ansi.SetMode(m))
	}
	// Explicit positions avoid an extra scroll on full-width lines.
	for i, line := range strings.Split(s.Render(), "\n") {
		if line != "" {
			fmt.Fprintf(&frame, "\x1b[%d;1H%s", i+1, line)
		}
	}
	pos := s.CursorPosition()
	fmt.Fprintf(&frame, "\x1b[0m\x1b[%d;%dH", pos.Y+1, pos.X+1)
	if !s.CursorHidden() {
		frame.WriteString("\x1b[?25h")
	}
	_, _ = io.WriteString(out, frame.String())
}

func claudeTrustPrompt(visible string) bool {
	compact := strings.ToLower(strings.Join(strings.Fields(visible), ""))
	return strings.Contains(compact, "doyoutrust") && strings.Contains(compact, "folder?") ||
		(strings.Contains(compact, "yes,itrustthisfolder") || strings.Contains(compact, "yes,itrustthisworkspace")) &&
			(strings.Contains(compact, "no,exit") || strings.Contains(compact, "entertoconfirm"))
}
