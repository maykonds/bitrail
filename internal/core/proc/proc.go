// Package proc identifies BitRail instances so one never treats another's demands as orphaned.
package proc

import (
	"os"
	"strconv"
	"strings"
)

// Token returns the identity token of the running process pid.
func Token(pid int) string {
	start, _ := startToken(pid)
	return strconv.Itoa(pid) + ":" + start
}

// Self returns the identity token ("pid:startedAt") of the current process.
func Self() string {
	return Token(os.Getpid())
}

// Alive reports whether the process that produced token is still running. The start
// time guards against the OS reusing a dead owner's PID.
func Alive(token string) bool {
	rawPID, start, ok := strings.Cut(token, ":")
	pid, err := strconv.Atoi(rawPID)
	if !ok || err != nil || pid <= 0 {
		return false
	}
	current, running := startToken(pid)
	return running && current == start
}
