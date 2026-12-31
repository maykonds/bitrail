//go:build !windows

package proc

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func startToken(pid int) (string, bool) {
	if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return "", false
	}
	// Linux exposes the start time; elsewhere only the PID is checked.
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", true
	}
	stat := string(raw)
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(fields) < 20 {
		return "", true
	}
	return fields[19], true
}
