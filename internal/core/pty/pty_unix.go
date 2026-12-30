//go:build linux || darwin

package pty

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type unixPTY struct {
	cmd    *exec.Cmd
	master *os.File

	mu     sync.Mutex
	closed bool
}

func startPlatform(ctx context.Context, cfg StartConfig) (Process, error) {
	master, slave, err := openPTYPair()
	if err != nil {
		return nil, err
	}

	_ = setWinsize(master.Fd(), cfg.Cols, cfg.Rows)

	cmd := exec.Command(cfg.Binary, cfg.Args...)
	cmd.Dir = cfg.WorkDir
	if len(cfg.Env) > 0 {
		cmd.Env = cfg.Env
	}
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
	}

	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, fmt.Errorf("start %s in PTY: %w", cfg.Binary, err)
	}
	_ = slave.Close()

	p := &unixPTY{cmd: cmd, master: master}
	if ctx != nil {
		go func() {
			<-ctx.Done()
			_ = p.Terminate(2 * time.Second)
		}()
	}
	return p, nil
}

func (p *unixPTY) Read(b []byte) (int, error)  { return p.master.Read(b) }
func (p *unixPTY) Write(b []byte) (int, error) { return p.master.Write(b) }
func (p *unixPTY) IsConPTY() bool              { return false }
func (p *unixPTY) PID() int {
	if p.cmd != nil && p.cmd.Process != nil {
		return p.cmd.Process.Pid
	}
	return 0
}

func (p *unixPTY) Resize(cols, rows int) error {
	p.mu.Lock()
	closed := p.closed
	m := p.master
	p.mu.Unlock()
	if closed || m == nil {
		return nil
	}
	return setWinsize(m.Fd(), cols, rows)
}

// Terminate sends SIGTERM to the entire process group (-pgid), waits up to grace,
// then falls back to SIGKILL (RF-04).
func (p *unixPTY) Terminate(grace time.Duration) error {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return nil
	}
	if p.cmd == nil || p.cmd.Process == nil {
		return p.Close()
	}
	pid := p.cmd.Process.Pid
	pgid, err := syscall.Getpgid(pid)
	if err != nil || pgid <= 0 {
		pgid = pid
	}

	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	if grace > 0 {
		deadline := time.Now().Add(grace)
		for time.Now().Before(deadline) {
			if err := syscall.Kill(-pgid, 0); err != nil {
				return p.Close()
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	return p.Close()
}

func (p *unixPTY) Wait() (int, error) {
	if p.cmd == nil {
		return 0, nil
	}
	err := p.cmd.Wait()
	_ = p.Close()
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if status, ok := ee.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal()), nil
		}
		return ee.ExitCode(), nil
	}
	return -1, err
}

func (p *unixPTY) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	m := p.master
	// Keep the file pointer stable for concurrent reads during shutdown.
	p.mu.Unlock()
	if m != nil {
		return m.Close()
	}
	return nil
}

func setWinsize(fd uintptr, cols, rows int) error {
	ws := &unix.Winsize{
		Row: uint16(rows),
		Col: uint16(cols),
	}
	return unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, ws)
}

func openPTYPair() (master, slave *os.File, err error) {
	mfd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	master = os.NewFile(uintptr(mfd), "/dev/ptmx")

	slaveName, err := ptsnameAndUnlock(master.Fd())
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	sfd, err := unix.Open(slaveName, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("open pts %s: %w", slaveName, err)
	}
	return master, os.NewFile(uintptr(sfd), slaveName), nil
}
