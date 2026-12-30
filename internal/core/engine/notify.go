package engine

import (
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
)

// Notifier dispatches non-intrusive alerts ONLY on terminal/attention states
// (done, awaiting_approval/needs_input, blocked) per RF-04.
type Notifier interface {
	Notify(title, message string)
}

// TerminalNotifier emits OSC 9 terminal alerts (Zellij / iTerm2 / Windows Terminal compatible)
// and best-effort desktop notify-send on Linux.
type TerminalNotifier struct {
	Out io.Writer
}

func (n TerminalNotifier) Notify(title, message string) {
	cleanTitle := strings.ReplaceAll(title, "\x07", "")
	cleanMsg := strings.ReplaceAll(message, "\x07", "")
	if n.Out != nil {
		_, _ = fmt.Fprintf(n.Out, "\x1b]9;%s: %s\x07", cleanTitle, cleanMsg)
	}
	if runtime.GOOS == "linux" {
		if bin, err := exec.LookPath("notify-send"); err == nil {
			_ = exec.Command(bin, cleanTitle, cleanMsg).Start()
		}
	}
}
