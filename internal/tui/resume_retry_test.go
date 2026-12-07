package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/orchestrator"
	"bitrail/internal/store"
	"bitrail/internal/tui/panes"
)

// TestEscalationRetryModalOwnsKeysOverHelp reproduces the escalation of the SELECTED run
// arriving while the help overlay is open: the retry modal (drawn on top) must close the
// help and receive the keys, instead of Esc/Enter going to the hidden help overlay.
func TestEscalationRetryModalOwnsKeysOverHelp(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)
	meta, err := st.CreateRun("@demo escalada", []string{"demo"}, "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	runID := meta.RunID
	app := NewApp(Options{HomeDir: home, Config: cfg, ProjectsFile: pf, Store: st})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	app.demandsPane.SelectByID(runID)
	app.runs[runID] = &runSlot{runID: runID, logs: panes.NewLiveLog(runID)}

	app.showHelp = true
	app.Update(fsmEventsClosedMsg{runID: runID})
	app.Update(fsmDoneMsg{runID: runID, res: orchestrator.Result{RunID: runID, FinalState: store.StateEscalated}})

	if !app.resumeModal.Open || !app.resumeModal.Retry {
		t.Fatal("retry modal not opened on escalation of the selected run")
	}
	if app.showHelp {
		t.Fatal("help overlay must be closed when the retry modal opens")
	}

	// Even if help were reopened underneath, keys go to the modal drawn on top.
	app.showHelp = true
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if got := app.resumeModal.Input.Value(); got != "x" {
		t.Fatalf("typed key not routed to retry modal: input=%q", got)
	}
	app.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if app.resumeModal.Open {
		t.Fatal("Esc must close the retry modal first")
	}
	if !app.showHelp {
		t.Fatal("Esc consumed by the hidden help overlay instead of the modal")
	}
}

// TestNewDemandAtCapacityIsQueued: at max_concurrent_runs the new-demand modal warns that
// the demand will be queued, and submitting it queues it (no run created, prompt kept).
func TestNewDemandAtCapacityIsQueued(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)
	cfg.Guardrails.MaxConcurrentRuns = 1
	app := NewApp(Options{HomeDir: home, Config: cfg, ProjectsFile: pf, Store: st})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	app.runs["2026-11-30_01-busy"] = &runSlot{runID: "2026-11-30_01-busy", logs: panes.NewLiveLog("2026-11-30_01-busy")}

	app.openNewDemand()
	if !app.newModal.Open || !strings.Contains(app.newModal.ErrorMsg, "fila") {
		t.Fatalf("expected capacity notice, open=%v msg=%q", app.newModal.Open, app.newModal.ErrorMsg)
	}
	prompt := "@demo nova demanda"
	app.newModal.Input.SetValue(prompt)
	app.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if app.newModal.Open {
		t.Fatal("modal must close once the demand is queued")
	}
	if len(app.queue) != 1 || app.queue[0].prompt != prompt {
		t.Fatalf("demand not queued: %+v", app.queue)
	}
	if runs, _ := st.ListRuns(); len(runs) != 0 {
		t.Fatalf("a run was created beyond capacity: %d", len(runs))
	}
	if !strings.Contains(app.statusMsg, "fila") {
		t.Fatalf("status must explain the queue: %q", app.statusMsg)
	}
}
