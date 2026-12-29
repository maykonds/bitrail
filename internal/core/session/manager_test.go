package session

import (
	"bytes"
	"context"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"bitrail/internal/core/bus"
)

func TestRingBufferBoundedAndTailLines(t *testing.T) {
	rb := NewRingBuffer(64)
	_, _ = rb.Write([]byte("\x1b[32mline1\x1b[0m\nline2\nline3\n"))
	lines := rb.TailLines(2)
	if len(lines) != 2 || lines[0] != "line2" || lines[1] != "line3" {
		t.Fatalf("unexpected tail lines: %+v", lines)
	}

	// Overflow test: must stay <= 64 bytes.
	_, _ = rb.Write([]byte(strings.Repeat("x", 200)))
	if len(rb.Snapshot()) != 64 {
		t.Fatalf("expected 64 bytes retained, got %d", len(rb.Snapshot()))
	}
}

func TestSessionAttachDetachWithoutKillingChild(t *testing.T) {
	evBus := bus.New()
	defer evBus.Close()

	logsDir := t.TempDir()
	mgr := NewManager(evBus, nil, logsDir, DefaultDetachByte)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var spec StartSpec
	if runtime.GOOS == "windows" {
		spec = StartSpec{
			DemandID: "d-pty",
			Role:     "executor",
			Agent:    "claude",
			Binary:   "python",
			Args:     []string{"-c", "import time; print('LIVE_START', flush=True); time.sleep(1.5); print('LIVE_END', flush=True)"},
		}
	} else {
		spec = StartSpec{
			DemandID: "d-pty",
			Role:     "executor",
			Agent:    "claude",
			Binary:   "sh",
			Args:     []string{"-c", "echo LIVE_START; sleep 1.5; echo LIVE_END"},
		}
	}

	sess, err := mgr.Start(ctx, spec)
	if err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}

	// Give the child a moment to emit LIVE_START while still running.
	time.Sleep(250 * time.Millisecond)

	// Attach, verify replay, then send Ctrl+\ (0x1c) to detach immediately.
	inR, inW := io.Pipe()
	defer inR.Close()
	defer inW.Close()
	var outBuf bytes.Buffer
	attachDone := make(chan error, 1)
	go func() {
		attachDone <- mgr.Attach(ctx, sess.ID, inR, &outBuf)
	}()

	time.Sleep(100 * time.Millisecond)
	go func() {
		_, _ = inW.Write([]byte{DefaultDetachByte})
		_ = inW.Close()
	}()

	select {
	case err := <-attachDone:
		if err != nil {
			t.Fatalf("Attach returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Attach did not detach on Ctrl+\\")
	}

	// Child must STILL be alive after detach and finish on its own with LIVE_END.
	select {
	case <-sess.Done():
	case <-time.After(6 * time.Second):
		_ = mgr.Kill(sess.ID)
		t.Fatal("background session did not complete after detach")
	}

	fullLog, err := os.ReadFile(sess.LogPath)
	if err != nil {
		t.Fatalf("read session log: %v", err)
	}
	if !strings.Contains(string(fullLog), "LIVE_START") || !strings.Contains(string(fullLog), "LIVE_END") {
		t.Fatalf("expected full background output in log, got %q", string(fullLog))
	}
	if !strings.Contains(outBuf.String(), SafeTerminalReset) {
		t.Fatalf("expected SafeTerminalReset sequence on detach")
	}
}

func TestSanitizeHostPTYOutputStripsWin32InputMode(t *testing.T) {
	raw := []byte("\x1b[?9001h\x1b[?1004hHELLO_CLAUDE\x1b[?9001l")
	clean := sanitizeHostPTYOutput(raw)
	if bytes.Contains(clean, []byte("?9001")) {
		t.Fatalf("Win32 Input Mode sequence leaked to host: %q", string(clean))
	}
	if !bytes.Contains(clean, []byte("HELLO_CLAUDE")) {
		t.Fatalf("content corrupted: %q", string(clean))
	}
}
