//go:build unix

package agents

import (
	"os/exec"
	"syscall"
)

type procGroup struct {
	cmd *exec.Cmd
}

// configureProcGroup isolates the subprocess in its own process group so cancellation
// or timeout terminates the entire tree with zero orphan processes.
func configureProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func attachProcGroup(cmd *exec.Cmd) *procGroup {
	return &procGroup{cmd: cmd}
}

// Kill sends SIGKILL to the entire process group (-pgid).
func (p *procGroup) Kill() error {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return nil
	}
	pid := p.cmd.Process.Pid
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid > 0 {
		return syscall.Kill(-pgid, syscall.SIGKILL)
	}
	return syscall.Kill(-pid, syscall.SIGKILL)
}

func (p *procGroup) Close() {}
