package tui

import (
	"fmt"
	"sort"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/contracts"
	"bitrail/internal/orchestrator"
	"bitrail/internal/store"
	"bitrail/internal/tui/panes"
)

// runSlot is the TUI state of one active run (M10: several run concurrently). Everything
// that used to be a single "active*" field of App lives here, keyed by run ID.
type runSlot struct {
	runID        string
	session      *orchestrator.RunSession
	phase        store.RunState
	phaseStarted time.Time
	agentName    string
	// cancelRequested: Ctrl+C was already sent to this run.
	cancelRequested bool
	// lastGate1 is the latest Gate 1 report (escalation retry summary).
	lastGate1 *contracts.Gate1Report
	// logs is this run's live-log buffer (bound to the Logs tab while selected).
	logs *panes.LiveLog
	// checkpoint is the run's human-checkpoint state while it is NOT the bound run.
	checkpoint panes.CheckpointState
	// awaiting is the AWAITING_* state the run is paused at ("" = none).
	awaiting store.RunState
}

// queuedDemand is a demand (new or resume) waiting for a free run slot.
type queuedDemand struct {
	prompt        string // new demand
	agentOverride string
	profile       string
	resumeRunID   string // resume of an existing run
	instructions  string
}

func (q queuedDemand) label() string {
	if q.resumeRunID != "" {
		return "retomar " + q.resumeRunID
	}
	return q.prompt
}

// maxConcurrentRuns is the configured limit (guardrails.max_concurrent_runs).
func (a *App) maxConcurrentRuns() int {
	if a.opts.Config == nil {
		return 1
	}
	return a.opts.Config.Guardrails.EffectiveMaxConcurrentRuns()
}

// hasActiveRuns reports whether any run is executing.
func (a *App) hasActiveRuns() bool { return len(a.runs) > 0 }

// atCapacity reports whether a new run must wait in the queue.
func (a *App) atCapacity() bool { return len(a.runs) >= a.maxConcurrentRuns() }

// slot returns the active slot of runID (nil when the run is not executing).
func (a *App) slot(runID string) *runSlot {
	if runID == "" {
		return nil
	}
	return a.runs[runID]
}

// selectedSlot returns the slot of the selected demand (nil when it is not executing).
func (a *App) selectedSlot() *runSlot { return a.slot(a.selectedRunIDOr("")) }

// sortedActiveIDs lists active run IDs (stable order for status/tests).
func (a *App) sortedActiveIDs() []string {
	ids := make([]string, 0, len(a.runs))
	for id := range a.runs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// logTo appends a log line to runID's live buffer (shown only while that run is selected).
func (a *App) logTo(runID, line string) {
	if s := a.slot(runID); s != nil {
		a.rightPane.AppendLogTo(s.logs, line)
		return
	}
	if a.rightPane.Live().RunID == runID || runID == "" {
		a.rightPane.AppendLog(line)
	}
}

// statusFor sets the status line for events of runID: always for the selected run; for
// background runs only when forced (checkpoints, end of run, errors), prefixed with the run.
func (a *App) statusFor(runID, msg string, isErr, force bool) {
	if runID == a.selectedRunIDOr("") {
		a.setStatus(msg, isErr)
		return
	}
	if force {
		a.setStatus(fmt.Sprintf("[%s] %s", shortRun(runID), msg), isErr)
	}
}

func shortRun(runID string) string {
	if len(runID) > 13 { // YYYY-MM-DD_NN-
		return runID[11:]
	}
	return runID
}

// syncSelection binds the right pane's live logs and human-checkpoint state to the selected
// demand, saving the previous run's checkpoint state into its slot. It also surfaces a
// pending escalation retry for the newly selected run. Call after every selection change.
func (a *App) syncSelection() tea.Cmd {
	cur := a.selectedRunIDOr("")
	if cur == a.boundRunID {
		return nil
	}
	if prev := a.slot(a.boundRunID); prev != nil {
		prev.checkpoint = a.rightPane.SaveCheckpoint()
	}
	a.boundRunID = cur
	s := a.slot(cur)
	if s == nil {
		a.rightPane.BindLive(nil) // finished/idle run: the Logs tab shows its persisted run.log
		a.rightPane.RestoreCheckpoint(panes.CheckpointState{})
		return a.maybeShowPendingRetry()
	}
	a.rightPane.BindLive(s.logs)
	a.rightPane.RestoreCheckpoint(s.checkpoint)
	switch s.awaiting {
	case store.StateAwaitingAnswers:
		if len(s.checkpoint.Drafts) == 0 {
			a.pendingQuestionsInit = cur // the form opens when 03-questions.json is loaded
		}
		a.rightPane.SetTab(panes.TabQuestions)
	case store.StateAwaitingSpecApproval:
		a.rightPane.SetTab(panes.TabSpec)
	case store.StateAwaitingDeliveryApproval:
		a.rightPane.SetTab(panes.TabDiffPR)
	}
	return nil
}

// inputModalOpen reports a modal the user is typing/deciding in (never interrupted).
// Passive overlays (help, failures) are closed by the escalation retry modal instead.
func (a *App) inputModalOpen() bool {
	return a.newModal.Open || a.projectModal.Open || a.deleteModal.Open || a.cmdPalette.Open || a.resumeModal.Open
}

// maybeShowPendingRetry opens the escalation retry modal of the selected demand when one is
// pending (background escalation) and no input modal is open.
func (a *App) maybeShowPendingRetry() tea.Cmd {
	cur := a.selectedRunIDOr("")
	summary, ok := a.pendingRetry[cur]
	if !ok || a.inputModalOpen() || a.slot(cur) != nil {
		return nil
	}
	delete(a.pendingRetry, cur)
	a.showHelp = false
	a.failModal.Hide()
	a.rightPane.SetTab(panes.TabSummary)
	return a.resumeModal.ShowRetry(cur, string(store.StateEscalated), summary)
}

// attentionMap builds the per-run badges of the demands list.
func (a *App) attentionMap() map[string]string {
	if len(a.pendingRetry) == 0 && len(a.runs) == 0 {
		return nil
	}
	m := make(map[string]string)
	for id, s := range a.runs {
		if s.awaiting != "" && id != a.boundRunID {
			m[id] = panes.AttentionAwaiting
		}
	}
	for id := range a.pendingRetry {
		m[id] = panes.AttentionEscalated
	}
	return m
}

// enqueue queues q and explains it on the status line.
func (a *App) enqueue(q queuedDemand) {
	a.queue = append(a.queue, q)
	a.setStatus(fmt.Sprintf("%d/%d runs ativas — demanda na fila (posição %d). Inicia sozinha quando uma terminar.",
		len(a.runs), a.maxConcurrentRuns(), len(a.queue)), false)
}

// startQueued starts queued demands while there is capacity (called when a run ends).
func (a *App) startQueued() tea.Cmd {
	var cmds []tea.Cmd
	for len(a.queue) > 0 && !a.atCapacity() {
		q := a.queue[0]
		a.queue = a.queue[1:]
		if q.resumeRunID != "" {
			cmds = append(cmds, a.launchResume(q.resumeRunID, q.instructions, false))
		} else {
			cmds = append(cmds, a.launchDemandWithProfile(q.prompt, q.agentOverride, q.profile, false))
		}
	}
	return tea.Batch(cmds...)
}
