package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/orchestrator"
	"bitrail/internal/store"
	"bitrail/internal/tui/panes"
)

// TestFSMDoneBeforeBufferedEventsKeepsAllEvents reproduces the race where Done is
// consumed before the buffered events: every event must still be applied and the run
// must be finalized exactly once, only after the events channel is closed.
func TestFSMDoneBeforeBufferedEventsKeepsAllEvents(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)
	app := NewApp(Options{HomeDir: home, Config: cfg, ProjectsFile: pf, Store: st})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

	const runID = "2026-11-30_01-race"
	const n = 128
	events := make(chan orchestrator.Event, n)
	for i := 0; i < n; i++ {
		events <- orchestrator.Event{
			Timestamp: time.Now(),
			RunID:     runID,
			Type:      orchestrator.EventLog,
			Message:   fmt.Sprintf("buffered-event-%03d", i),
		}
	}
	close(events)

	slot := &runSlot{runID: runID, logs: panes.NewLiveLog(runID)}
	app.runs[runID] = slot

	// Done arrives first (the FSM closes events and immediately sends Done).
	app.Update(fsmDoneMsg{runID: runID, res: orchestrator.Result{RunID: runID, FinalState: store.StateDone}})
	if app.slot(runID) == nil {
		t.Fatal("run finalized before its buffered events were drained")
	}

	cmd := waitForFSMEvent(runID, events)
	closedSeen := 0
	for steps := 0; cmd != nil && steps < n+10; steps++ {
		msg := cmd()
		if _, ok := msg.(fsmEventsClosedMsg); ok {
			closedSeen++
		}
		_, cmd = app.Update(msg)
	}
	if closedSeen != 1 {
		t.Fatalf("expected exactly one events-closed message, got %d", closedSeen)
	}

	logs := strings.Join(slot.logs.Entries, "\n")
	for i := 0; i < n; i++ {
		if want := fmt.Sprintf("buffered-event-%03d", i); !strings.Contains(logs, want) {
			t.Fatalf("event %q was dropped", want)
		}
	}
	if app.hasActiveRuns() {
		t.Fatalf("run not finalized after both signals: %v", app.sortedActiveIDs())
	}
	if len(app.fsmTerminations) != 0 {
		t.Fatalf("termination state leaked: %+v", app.fsmTerminations)
	}

	// A duplicate close for the same run must not finalize again.
	app.runs["sentinel"] = &runSlot{runID: "sentinel", logs: panes.NewLiveLog("sentinel")}
	app.Update(fsmEventsClosedMsg{runID: runID})
	if app.slot("sentinel") == nil || len(app.runs) != 1 {
		t.Fatal("run finalized twice")
	}
}
