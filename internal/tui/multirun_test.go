package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/orchestrator"
	"bitrail/internal/store"
	"bitrail/internal/tui/panes"
)

// TestConcurrentRunsQueueAndCancelSelected drives real sessions (agent calls block): two
// demands run at once (max_concurrent_runs=2), the third is queued and starts when the
// selected run is cancelled with Ctrl+C — which cancels only that run.
func TestConcurrentRunsQueueAndCancelSelected(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)
	cfg.Guardrails.MaxConcurrentRuns = 2
	runner := &fakeTUIRunner{blockCh: make(chan struct{})}
	app := NewApp(Options{
		HomeDir: home, Config: cfg, ProjectsFile: pf, Store: st,
		RunnerFactory: func(string, config.AgentConfig) (agents.AgentRunner, error) { return runner, nil },
		CheckRunner:   fakeCheckRunner{},
	})
	drv := newTUIDriver(t, app)

	drv.enqueue(app.startDemand("@demo primeira demanda", ""))
	firstID := app.selectedRunIDOr("")
	drv.enqueue(app.startDemand("@demo segunda demanda", ""))
	secondID := app.selectedRunIDOr("")
	drv.enqueue(app.startDemand("@demo terceira demanda", ""))

	if len(app.runs) != 2 || len(app.queue) != 1 {
		t.Fatalf("want 2 active + 1 queued, got %d active, %d queued", len(app.runs), len(app.queue))
	}
	if firstID == secondID || app.slot(firstID) == nil || app.slot(secondID) == nil {
		t.Fatalf("both runs must be active with distinct IDs: %q %q", firstID, secondID)
	}
	if app.selectedRunIDOr("") != secondID {
		t.Fatal("a user-started demand is selected")
	}

	// Live logs are per run: the selected run's buffer is the one in the Logs tab.
	app.Update(fsmEventMsg{runID: firstID, ev: orchestrator.Event{Type: orchestrator.EventLog, Message: "only-first", Timestamp: time.Now()}})
	app.Update(fsmEventMsg{runID: secondID, ev: orchestrator.Event{Type: orchestrator.EventLog, Message: "only-second", Timestamp: time.Now()}})
	bound := strings.Join(app.rightPane.LiveLogs(), "\n")
	if !strings.Contains(bound, "only-second") || strings.Contains(bound, "only-first") {
		t.Fatalf("Logs tab mixes runs:\n%s", bound)
	}
	if !strings.Contains(strings.Join(app.slot(firstID).logs.Entries, "\n"), "only-first") {
		t.Fatal("background run log lost")
	}

	// Ctrl+C cancels only the selected run; the queued demand then takes its slot.
	app.demandsPane.SelectByID(firstID)
	drv.enqueue(app.loadSelectedRunArtifacts())
	if _, cmd := app.Update(tea.KeyMsg{Type: tea.KeyCtrlC}); cmd != nil {
		t.Fatal("first Ctrl+C on a running selected demand must not quit")
	}
	drv.waitUntil(func() bool { return app.slot(firstID) == nil && len(app.queue) == 0 })
	if app.slot(secondID) == nil || app.slot(secondID).cancelRequested {
		t.Fatal("cancelling the selected run must not touch the other one")
	}
	if len(app.runs) != 2 {
		t.Fatalf("queued demand did not start after a slot freed: %v", app.sortedActiveIDs())
	}
	if app.selectedRunIDOr("") != firstID {
		t.Fatal("a demand started from the queue must not steal the selection")
	}

	// Cleanup: Ctrl+C with no selected active run arms; the second cancels all and quits.
	if _, cmd := app.Update(tea.KeyMsg{Type: tea.KeyCtrlC}); cmd != nil {
		t.Fatal("first Ctrl+C with background runs only arms the quit")
	}
	if _, cmd := app.Update(tea.KeyMsg{Type: tea.KeyCtrlC}); cmd == nil {
		t.Fatal("second Ctrl+C must quit")
	}
	drv.waitUntil(func() bool { return !app.hasActiveRuns() })
	if runs, _ := st.ListRuns(); len(runs) != 3 {
		t.Fatalf("expected 3 runs on disk, got %d", len(runs))
	}
}

// twoRunApp lists two runs and registers both as active (sessions are never invoked).
func twoRunApp(t *testing.T) (*App, string, string) {
	t.Helper()
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)
	a, err := st.CreateRun("@demo run a", []string{"demo"}, "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateRun("@demo run b", []string{"demo"}, "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	app := NewApp(Options{HomeDir: home, Config: cfg, ProjectsFile: pf, Store: st})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	for _, id := range []string{a.RunID, b.RunID} {
		app.runs[id] = &runSlot{runID: id, logs: panes.NewLiveLog(id), phase: store.StateSpec}
	}
	app.demandsPane.SelectByID(a.RunID)
	app.loadSelectedRunArtifacts()
	return app, a.RunID, b.RunID
}

func selectRun(app *App, runID string) {
	app.demandsPane.SelectByID(runID)
	app.loadSelectedRunArtifacts()
}

// TestBackgroundCheckpointBadgesWithoutStealingSelection: a run waiting for Spec approval in
// the background is badged; its approval state follows the selection, and the decision goes
// to the SELECTED run.
func TestBackgroundCheckpointBadgesWithoutStealingSelection(t *testing.T) {
	app, runA, runB := twoRunApp(t)

	app.Update(fsmEventMsg{runID: runB, ev: orchestrator.Event{Type: orchestrator.EventAwaitingHuman, State: store.StateAwaitingSpecApproval, Timestamp: time.Now()}})
	if app.selectedRunIDOr("") != runA {
		t.Fatal("background checkpoint stole the selection")
	}
	if app.rightPane.SpecApprovalActive {
		t.Fatal("run A's pane shows run B's approval")
	}
	if app.attentionMap()[runB] != panes.AttentionAwaiting {
		t.Fatalf("run B not badged: %v", app.attentionMap())
	}
	if !strings.Contains(app.statusMsg, "aprovar Spec") {
		t.Fatalf("status must announce the background checkpoint: %q", app.statusMsg)
	}

	selectRun(app, runB)
	if !app.rightPane.SpecApprovalActive || app.rightPane.ActiveTab != panes.TabSpec {
		t.Fatal("selecting run B must show its Spec approval")
	}
	selectRun(app, runA)
	if app.rightPane.SpecApprovalActive {
		t.Fatal("approval state leaked to run A")
	}
	selectRun(app, runB)

	// [a] approves the selected run (B), never A.
	app.dispatchRightAction("spec_approve", nil)
	if app.slot(runB).awaiting != "" || app.slot(runB).phase != store.StateExecute {
		t.Fatalf("decision not applied to run B: %+v", app.slot(runB))
	}
	if app.slot(runA).phase != store.StateSpec {
		t.Fatal("run A was affected by run B's approval")
	}
}

// TestBackgroundEscalationOpensRetryOnSelect: escalating a background run badges it; the
// retry modal opens only when the user selects that demand.
func TestBackgroundEscalationOpensRetryOnSelect(t *testing.T) {
	app, runA, runB := twoRunApp(t)

	app.Update(fsmEventsClosedMsg{runID: runB})
	app.Update(fsmDoneMsg{runID: runB, res: orchestrator.Result{RunID: runB, FinalState: store.StateEscalated}})
	if app.resumeModal.Open {
		t.Fatal("background escalation must not open the modal")
	}
	if app.attentionMap()[runB] != panes.AttentionEscalated {
		t.Fatalf("run B not badged as escalated: %v", app.attentionMap())
	}
	if app.selectedRunIDOr("") != runA || app.slot(runA) == nil {
		t.Fatal("run A must stay selected and active")
	}

	app.demandsPane.SelectByID(runB)
	if cmd := app.loadSelectedRunArtifacts(); cmd == nil && !app.resumeModal.Open {
		t.Fatal("selecting the escalated run must open its retry modal")
	}
	if !app.resumeModal.Open || !app.resumeModal.Retry || app.resumeModal.RunID != runB {
		t.Fatalf("retry modal not shown for run B (open=%v run=%q)", app.resumeModal.Open, app.resumeModal.RunID)
	}
	if _, pending := app.pendingRetry[runB]; pending {
		t.Fatal("pending retry must be consumed once shown")
	}
}
