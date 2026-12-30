package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/term"

	"bitrail/internal/adapters"
	"bitrail/internal/core/bus"
	"bitrail/internal/core/repo"
	"bitrail/internal/store"
)

type trustAdapter struct{ *adapters.ClaudeAdapter }

func (trustAdapter) BuildCommand(req adapters.LaunchRequest) (*adapters.ExecSpec, error) {
	exe, err := os.Executable()
	return &adapters.ExecSpec{Binary: exe, Args: []string{"-test.run=^TestTrustChild$", "--", "trust-child"}, AssignedSession: req.SessionID}, err
}

// Simulate Claude in a real PTY, including its successful exit on Ctrl+C.
func TestTrustChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "trust-child" {
		t.Skip("PTY helper")
	}
	state, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer term.Restore(int(os.Stdin.Fd()), state)
	fmt.Print("No, exit\r\nYes, I trust this folder\r\nEnter to confirm")
	var b [1]byte
	if _, err := io.ReadFull(os.Stdin, b[:]); err != nil || b[0] != '\r' {
		t.Fatal("missing Enter")
	}
	fmt.Print("\r\nWORKING\r\n")
	if _, err := io.ReadFull(os.Stdin, b[:]); err != nil || b[0] != 3 {
		t.Fatal("missing Ctrl+C")
	}
}

func TestTrustAttachAndInterruptSkipsVerification(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	root := initGitRepo(t)
	cfg := repo.DefaultConfig("demo", []string{"go"})
	cfg.Gates.Commands = []repo.GateCommand{{Name: "test", Cmd: "fake-test"}}
	if err := repo.SaveRepoConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	g, _ := repo.LoadGlobalConfig("/nonexistent")
	g.Projects["demo"] = root
	g.WorktreeBase = t.TempDir()
	reg := adapters.NewRegistry(g)
	reg.Register(trustAdapter{adapters.NewClaudeAdapter(nil)})
	gates := &failingGateRunner{failTimes: 10}
	cp, err := New(Options{Store: st, Adapters: reg, GlobalConfig: g, GateRunner: gates, LogsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	events, stop := cp.Bus().Subscribe(64)
	defer stop()
	d, err := cp.Submit(ctx, SubmitRequest{Prompt: "@demo redesign feature", Agent: "claude", AutoBootstrap: true, AutoApprove: true})
	if err != nil {
		t.Fatal(err)
	}
	defer cp.CleanupWorktree(context.Background(), d.ID, true)
	await := func(kind bus.EventType) {
		t.Helper()
		for {
			select {
			case ev := <-events:
				if ev.Type == kind {
					return
				}
				if ev.Type == bus.EventDemandFailed || ev.Type == bus.EventGateStarted {
					t.Fatalf("unexpected event: %+v", ev)
				}
			case <-ctx.Done():
				t.Fatalf("timeout waiting for %s, tail: %v", kind, cp.TailDemand(d.ID, 5))
			}
		}
	}
	await(bus.EventSessionNeedsInput)
	check := func(want bool) {
		t.Helper()
		row, err := cp.GetDemand(ctx, d.ID)
		if err != nil || row.NeedsInput != want {
			t.Fatalf("needs_input wanted %v, got %+v, %v", want, row, err)
		}
	}
	check(true)
	var out strings.Builder
	if err := cp.AttachSession(ctx, d.ID, strings.NewReader("\r\x1d"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "trust this folder") {
		t.Fatal("missing trust prompt on attach")
	}
	check(false)
	for !strings.Contains(strings.Join(cp.TailDemand(d.ID, 10), " "), "WORKING") {
		if ctx.Err() != nil {
			t.Fatal("worker did not receive Enter")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := cp.AttachSession(ctx, d.ID, strings.NewReader("\x03"), io.Discard); err != nil {
		t.Fatal(err)
	}
	await(bus.EventDemandCancelled)
	check(false)
	if d.Lane != "plan" {
		t.Fatalf("expected plan lane, got %s", d.Lane)
	}
	if gates.calls != 0 {
		t.Fatalf("interrupted worker ran %d gates", gates.calls)
	}

	// A resumed worker may itself be suspended on a trust question at shutdown.
	if err := cp.ResumeDemand(ctx, d.ID, 90, 25); err != nil {
		t.Fatal(err)
	}
	await(bus.EventSessionNeedsInput)
	check(true)
	cp.Shutdown()
	if cp.HasLiveSession(d.ID) {
		t.Fatal("shutdown left a live PTY")
	}
	check(false)
}
