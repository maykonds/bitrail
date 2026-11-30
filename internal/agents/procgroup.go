package agents

import "os/exec"

// ProcGroup is the exported, platform-agnostic handle over the isolated process group
// (Setpgid on Unix / Job Object on Windows) used by agent subprocesses. It lets other
// internal packages (e.g. the Gate 1 check runner) reuse the same zero-orphan isolation.
type ProcGroup struct {
	pg *procGroup
}

// ConfigureProcGroup must be called before cmd.Start to isolate the subprocess tree.
func ConfigureProcGroup(cmd *exec.Cmd) {
	configureProcGroup(cmd)
}

// AttachProcGroup must be called right after a successful cmd.Start.
func AttachProcGroup(cmd *exec.Cmd) *ProcGroup {
	return &ProcGroup{pg: attachProcGroup(cmd)}
}

// Kill terminates the entire process tree (-pgid on Unix / TerminateJobObject on Windows).
func (p *ProcGroup) Kill() error {
	if p == nil {
		return nil
	}
	return p.pg.Kill()
}

// Close releases platform resources associated with the group.
func (p *ProcGroup) Close() {
	if p == nil {
		return
	}
	p.pg.Close()
}
