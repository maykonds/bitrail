//go:build unix

package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestShellCheckRunnerTimeoutKillsGrandchild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sh and kill -0")
	}
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	// The shell spawns a long-lived grandchild and waits for it: only a process-group
	// kill reaches the grandchild.
	cmd := "sleep 30 & echo $! > " + pidFile + "; echo started; wait"

	runner := ShellCheckRunner{MaxTailBytes: 2000}
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	start := time.Now()
	res := runner.RunCheck(ctx, t.TempDir(), cmd)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("check did not honour timeout, took %s", elapsed)
	}
	if res.ExitCode == 0 {
		t.Fatalf("timed out check must report non-zero exit, got %+v", res)
	}
	if !strings.Contains(res.OutputTail, "[timeout after 1s]") {
		t.Fatalf("expected timeout marker in tail, got %q", res.OutputTail)
	}

	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("grandchild pid file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		t.Fatalf("bad pid %q", data)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return // ESRCH: grandchild is gone.
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("grandchild %d survived the check timeout (orphan)", pid)
}

func TestShellCheckRunnerOwnTimeoutField(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sleep")
	}
	res := ShellCheckRunner{Timeout: 500 * time.Millisecond}.RunCheck(context.Background(), t.TempDir(), "sleep 10")
	if res.ExitCode != checkTimeoutExitCode || !strings.Contains(res.OutputTail, "[timeout after") {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestShellCheckRunnerBoundsLargeOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX head/tr")
	}
	const limit = 2000
	cmd := "head -c 2000000 /dev/zero | tr '\\0' 'a'; echo END; exit 3"
	res := ShellCheckRunner{MaxTailBytes: limit}.RunCheck(context.Background(), t.TempDir(), cmd)
	if res.ExitCode != 3 {
		t.Fatalf("expected exit 3, got %d", res.ExitCode)
	}
	if len(res.OutputTail) > limit {
		t.Fatalf("OutputTail len %d exceeds limit %d", len(res.OutputTail), limit)
	}
	if !strings.HasSuffix(res.OutputTail, "END") {
		t.Fatalf("expected tail to keep the end of the output, got suffix %q", res.OutputTail[len(res.OutputTail)-10:])
	}
}

func TestTailBufferRetainsOnlyTail(t *testing.T) {
	tb := newTailBuffer(8)
	for _, chunk := range []string{"abc", "defgh", "ij", "0123456789XYZ", "k"} {
		if _, err := tb.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
		if len(tb.buf) > 8 || cap(tb.buf) > 8 {
			t.Fatalf("buffer grew beyond max: len=%d cap=%d", len(tb.buf), cap(tb.buf))
		}
	}
	if got := tb.String(); got != "6789XYZk" {
		t.Fatalf("unexpected tail %q", got)
	}
}
