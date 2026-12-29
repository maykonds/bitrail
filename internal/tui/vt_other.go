//go:build !windows

package tui

import "os"

func enableVTOutput(_ *os.File) func() {
	return func() {}
}
