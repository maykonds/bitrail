//go:build windows

package tui

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableVTOutput ensures ENABLE_VIRTUAL_TERMINAL_PROCESSING is active on the Windows stdout
// handle so ConPTY ANSI frames (Claude Code, agy, codex) render properly, returning a restore func.
func enableVTOutput(out *os.File) func() {
	if out == nil {
		return func() {}
	}
	h := windows.Handle(out.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return func() {}
	}
	want := mode | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING | windows.ENABLE_PROCESSED_OUTPUT | windows.DISABLE_NEWLINE_AUTO_RETURN
	if want == mode {
		return func() {}
	}
	if err := windows.SetConsoleMode(h, want); err != nil {
		return func() {}
	}
	return func() {
		_ = windows.SetConsoleMode(h, mode)
	}
}
