package pty

import (
	"context"
	"io"
	"time"
)

// StartConfig configures a PTY-backed child process.
type StartConfig struct {
	Binary  string
	Args    []string
	WorkDir string
	Env     []string
	Cols    int
	Rows    int
}

// Process represents a running child process attached to a pseudo-terminal
// (POSIX PTY on Unix, ConPTY on Windows) with isolated process-group termination.
type Process interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
	// Terminate performs a graceful shutdown (SIGTERM on Unix) followed by forced
	// process-group/Job-Object kill after grace elapses.
	Terminate(grace time.Duration) error
	Wait() (exitCode int, err error)
	PID() int
	IsConPTY() bool
}

// Start launches cfg in a platform-native PTY.
func Start(ctx context.Context, cfg StartConfig) (Process, error) {
	if cfg.Cols <= 0 {
		cfg.Cols = 120
	}
	if cfg.Rows <= 0 {
		cfg.Rows = 36
	}
	return startPlatform(ctx, cfg)
}
