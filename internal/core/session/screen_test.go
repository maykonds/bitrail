package session

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestScreenRestoresOnlyCurrentFrame(t *testing.T) {
	s := newTerminalScreen(100, 24)
	defer s.Close()
	data := []byte("\x1b[?9001h\x1b[6nold menu\x1b[?1049h\x1b[?2004h\x1b[2J\x1b[H❯ No, exit\x1b[15;4HYes,\x1b[1CI\x1b[1Ctrust\x1b[1Cthis\x1b[1Cfolder\x1b[17;2HEnter\x1b[1Cto\x1b[1Cconfirm")
	var live bytes.Buffer
	for i := range data {
		live.Write(sanitizeHostPTYOutput(s.feed(data[i : i+1])))
	}
	if strings.Contains(live.String(), "?9001") || strings.Contains(live.String(), "?1049") {
		t.Fatalf("host modes leaked: %q", live.String())
	}
	if !claudeTrustPrompt(s.String()) {
		t.Fatalf("trust prompt missed: %q", s.String())
	}
	var out bytes.Buffer
	s.paint(&out)
	for _, want := range []string{"❯ No, exit", "Yes, I trust this folder", "\x1b[?2004h", "\x1b[17;18H"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in snapshot %q", want, out.String())
		}
	}
	for _, bad := range []string{"old menu", "\x1b[6n", "?9001"} {
		if strings.Contains(out.String(), bad) {
			t.Errorf("replayed %q", bad)
		}
	}
	s.feed([]byte("\x1b[H\x1b[2JTrabalhando…"))
	if claudeTrustPrompt(s.String()) || claudeTrustPrompt("The docs mention Yes, I trust this folder") {
		t.Fatal("stale trust prompt")
	}
}

func TestSessionExitClassification(t *testing.T) {
	now := time.Now()
	s := &ManagedSession{status: "running", interruptAt: now}
	if s.processResult(0, nil, now) != context.Canceled {
		t.Fatal("ignored graceful Ctrl+C exit")
	}
	if s.processResult(0, nil, now.Add(time.Minute)) != nil {
		t.Fatal("an interrupted turn cancelled the session")
	}
	s.interruptAt = time.Time{}
	winCtrlC := uint32(0xc000013a)
	for _, code := range []int{130, int(winCtrlC)} {
		if s.processResult(code, nil, now) != context.Canceled {
			t.Fatalf("missed interrupt %d", code)
		}
	}
	if s.processResult(1, nil, now) == nil || s.processResult(0, nil, now) != nil {
		t.Fatal("wrong process result")
	}
}

// Optional local reproduction using a raw BitRail session log. Never print
// the contents of the user's session or send terminal controls to stdout.
func TestRecordedTrustPrompt(t *testing.T) {
	path := os.Getenv("BITRAIL_TEST_TRUST_LOG")
	if path == "" {
		t.Skip("no recorded session supplied")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := newTerminalScreen(120, 32)
	defer s.Close()
	detected := false
	for len(data) > 0 {
		n := min(4096, len(data))
		if !detected {
			n = min(n, 64)
		}
		s.feed(data[:n])
		data = data[n:]
		if !detected && claudeTrustPrompt(s.String()) {
			detected = true
		}
	}
	if !detected || claudeTrustPrompt(s.String()) {
		t.Fatalf("detected=%t final=%t pending=%d", detected, claudeTrustPrompt(s.String()), len(s.pending))
	}
	if strings.Contains(s.String(), "/add-dir") {
		t.Fatal("stale slash menu after exit")
	}
}

func TestLiveAlternateScreenRestoresPrimary(t *testing.T) {
	child := newTerminalScreen(80, 24)
	host := newTerminalScreen(80, 24)
	defer child.Close()
	defer host.Close()
	var out bytes.Buffer
	for _, chunk := range []string{"primary\x1b[?1049hmenu", "\x1b[?1049l", "!"} {
		child.forward(&out, child.feed([]byte(chunk)))
		host.feed(out.Bytes())
		out.Reset()
	}
	if !strings.Contains(host.String(), "primary!") || host.CursorPosition() != child.CursorPosition() {
		t.Fatalf("host differs from PTY: %q", host.String())
	}
}

func TestWaitingWorkerHasPriority(t *testing.T) {
	m := NewManager(nil, nil, "", 0)
	older := &ManagedSession{status: "waiting_input"}
	newer := &ManagedSession{status: "running"}
	m.byDemand["cross"] = []*ManagedSession{older, newer}
	if got, _ := m.LatestForDemand("cross"); got != older {
		t.Fatal("could not reach trust prompt")
	}
	older.status = "running"
	if got, _ := m.LatestForDemand("cross"); got != newer {
		t.Fatal("latest worker should resume priority")
	}
	newer.status = "exited"
	if got, _ := m.LatestForDemand("cross"); got != older {
		t.Fatal("exited worker masks live PTY")
	}
}
