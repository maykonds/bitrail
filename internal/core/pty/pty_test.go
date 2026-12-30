package pty

import (
	"bytes"
	"context"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStartReadAndWait(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var cfg StartConfig
	if runtime.GOOS == "windows" {
		cfg = StartConfig{Binary: "cmd.exe", Args: []string{"/C", "echo BITRAIL_PTY_OK"}, Cols: 80, Rows: 24}
	} else {
		cfg = StartConfig{Binary: "sh", Args: []string{"-c", "echo BITRAIL_PTY_OK"}, Cols: 80, Rows: 24}
	}

	proc, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("pty.Start: %v", err)
	}
	defer proc.Close()

	if err := proc.Resize(100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}

	var out bytes.Buffer
	doneRead := make(chan struct{})
	go func() {
		_, _ = io.Copy(&out, proc)
		close(doneRead)
	}()

	code, err := proc.Wait()
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	select {
	case <-doneRead:
	case <-time.After(2 * time.Second):
	}
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (out=%q)", code, out.String())
	}
	if !strings.Contains(out.String(), "BITRAIL_PTY_OK") {
		t.Fatalf("expected BITRAIL_PTY_OK in output, got %q", out.String())
	}
}

func TestPTYProvidesRealInteractiveTTY(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pyBin := "python"
	if runtime.GOOS != "windows" {
		pyBin = "python3"
	}
	proc, err := Start(ctx, StartConfig{
		Binary: pyBin,
		Args:   []string{"-c", "import sys, os; print('ISATTY:', sys.stdin.isatty(), sys.stdout.isatty(), 'SIZE:', os.get_terminal_size()); sys.stdout.flush()"},
		Cols:   95,
		Rows:   28,
	})
	if err != nil {
		t.Fatalf("pty.Start(python): %v", err)
	}
	defer proc.Close()

	var out bytes.Buffer
	doneRead := make(chan struct{})
	go func() {
		_, _ = io.Copy(&out, proc)
		close(doneRead)
	}()

	code, err := proc.Wait()
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	select {
	case <-doneRead:
	case <-time.After(2 * time.Second):
	}
	t.Logf("exit=%d raw=%q", code, out.String())
	if !strings.Contains(out.String(), "ISATTY: True True") {
		t.Fatalf("child did NOT receive a real interactive TTY! exit=%d out=%q", code, out.String())
	}
}

func TestPTYProvidesNodeJSInteractiveTTY(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	proc, err := Start(ctx, StartConfig{
		Binary: "node",
		Args:   []string{"-e", "console.log('NODE_TTY:', Boolean(process.stdin.isTTY), Boolean(process.stdout.isTTY), process.stdout.columns, process.stdout.rows)"},
		Cols:   104,
		Rows:   32,
	})
	if err != nil {
		t.Skipf("node not available: %v", err)
	}
	defer proc.Close()

	var out bytes.Buffer
	doneRead := make(chan struct{})
	go func() {
		_, _ = io.Copy(&out, proc)
		close(doneRead)
	}()
	code, err := proc.Wait()
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	select {
	case <-doneRead:
	case <-time.After(2 * time.Second):
	}
	t.Logf("node exit=%d raw=%q", code, out.String())
	if !strings.Contains(out.String(), "NODE_TTY: true true 104 32") {
		t.Fatalf("node did NOT see interactive TTY 104x32! out=%q", out.String())
	}
}
