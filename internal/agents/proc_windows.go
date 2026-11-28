//go:build windows

package agents

import (
	"os/exec"
	"sync"
	"syscall"
	"unsafe"
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW     = kernel32.NewProc("CreateJobObjectW")
	procSetInfoJobObject     = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJob   = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject   = kernel32.NewProc("TerminateJobObject")
)

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x00002000
	processAllAccess                  = 0x001F0FFF
)

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type jobObjectExtendedLimitInfo struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type procGroup struct {
	mu  sync.Mutex
	cmd *exec.Cmd
	job syscall.Handle
}

// configureProcGroup places the subprocess in a new Windows process group.
func configureProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
}

// attachProcGroup assigns the started subprocess to a Windows Job Object with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE so the entire process tree is terminated together.
func attachProcGroup(cmd *exec.Cmd) *procGroup {
	pg := &procGroup{cmd: cmd}
	if cmd == nil || cmd.Process == nil {
		return pg
	}

	job, _, _ := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return pg
	}

	var info jobObjectExtendedLimitInfo
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	r, _, _ := procSetInfoJobObject.Call(
		job,
		uintptr(jobObjectExtendedLimitInformation),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r == 0 {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return pg
	}

	procHandle, err := syscall.OpenProcess(processAllAccess, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return pg
	}
	defer syscall.CloseHandle(procHandle)

	assigned, _, _ := procAssignProcessToJob.Call(job, uintptr(procHandle))
	if assigned == 0 {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return pg
	}

	pg.job = syscall.Handle(job)
	return pg
}

// Kill terminates every process in the Windows Job Object (zero orphans).
func (p *procGroup) Kill() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	job := p.job
	cmd := p.cmd
	p.mu.Unlock()

	if job != 0 {
		r, _, _ := procTerminateJobObject.Call(uintptr(job), 1)
		if r != 0 {
			return nil
		}
	}
	if cmd != nil && cmd.Process != nil {
		return cmd.Process.Kill()
	}
	return nil
}

// Close releases the Job Object handle (and ensures any remaining descendant is killed).
func (p *procGroup) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	job := p.job
	p.job = 0
	p.mu.Unlock()
	if job != 0 {
		_ = syscall.CloseHandle(job)
	}
}
