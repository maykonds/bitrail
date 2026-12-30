//go:build windows

package pty

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procCreatePseudoConsole     = modKernel32.NewProc("CreatePseudoConsole")
	procResizePseudoConsole     = modKernel32.NewProc("ResizePseudoConsole")
	procClosePseudoConsole      = modKernel32.NewProc("ClosePseudoConsole")
	procInitializeProcThreadAL  = modKernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttr    = modKernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttrLst = modKernel32.NewProc("DeleteProcThreadAttributeList")
)

const (
	procThreadAttributePseudoConsole = 0x00020016
	extendedStartupInfoPresent       = 0x00080000
	jobObjectExtendedLimitInfoClass  = 9
	jobObjectLimitKillOnJobClose     = 0x00002000
)

type startupInfoEx struct {
	StartupInfo   windows.StartupInfo
	AttributeList unsafe.Pointer
}

type winConPTY struct {
	hPC        windows.Handle
	inWrite    *os.File
	outRead    *os.File
	procHandle windows.Handle
	threadH    windows.Handle
	jobHandle  windows.Handle
	pid        int

	mu     sync.Mutex
	closed bool
	waited bool
	exit   int
	werr   error
}

func startPlatform(ctx context.Context, cfg StartConfig) (Process, error) {
	// Verify ConPTY APIs are available (Windows 10 1809+); fall back cleanly to pipe+JobObject if restricted.
	if err := procCreatePseudoConsole.Find(); err == nil {
		if p, err := startConPTY(ctx, cfg); err == nil {
			return p, nil
		}
	}
	return startPipeFallback(ctx, cfg)
}

func startConPTY(ctx context.Context, cfg StartConfig) (*winConPTY, error) {
	var inRead, inWrite, outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("create input pipe: %w", err)
	}
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		_ = windows.CloseHandle(inRead)
		_ = windows.CloseHandle(inWrite)
		return nil, fmt.Errorf("create output pipe: %w", err)
	}

	coord := uint32(uint16(cfg.Cols)) | (uint32(uint16(cfg.Rows)) << 16)
	var hPC windows.Handle
	hr, _, _ := procCreatePseudoConsole.Call(
		uintptr(coord),
		uintptr(inRead),
		uintptr(outWrite),
		0,
		uintptr(unsafe.Pointer(&hPC)),
	)
	// ConPTY duplicates the pipe ends it needs; close our copies of the child ends.
	_ = windows.CloseHandle(inRead)
	_ = windows.CloseHandle(outWrite)

	if hr != 0 || hPC == 0 {
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("CreatePseudoConsole failed: HRESULT 0x%x", hr)
	}

	var attrSize uintptr
	_, _, _ = procInitializeProcThreadAL.Call(0, 1, 0, uintptr(unsafe.Pointer(&attrSize)))
	attrBuf := make([]byte, attrSize)
	attrPtr := unsafe.Pointer(&attrBuf[0])

	r1, _, err := procInitializeProcThreadAL.Call(uintptr(attrPtr), 1, 0, uintptr(unsafe.Pointer(&attrSize)))
	if r1 == 0 {
		_, _, _ = procClosePseudoConsole.Call(uintptr(hPC))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("InitializeProcThreadAttributeList: %w", err)
	}
	defer procDeleteProcThreadAttrLst.Call(uintptr(attrPtr))

	r2, _, err := procUpdateProcThreadAttr.Call(
		uintptr(attrPtr),
		0,
		procThreadAttributePseudoConsole,
		uintptr(hPC),
		unsafe.Sizeof(hPC),
		0,
		0,
	)
	if r2 == 0 {
		_, _, _ = procClosePseudoConsole.Call(uintptr(hPC))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("UpdateProcThreadAttribute: %w", err)
	}

	binPath, err := exec.LookPath(cfg.Binary)
	if err != nil {
		binPath = cfg.Binary
	}
	cmdLine := buildWinCmdLine(binPath, cfg.Args)
	cmdLineUTF16, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		_, _, _ = procClosePseudoConsole.Call(uintptr(hPC))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, err
	}

	var dirPtr *uint16
	if strings.TrimSpace(cfg.WorkDir) != "" {
		dirPtr, err = windows.UTF16PtrFromString(cfg.WorkDir)
		if err != nil {
			_, _, _ = procClosePseudoConsole.Call(uintptr(hPC))
			_ = windows.CloseHandle(inWrite)
			_ = windows.CloseHandle(outRead)
			return nil, err
		}
	}

	var envBlock *uint16
	if len(cfg.Env) > 0 {
		envBlock = createUTF16EnvBlock(cfg.Env)
	}

	var si startupInfoEx
	si.StartupInfo.Cb = uint32(unsafe.Sizeof(si))
	si.StartupInfo.Flags = windows.STARTF_USESTDHANDLES
	si.AttributeList = attrPtr

	var pi windows.ProcessInformation
	flags := uint32(extendedStartupInfoPresent | windows.CREATE_UNICODE_ENVIRONMENT)
	err = windows.CreateProcess(
		nil,
		cmdLineUTF16,
		nil,
		nil,
		false,
		flags,
		envBlock,
		dirPtr,
		&si.StartupInfo,
		&pi,
	)
	if err != nil {
		_, _, _ = procClosePseudoConsole.Call(uintptr(hPC))
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("CreateProcess(%s): %w", cfg.Binary, err)
	}

	job := createKillOnCloseJob(pi.Process)

	p := &winConPTY{
		hPC:        hPC,
		inWrite:    os.NewFile(uintptr(inWrite), "conpty-in"),
		outRead:    os.NewFile(uintptr(outRead), "conpty-out"),
		procHandle: pi.Process,
		threadH:    pi.Thread,
		jobHandle:  job,
		pid:        int(pi.ProcessId),
	}

	if ctx != nil {
		go func() {
			<-ctx.Done()
			_ = p.Terminate(1500 * time.Millisecond)
		}()
	}
	return p, nil
}

func (p *winConPTY) Read(b []byte) (int, error)  { return p.outRead.Read(b) }
func (p *winConPTY) Write(b []byte) (int, error) { return p.inWrite.Write(b) }
func (p *winConPTY) PID() int                    { return p.pid }
func (p *winConPTY) IsConPTY() bool              { return true }

func (p *winConPTY) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	hPC := p.hPC
	if p.closed || hPC == 0 {
		return nil
	}
	if cols < 20 {
		cols = 20
	}
	if rows < 5 {
		rows = 5
	}
	coord := uint32(uint16(cols)) | (uint32(uint16(rows)) << 16)
	hr, _, _ := procResizePseudoConsole.Call(uintptr(hPC), uintptr(coord))
	if hr != 0 {
		return fmt.Errorf("ResizePseudoConsole: HRESULT 0x%x", hr)
	}
	return nil
}

func (p *winConPTY) Terminate(grace time.Duration) error {
	p.mu.Lock()
	job := p.jobHandle
	proc := p.procHandle
	p.mu.Unlock()

	// Try Ctrl+C into ConPTY first for graceful exit.
	if p.inWrite != nil {
		_, _ = p.inWrite.Write([]byte{0x03})
	}
	if grace > 0 && proc != 0 {
		ev, _ := windows.WaitForSingleObject(proc, uint32(grace.Milliseconds()))
		if ev == windows.WAIT_OBJECT_0 {
			return p.Close()
		}
	}
	if job != 0 {
		_ = windows.TerminateJobObject(job, 1)
	} else if proc != 0 {
		_ = windows.TerminateProcess(proc, 1)
	}
	return p.Close()
}

func (p *winConPTY) Wait() (int, error) {
	p.mu.Lock()
	if p.waited {
		code, err := p.exit, p.werr
		p.mu.Unlock()
		return code, err
	}
	proc := p.procHandle
	p.mu.Unlock()

	if proc == 0 {
		return 0, nil
	}
	_, err := windows.WaitForSingleObject(proc, windows.INFINITE)
	var code uint32
	if err == nil {
		err = windows.GetExitCodeProcess(proc, &code)
	}
	p.mu.Lock()
	p.waited = true
	p.exit = int(code)
	p.werr = err
	p.mu.Unlock()

	// Close only hPC (PseudoConsole) so ConPTY flushes all buffered output and delivers a clean EOF
	// on outRead; do NOT close outRead prematurely while the reader goroutine is draining it.
	p.mu.Lock()
	hPC := p.hPC
	p.hPC = 0
	p.mu.Unlock()
	if hPC != 0 {
		_, _, _ = procClosePseudoConsole.Call(uintptr(hPC))
	}
	return int(code), err
}

func (p *winConPTY) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	hPC := p.hPC
	p.hPC = 0
	job := p.jobHandle
	p.jobHandle = 0
	proc := p.procHandle
	p.procHandle = 0
	th := p.threadH
	p.threadH = 0
	p.mu.Unlock()

	if hPC != 0 {
		_, _, _ = procClosePseudoConsole.Call(uintptr(hPC))
	}
	if p.inWrite != nil {
		_ = p.inWrite.Close()
	}
	if p.outRead != nil {
		_ = p.outRead.Close()
	}
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
	if th != 0 {
		_ = windows.CloseHandle(th)
	}
	if proc != 0 {
		_ = windows.CloseHandle(proc)
	}
	return nil
}

func createKillOnCloseJob(procHandle windows.Handle) windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil || job == 0 {
		return 0
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	_, err = windows.SetInformationJobObject(
		job,
		jobObjectExtendedLimitInfoClass,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
}

func buildWinCmdLine(binary string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, syscall.EscapeArg(binary))
	for _, a := range args {
		parts = append(parts, syscall.EscapeArg(a))
	}
	return strings.Join(parts, " ")
}

func createUTF16EnvBlock(env []string) *uint16 {
	var buf []uint16
	for _, kv := range env {
		u, err := windows.UTF16FromString(kv)
		if err != nil {
			continue
		}
		buf = append(buf, u...)
	}
	buf = append(buf, 0)
	return &buf[0]
}

// pipeFallbackProcess guarantees deterministic execution even in locked-down Windows sandboxes
// where CreatePseudoConsole is blocked.
type pipeFallbackProcess struct {
	cmd       *exec.Cmd
	waitDone  chan struct{}
	waitErr   error
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	jobHandle windows.Handle
	mu        sync.Mutex
	closed    bool
}

func startPipeFallback(ctx context.Context, cfg StartConfig) (Process, error) {
	cmd := exec.CommandContext(ctx, cfg.Binary, cfg.Args...)
	cmd.Dir = cfg.WorkDir
	if len(cfg.Env) > 0 {
		cmd.Env = cfg.Env
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return nil, err
	}

	var job windows.Handle
	if h, err := windows.OpenProcess(windows.PROCESS_ALL_ACCESS, false, uint32(cmd.Process.Pid)); err == nil {
		job = createKillOnCloseJob(h)
		_ = windows.CloseHandle(h)
	}

	p := &pipeFallbackProcess{waitDone: make(chan struct{}), cmd: cmd, stdin: stdin, stdout: pr, jobHandle: job}
	go func() {
		p.waitErr = cmd.Wait()
		_ = pw.Close()
		close(p.waitDone)
	}()
	return p, nil
}

func (p *pipeFallbackProcess) Read(b []byte) (int, error)  { return p.stdout.Read(b) }
func (p *pipeFallbackProcess) Write(b []byte) (int, error) { return p.stdin.Write(b) }
func (p *pipeFallbackProcess) Resize(_, _ int) error       { return nil }
func (p *pipeFallbackProcess) IsConPTY() bool              { return false }
func (p *pipeFallbackProcess) PID() int {
	if p.cmd != nil && p.cmd.Process != nil {
		return p.cmd.Process.Pid
	}
	return 0
}
func (p *pipeFallbackProcess) Terminate(_ time.Duration) error {
	p.mu.Lock()
	job := p.jobHandle
	p.mu.Unlock()
	if job != 0 {
		_ = windows.TerminateJobObject(job, 1)
	} else if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	return p.Close()
}
func (p *pipeFallbackProcess) Wait() (int, error) {
	if p.cmd == nil {
		return 0, nil
	}
	<-p.waitDone
	err := p.waitErr
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	return -1, err
}
func (p *pipeFallbackProcess) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	job := p.jobHandle
	p.jobHandle = 0
	p.mu.Unlock()
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
	if p.stdout != nil {
		_ = p.stdout.Close()
	}
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
	return nil
}
