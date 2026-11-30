package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"koda/internal/agents"
	"koda/internal/config"
	"koda/internal/orchestrator"
	"koda/internal/store"
	"koda/internal/tui/modals"
	"koda/internal/tui/panes"
)

// FocusArea tracks which panel currently owns keyboard navigation.
type FocusArea int

const (
	FocusDemands FocusArea = iota
	FocusProjects
	FocusAgents
	FocusRight
)

// RunnerFactory builds an AgentRunner for a given agent name and config.
// Tests can inject a fake factory to drive the full TUI lifecycle deterministically.
type RunnerFactory func(agentName string, agCfg config.AgentConfig) (agents.AgentRunner, error)

// Options configures the root Bubble Tea TUI application.
type Options struct {
	HomeDir       string
	Config        *config.Config
	ProjectsFile  *config.ProjectsFile
	Store         *store.Store
	RunnerFactory RunnerFactory
	CheckRunner   orchestrator.CheckRunner
	GHBinary      string
	PushFunc      func(ctx context.Context, workDir, branch string) error
}

type fsmEventMsg struct {
	runID string
	ev    orchestrator.Event
	// ch is the session event channel the message came from; the listener is re-armed on it
	// (not on activeSession) so events buffered after Done are never dropped.
	ch <-chan orchestrator.Event
}

type fsmEventsClosedMsg struct {
	runID string
}

type fsmDoneMsg struct {
	runID string
	res   orchestrator.Result
}

type actionErrorMsg struct {
	err error
}

// App is the root Bubble Tea tea.Model for the KODA TUI (lazygit/lazydocker style).
type App struct {
	opts  Options
	theme panes.Theme

	width  int
	height int
	focus  FocusArea

	demandsPane  panes.DemandListPane
	projectsPane panes.ProjectListPane
	agentsPane   panes.AgentListPane
	rightPane    *panes.RightPane
	newModal     *modals.NewDemandModal
	projectModal *modals.ProjectModal
	deleteModal  *modals.DeleteProjectModal
	cmdPalette   *modals.CommandPaletteModal

	spinner spinner.Model

	activeSession *orchestrator.RunSession
	// artCache serves run artifacts from memory; disk reads happen in tea.Cmds only.
	artCache *artifactCache
	// pendingQuestionsInit is the runID whose questions form opens once its artifacts load.
	pendingQuestionsInit string
	// fsmTerminations tracks, per runID, which of the two end-of-run signals (events channel
	// closed, Done result) have arrived; finalization runs only once both are observed.
	fsmTerminations    map[string]*fsmTermination
	activeRunID        string
	activePhase        store.RunState
	activePhaseStarted time.Time
	activeAgentName    string
	cancelRequested    bool
	showHelp           bool
	sidebarHidden      bool

	statusMsg   string
	statusIsErr bool

	// Per-frame render caches (C3): recomputed only when their inputs change.
	headerKey    headerCacheKey
	headerCache  string
	footerKey    footerCacheKey
	footerCache  string
	pipelineKey  pipelineCacheKey
	pipelineLine string
}

type headerCacheKey struct {
	width                  int
	agent, orch, exec      string
	hasAgent, hasModels    bool
	state                  store.RunState
	elapsed, status        string
	statusIsErr, populated bool
}

type footerCacheKey struct {
	width             int
	projectHints, set bool
}

type pipelineCacheKey struct {
	width int
	state store.RunState
	set   bool
}

// NewApp constructs a ready-to-run KODA TUI model.
func NewApp(opts Options) *App {
	if opts.RunnerFactory == nil {
		opts.RunnerFactory = func(agentName string, agCfg config.AgentConfig) (agents.AgentRunner, error) {
			return agents.NewRunner(agentName, agCfg)
		}
	}
	if opts.Store == nil && opts.HomeDir != "" {
		opts.Store = store.New(opts.HomeDir)
	}

	sp := spinner.New()
	sp.Spinner = spinner.Dot

	app := &App{
		opts:         opts,
		theme:        panes.DefaultTheme(),
		width:        120,
		height:       36,
		focus:        FocusDemands,
		rightPane:    panes.NewRightPane(),
		newModal:     modals.NewDemand(opts.ProjectsFile, opts.Config),
		projectModal: modals.NewProjectModal(),
		deleteModal:  modals.NewDeleteProjectModal(),
		cmdPalette:   modals.NewCommandPalette(),
		spinner:      sp,
		statusMsg:    "",
	}
	if opts.Store != nil {
		app.artCache = newArtifactCache(opts.Store)
	}
	app.projectsPane.SetProjects(opts.ProjectsFile)
	app.agentsPane.SetConfig(opts.Config)
	// Startup is outside Update: load the initial selection synchronously.
	if cmd := app.reloadRuns(""); cmd != nil {
		app.Update(cmd())
	}
	app.recalcLayout()
	return app
}

// Run launches the Bubble Tea program in alt-screen mode with mouse support.
func Run(opts Options) error {
	app := NewApp(opts)
	p := tea.NewProgram(app, tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err := p.Run()
	return err
}

// Init implements tea.Model. The spinner only ticks while a run is active (started/resumed
// runs arm it), so an idle TUI schedules no periodic work.
func (a *App) Init() tea.Cmd {
	if a.activeSession != nil {
		return a.spinner.Tick
	}
	return nil
}

// Update implements tea.Model.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height
		a.recalcLayout()
		return a, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		a.spinner, cmd = a.spinner.Update(msg)
		if a.activeSession == nil {
			return a, nil // stop ticking once no run is active
		}
		return a, cmd

	case fsmEventMsg:
		return a.handleFSMEvent(msg)

	case fsmEventsClosedMsg:
		return a.handleFSMEventsClosed(msg)

	case fsmDoneMsg:
		return a.handleFSMDone(msg)

	case actionErrorMsg:
		a.setStatus(msg.err.Error(), true)
		return a, nil

	case artifactsLoadedMsg:
		return a, a.handleArtifactsLoaded(msg)

	case tea.MouseMsg:
		return a.handleMouse(msg)

	case tea.KeyMsg:
		return a.handleKey(msg)
	}

	return a, nil
}

func (a *App) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Safe Ctrl+C handling: first cancels active FSM (killing -pgid), second or idle quits.
	if msg.String() == "ctrl+c" {
		if a.activeSession != nil {
			if !a.cancelRequested {
				a.cancelRequested = true
				a.activeSession.Cancel()
				a.setStatus("Cancelamento enviado à FSM (process group encerrado). Pressione Ctrl+C novamente para sair.", true)
				return a, nil
			}
			return a, tea.Quit
		}
		return a, tea.Quit
	}

	// Command Palette (Ctrl+K) takes precedence when open.
	if a.cmdPalette.Open {
		cmdID, cmd := a.cmdPalette.Update(msg)
		if cmdID != "" {
			return a.executePaletteCommand(cmdID)
		}
		return a, cmd
	}

	// Help overlay takes precedence when open.
	if a.showHelp {
		switch msg.String() {
		case "esc", "?", "q":
			a.showHelp = false
		}
		return a, nil
	}

	// Modal [n] Nova Demanda takes precedence when open.
	if a.newModal.Open {
		res, cmd := a.newModal.Update(msg)
		if res != nil {
			startCmd := a.startDemand(res.Prompt, res.AgentOverride)
			return a, tea.Batch(cmd, startCmd)
		}
		return a, cmd
	}

	// Modal [a]/[e] Project CRUD takes precedence when open.
	if a.projectModal.Open {
		res, cmd := a.projectModal.Update(msg)
		if res != nil {
			a.applyProjectSave(res)
		}
		return a, cmd
	}

	// Modal [d] Delete project confirmation takes precedence when open.
	if a.deleteModal.Open {
		targetID := a.deleteModal.ProjectID
		confirmed, handled := a.deleteModal.Update(msg)
		if handled {
			if confirmed && targetID != "" {
				a.applyProjectDelete(targetID)
			}
			return a, nil
		}
	}

	// If typing inside an inline right-pane input (question note / spec revision), route directly.
	if a.rightPane.IsTyping() {
		handled, cmd, action := a.rightPane.HandleInput(msg)
		if handled {
			return a.dispatchRightAction(action, cmd)
		}
	}

	// Global shortcuts (shared command table with the Command Palette).
	if c, ok := commandForKey(msg.String()); ok {
		return a, c.run(a)
	}

	// Focus-specific navigation
	switch a.focus {
	case FocusDemands:
		switch msg.String() {
		case "j", "down":
			a.demandsPane.Move(1)
			return a, a.loadSelectedRunArtifacts()
		case "k", "up":
			a.demandsPane.Move(-1)
			return a, a.loadSelectedRunArtifacts()
		case "r":
			return a, a.resumeSelectedDemand()
		case "enter", "tab", "l":
			a.focus = FocusRight
		}
		return a, nil

	case FocusProjects:
		switch msg.String() {
		case "j", "down":
			a.projectsPane.Move(1)
		case "k", "up":
			a.projectsPane.Move(-1)
		case "a":
			return a, a.projectModal.ShowCreate(a.opts.ProjectsFile)
		case "e":
			if proj := a.projectsPane.Current(); proj != nil {
				return a, a.projectModal.ShowEdit(proj.ID, proj.Config, a.opts.ProjectsFile)
			}
			a.setStatus("Nenhum projeto selecionado para editar. Pressione [a] para adicionar.", true)
		case "d", "delete", "x":
			if proj := a.projectsPane.Current(); proj != nil {
				a.deleteModal.Show(proj.ID, proj.Config.Path)
				return a, nil
			}
			a.setStatus("Nenhum projeto selecionado para excluir.", true)
		case "enter":
			if proj := a.projectsPane.Current(); proj != nil {
				a.newModal.RefreshOptions(a.opts.ProjectsFile, a.opts.Config)
				return a, a.newModal.Show("@" + proj.ID + " ")
			}
		case "tab", "l":
			a.focus = FocusRight
		}
		return a, nil

	case FocusAgents:
		switch msg.String() {
		case "j", "down":
			a.agentsPane.Move(1)
		case "k", "up":
			a.agentsPane.Move(-1)
		case "enter", " ":
			a.switchActiveAgent()
		case "tab", "l":
			a.focus = FocusRight
		}
		return a, nil

	case FocusRight:
		if msg.String() == "esc" {
			a.focus = FocusDemands
			return a, nil
		}
		handled, cmd, action := a.rightPane.HandleInput(msg)
		if handled {
			return a.dispatchRightAction(action, cmd)
		}
		if msg.String() == "h" {
			a.focus = FocusDemands
		}
		return a, nil
	}

	return a, nil
}

func (a *App) dispatchRightAction(action string, baseCmd tea.Cmd) (tea.Model, tea.Cmd) {
	if action == "" {
		return a, baseCmd
	}
	if action == "resume" {
		return a, tea.Batch(baseCmd, a.resumeSelectedDemand())
	}
	if a.activeSession == nil {
		a.setStatus("Nenhuma sessão FSM ativa para receber esta ação.", true)
		return a, baseCmd
	}

	sess := a.activeSession
	switch action {
	case "answers":
		rep := a.rightPane.BuildAnswersReport(sess.RunID())
		a.rightPane.QuestionsActive = false
		a.rightPane.EditingNote = false
		return a, a.submitCheckpoint(baseCmd, store.StateSpec,
			"[KODA] Respostas enviadas — iniciando geração da Spec...",
			"Respostas enviadas! Gerando Spec...",
			func() error { return sess.SubmitAnswers(rep) })

	case "spec_approve":
		a.rightPane.SpecApprovalActive = false
		return a, a.submitCheckpoint(baseCmd, store.StateExecute,
			"[KODA] Spec aprovada — preparando worktree e executando ChangePlan...",
			"Spec aprovada! Executando ChangePlan em worktree...",
			func() error {
				return sess.SubmitSpecDecision(orchestrator.SpecDecision{Action: "approve", Approved: true})
			})

	case "spec_revise":
		fb := strings.TrimSpace(a.rightPane.RevisionInput.Value())
		a.rightPane.SpecApprovalActive = false
		return a, a.submitCheckpoint(baseCmd, store.StateSpec,
			"[KODA] Revisão da Spec solicitada — regenerando Spec...",
			"Solicitando revisão da Spec com feedback...",
			func() error {
				return sess.SubmitSpecDecision(orchestrator.SpecDecision{Action: "revise", Feedback: fb})
			})

	case "spec_cancel":
		a.rightPane.SpecApprovalActive = false
		a.setStatus("Cancelando run na aprovação de Spec...", true)
		return a, tea.Batch(baseCmd, submitAsync(func() error {
			return sess.SubmitSpecDecision(orchestrator.SpecDecision{Action: "cancel"})
		}))

	case "delivery":
		strat := a.rightPane.SelectedDeliveryStrategy()
		a.rightPane.DeliveryApprovalActive = false
		msg := fmt.Sprintf("Executando Delivery determinístico (%s)...", strat)
		return a, a.submitCheckpoint(baseCmd, store.StateDelivery, "[KODA] "+msg, msg,
			func() error {
				return sess.SubmitDeliveryDecision(orchestrator.DeliveryDecision{Strategy: strat})
			})
	}

	return a, baseCmd
}

// submitCheckpoint applies the shared UI transition of a human checkpoint decision (next
// phase, log line, Logs tab, status) and submits it to the FSM asynchronously.
func (a *App) submitCheckpoint(baseCmd tea.Cmd, next store.RunState, logLine, status string, submit func() error) tea.Cmd {
	a.activePhase = next
	a.activePhaseStarted = time.Now()
	a.rightPane.AppendLog(logLine)
	a.rightPane.SetTab(panes.TabLogs)
	a.rightPane.Viewport.GotoBottom()
	a.setStatus(status, false)
	return tea.Batch(baseCmd, submitAsync(submit))
}

// submitAsync runs a blocking FSM submission off the Update loop, reporting errors.
func submitAsync(submit func() error) tea.Cmd {
	return func() tea.Msg {
		if err := submit(); err != nil {
			return actionErrorMsg{err: err}
		}
		return nil
	}
}

func (a *App) startDemand(prompt, agentOverride string) tea.Cmd {
	if !a.canStartSession() {
		return nil
	}
	agentName := strings.TrimSpace(agentOverride)
	if agentName == "" {
		agentName = a.opts.Config.ActiveAgent
	}
	engine := a.newEngine(agentName)
	if engine == nil {
		return nil
	}
	sess, err := engine.Start(context.Background(), orchestrator.StartOptions{
		Prompt:        prompt,
		AgentOverride: agentName,
	})
	if err != nil {
		a.setStatus(fmt.Sprintf("Erro ao iniciar demanda: %v", err), true)
		return nil
	}
	return a.bindSession(sess, agentName, store.StatePreflight,
		fmt.Sprintf("[KODA] Run %s iniciada (agent=%s)", sess.RunID(), agentName),
		fmt.Sprintf("Demanda %s iniciada (%s)...", sess.RunID(), agentName))
}

func (a *App) resumeSelectedDemand() tea.Cmd {
	if !a.canStartSession() {
		return nil
	}
	cur := a.demandsPane.Current()
	if cur == nil {
		a.setStatus("Nenhuma demanda selecionada para retomar.", true)
		return nil
	}
	if cur.State == store.StateDone {
		a.setStatus(fmt.Sprintf("Demanda %s já está concluída (DONE).", cur.RunID), false)
		return nil
	}
	agentName := strings.TrimSpace(a.opts.Config.ActiveAgent)
	if agentName == "" {
		agentName = strings.TrimSpace(cur.Agent)
	}
	engine := a.newEngine(agentName)
	if engine == nil {
		return nil
	}
	sess, err := engine.Resume(context.Background(), orchestrator.ResumeOptions{
		RunID:         cur.RunID,
		AgentOverride: agentName,
	})
	if err != nil {
		a.setStatus(fmt.Sprintf("Erro ao retomar demanda: %v", err), true)
		return nil
	}
	return a.bindSession(sess, agentName, cur.State,
		fmt.Sprintf("[KODA] Retomando run %s (agent=%s)...", sess.RunID(), agentName),
		fmt.Sprintf("Retomando demanda %s (%s)...", sess.RunID(), agentName))
}

// canStartSession reports (and explains via the status line) whether a run can start now.
func (a *App) canStartSession() bool {
	if a.activeSession != nil {
		a.setStatus("Já existe uma demanda em execução. Aguarde concluir ou cancele com Ctrl+C.", true)
		return false
	}
	if a.opts.Config == nil || a.opts.ProjectsFile == nil || a.opts.Store == nil {
		a.setStatus("Workspace KODA não carregado (execute 'koda init').", true)
		return false
	}
	return true
}

// newEngine builds an orchestrator Engine for agentName (nil + status message on error).
func (a *App) newEngine(agentName string) *orchestrator.Engine {
	agCfg, ok := a.opts.Config.Agents[agentName]
	if !ok {
		a.setStatus(fmt.Sprintf("Agente %q não encontrado em config.yaml.", agentName), true)
		return nil
	}
	runner, err := a.opts.RunnerFactory(agentName, agCfg)
	if err != nil {
		a.setStatus(fmt.Sprintf("Erro ao criar runner %q: %v", agentName, err), true)
		return nil
	}
	engine, err := orchestrator.NewEngine(orchestrator.Dependencies{
		Config:       a.opts.Config,
		ProjectsFile: a.opts.ProjectsFile,
		Store:        a.opts.Store,
		HomeDir:      a.opts.HomeDir,
		SkillsDir:    filepath.Join(a.opts.HomeDir, "skills"),
		Runner:       runner,
		CheckRunner:  a.opts.CheckRunner,
		GHBinary:     a.opts.GHBinary,
		PushFunc:     a.opts.PushFunc,
	})
	if err != nil {
		a.setStatus(fmt.Sprintf("Erro ao iniciar engine: %v", err), true)
		return nil
	}
	return engine
}

// bindSession makes sess the active run: resets live UI state, re-lists runs (a new or resumed
// run changed on disk) and starts listening to its events, Done result and spinner.
func (a *App) bindSession(sess *orchestrator.RunSession, agentName string, phase store.RunState, logLine, status string) tea.Cmd {
	a.activeSession = sess
	a.activeRunID = sess.RunID()
	a.activePhase = phase
	a.activePhaseStarted = time.Now()
	a.activeAgentName = agentName
	a.cancelRequested = false
	a.rightPane.ResetLiveLogs(a.activeRunID)
	a.rightPane.QuestionsActive = false
	a.rightPane.SpecApprovalActive = false
	a.rightPane.DeliveryApprovalActive = false

	loadCmd := a.reloadRuns(a.activeRunID)
	a.rightPane.AppendLog(logLine)
	a.rightPane.SetTab(panes.TabLogs)
	a.setStatus(status, false)

	return tea.Batch(
		waitForFSMEvent(a.activeRunID, sess.Events()),
		waitForFSMDone(a.activeRunID, sess.Done()),
		loadCmd,
		a.spinner.Tick,
	)
}

func (a *App) handleFSMEvent(msg fsmEventMsg) (tea.Model, tea.Cmd) {
	ev := msg.ev
	ts := ev.Timestamp.Format("15:04:05")
	var loadCmd tea.Cmd

	switch ev.Type {
	case orchestrator.EventStateChanged:
		loadCmd = a.onStateChanged(msg.runID, ev, ts)
	case orchestrator.EventArtifactWritten:
		loadCmd = a.onArtifactWritten(msg.runID, ev, ts)
	case orchestrator.EventAgentStream:
		a.onAgentStream(ev, ts)
	case orchestrator.EventLog:
		a.rightPane.AppendLog(fmt.Sprintf("[%s] %s", ts, ev.Message))
	case orchestrator.EventUsage:
		loadCmd = a.onUsage(msg.runID, ev, ts)
	case orchestrator.EventGate1Result:
		if ev.Gate1 != nil {
			a.rightPane.AppendLog(fmt.Sprintf("[%s] GATE 1 (pass %d): passed=%v checks=%d scope_violations=%d",
				ts, ev.Gate1.Pass, ev.Gate1.Passed, len(ev.Gate1.ProjectChecks), len(ev.Gate1.ScopeViolations)))
		}
	case orchestrator.EventReviewResult:
		if ev.Review != nil {
			a.rightPane.AppendLog(fmt.Sprintf("[%s] BLIND CRITIC (pass %d): verdict=%s defects=%d",
				ts, ev.Review.Pass, ev.Review.Verdict, len(ev.Review.Defects)))
		}
	case orchestrator.EventConsolidationResult:
		a.rightPane.AppendLog(fmt.Sprintf("[%s] CONSOLIDATE concluído", ts))
	case orchestrator.EventDeliveryResult:
		a.rightPane.AppendLog(fmt.Sprintf("[%s] DELIVERY concluído", ts))
	case orchestrator.EventAwaitingHuman:
		loadCmd = a.onAwaitingHuman(msg.runID, ev, ts)
	case orchestrator.EventError:
		loadCmd = a.onError(msg.runID, ev, ts)
	}

	if msg.ch != nil {
		return a, tea.Batch(waitForFSMEvent(msg.runID, msg.ch), loadCmd)
	}
	return a, loadCmd
}

func (a *App) onStateChanged(runID string, ev orchestrator.Event, ts string) tea.Cmd {
	if runID == a.activeRunID {
		a.activePhase = ev.State
		a.activePhaseStarted = time.Now()
	}
	line := fmt.Sprintf("[%s] STATE %s -> %s", ts, ev.PrevState, ev.State)
	if ev.Message != "" {
		line += ": " + ev.Message
	}
	a.rightPane.AppendLog(line)
	a.setStatus(fmt.Sprintf("%s: %s", ev.State, ev.Message), false)
	return a.updateRunMeta(runID, func(m *store.RunMeta) {
		m.State = ev.State
		m.UpdatedAt = ev.Timestamp
	})
}

func (a *App) onArtifactWritten(runID string, ev orchestrator.Event, ts string) tea.Cmd {
	a.rightPane.AppendLog(fmt.Sprintf("[%s] ARTIFACT %s (%s)", ts, ev.Artifact, ev.Phase))
	if a.artCache != nil {
		a.artCache.invalidate(runID)
	}
	if a.selectedRunIDOr("") == runID {
		return a.loadSelectedRunArtifacts()
	}
	return nil
}

func (a *App) onAgentStream(ev orchestrator.Event, ts string) {
	if ev.Stream == nil || ev.Stream.Text == "" {
		return
	}
	prefix := ev.Phase
	if ev.Project != "" {
		prefix += "/@" + ev.Project
	}
	switch ev.Stream.Type {
	case agents.EventText:
		a.rightPane.AppendStreamText(fmt.Sprintf("[%s] [%s] ", ts, prefix), ev.Stream.Text)
	case agents.EventTool:
		a.rightPane.AppendLog(fmt.Sprintf("[%s] [%s] ⚙ %s", ts, prefix, strings.TrimSpace(ev.Stream.Text)))
	case agents.EventStderr:
		if trimmed := strings.TrimSpace(ev.Stream.Text); trimmed != "" {
			a.rightPane.AppendLog(fmt.Sprintf("[%s] [%s] [stderr] %s", ts, prefix, trimmed))
		}
	}
}

func (a *App) onUsage(runID string, ev orchestrator.Event, ts string) tea.Cmd {
	a.rightPane.AppendLog(fmt.Sprintf("[%s] %s", ts, ev.Message))
	if ev.Usage == nil {
		return nil
	}
	// Refresh the run's total in place (meta.json already holds the per-phase map; it replaces
	// this single-entry map on the next reload with the same total).
	total := *ev.Usage
	return a.updateRunMeta(runID, func(m *store.RunMeta) {
		m.Usage = map[string]store.PhaseUsage{"total": total}
	})
}

func (a *App) onAwaitingHuman(runID string, ev orchestrator.Event, ts string) tea.Cmd {
	a.rightPane.AppendLog(fmt.Sprintf("[%s] CHECKPOINT %s: %s", ts, ev.State, ev.Message))
	a.updateRunMeta(runID, func(m *store.RunMeta) {
		m.State = ev.State
		m.UpdatedAt = ev.Timestamp
	})
	a.demandsPane.SelectByID(runID)
	loadCmd := a.loadSelectedRunArtifacts()
	a.focus = FocusRight
	switch ev.State {
	case store.StateAwaitingAnswers:
		if meta := a.rightPane.Artifacts.Meta; meta != nil && meta.RunID == runID && a.rightPane.Artifacts.Questions != nil {
			a.rightPane.InitQuestionsForm(a.rightPane.Artifacts.Questions)
		} else {
			a.pendingQuestionsInit = runID // opens when 03-questions.json lands
		}
		a.rightPane.SetTab(panes.TabQuestions)
		a.setStatus("Aguardando respostas (aba Perguntas). Pressione Ctrl+S para enviar.", false)
	case store.StateAwaitingSpecApproval:
		a.rightPane.SpecApprovalActive = true
		a.rightPane.SetTab(panes.TabSpec)
		a.setStatus("Spec pronta! Pressione [a] Aprovar, [r] Revisar ou [x] Cancelar.", false)
	case store.StateAwaitingDeliveryApproval:
		a.rightPane.DeliveryApprovalActive = true
		if a.opts.Config != nil {
			a.rightPane.SetDefaultDeliveryStrategy(a.opts.Config.Delivery.DefaultStrategy)
		}
		a.rightPane.SetTab(panes.TabDiffPR)
		a.setStatus("Selecione a estratégia de Delivery (↑/↓) e pressione [Enter].", false)
	}
	return loadCmd
}

func (a *App) onError(runID string, ev orchestrator.Event, ts string) tea.Cmd {
	a.rightPane.AppendLog(fmt.Sprintf("[%s] ERROR: %v", ts, ev.Err))
	a.setStatus(fmt.Sprintf("Erro: %v", ev.Err), true)
	if ev.Err == nil {
		return nil
	}
	errText := ev.Err.Error()
	return a.updateRunMeta(runID, func(m *store.RunMeta) { m.Error = errText })
}

// fsmTermination records the end-of-run signals received for a single run.
type fsmTermination struct {
	eventsClosed bool
	done         *fsmDoneMsg
}

func (a *App) termination(runID string) *fsmTermination {
	if a.fsmTerminations == nil {
		a.fsmTerminations = make(map[string]*fsmTermination)
	}
	t, ok := a.fsmTerminations[runID]
	if !ok {
		t = &fsmTermination{}
		a.fsmTerminations[runID] = t
	}
	return t
}

func (a *App) handleFSMEventsClosed(msg fsmEventsClosedMsg) (tea.Model, tea.Cmd) {
	t := a.termination(msg.runID)
	t.eventsClosed = true
	return a.maybeFinalizeRun(msg.runID)
}

func (a *App) handleFSMDone(msg fsmDoneMsg) (tea.Model, tea.Cmd) {
	t := a.termination(msg.runID)
	t.done = &msg
	return a.maybeFinalizeRun(msg.runID)
}

// maybeFinalizeRun applies run finalization exactly once, after BOTH the events channel
// was drained/closed and the Done result arrived (in any order).
func (a *App) maybeFinalizeRun(runID string) (tea.Model, tea.Cmd) {
	t := a.fsmTerminations[runID]
	if t == nil || !t.eventsClosed || t.done == nil {
		return a, nil
	}
	delete(a.fsmTerminations, runID)
	return a.finalizeRun(*t.done)
}

func (a *App) finalizeRun(msg fsmDoneMsg) (tea.Model, tea.Cmd) {
	a.activeSession = nil
	a.activeRunID = ""
	a.activePhase = ""
	a.activeAgentName = ""
	a.rightPane.ActivityBannerText = ""
	a.cancelRequested = false
	a.rightPane.QuestionsActive = false
	a.rightPane.SpecApprovalActive = false
	a.rightPane.DeliveryApprovalActive = false

	loadCmd := a.updateRunMeta(msg.runID, func(m *store.RunMeta) {
		m.State = msg.res.FinalState
		if msg.res.Err != nil {
			m.Error = msg.res.Err.Error()
		}
	})
	a.demandsPane.SelectByID(msg.runID)
	if cmd := a.loadSelectedRunArtifacts(); cmd != nil {
		loadCmd = cmd
	}
	a.rightPane.Artifacts.Worktrees = msg.res.Worktrees
	a.rightPane.RefreshViewport()

	switch msg.res.FinalState {
	case store.StateDone:
		a.setStatus(fmt.Sprintf("Run %s finalizada com sucesso (DONE)!", msg.runID), false)
		a.rightPane.SetTab(panes.TabDiffPR)
	case store.StateEscalated:
		a.setStatus(fmt.Sprintf("Run %s ESCALATED após max_fix_passes. Inspecione os worktrees na aba Resumo.", msg.runID), true)
		a.rightPane.SetTab(panes.TabSummary)
	case store.StateCancelled:
		a.setStatus(fmt.Sprintf("Run %s cancelada.", msg.runID), false)
	default:
		if msg.res.Err != nil {
			a.setStatus(fmt.Sprintf("Run %s falhou: %v", msg.runID, msg.res.Err), true)
		} else {
			a.setStatus(fmt.Sprintf("Run %s encerrada (%s).", msg.runID, msg.res.FinalState), false)
		}
	}

	return a, loadCmd
}

func (a *App) applyProjectSave(res *modals.ProjectModalResult) {
	if res == nil {
		return
	}
	if a.opts.ProjectsFile == nil {
		a.opts.ProjectsFile = &config.ProjectsFile{
			SchemaVersion: 1,
			Projects:      make(map[string]config.ProjectConfig),
		}
	}
	if a.opts.ProjectsFile.SchemaVersion == 0 {
		a.opts.ProjectsFile.SchemaVersion = 1
	}
	if a.opts.ProjectsFile.Projects == nil {
		a.opts.ProjectsFile.Projects = make(map[string]config.ProjectConfig)
	}

	// Snapshot for rollback if atomic disk persistence fails.
	prevProjects := make(map[string]config.ProjectConfig, len(a.opts.ProjectsFile.Projects))
	for k, v := range a.opts.ProjectsFile.Projects {
		prevProjects[k] = v
	}

	if res.Mode == modals.ProjectModeEdit && res.OriginalID != "" && res.OriginalID != res.ID {
		delete(a.opts.ProjectsFile.Projects, res.OriginalID)
	}
	a.opts.ProjectsFile.Projects[res.ID] = res.Config

	if a.opts.HomeDir != "" {
		projPath := filepath.Join(a.opts.HomeDir, "projects.yaml")
		if err := config.SaveProjects(projPath, a.opts.ProjectsFile); err != nil {
			a.opts.ProjectsFile.Projects = prevProjects
			a.setStatus(fmt.Sprintf("Erro ao salvar projects.yaml: %v", err), true)
			return
		}
	}

	a.projectsPane.SetProjects(a.opts.ProjectsFile)
	a.projectsPane.SelectByID(res.ID)
	a.newModal.RefreshOptions(a.opts.ProjectsFile, a.opts.Config)

	if res.Mode == modals.ProjectModeEdit {
		a.setStatus(fmt.Sprintf("Projeto @%s atualizado (%s).", res.ID, res.Config.Path), false)
	} else {
		a.setStatus(fmt.Sprintf("Projeto @%s adicionado (%s).", res.ID, res.Config.Path), false)
	}
}

func (a *App) applyProjectDelete(projectID string) {
	if a.opts.ProjectsFile == nil || a.opts.ProjectsFile.Projects == nil {
		return
	}
	prev, exists := a.opts.ProjectsFile.Projects[projectID]
	if !exists {
		return
	}

	delete(a.opts.ProjectsFile.Projects, projectID)

	if a.opts.HomeDir != "" {
		projPath := filepath.Join(a.opts.HomeDir, "projects.yaml")
		if err := config.SaveProjects(projPath, a.opts.ProjectsFile); err != nil {
			a.opts.ProjectsFile.Projects[projectID] = prev
			a.setStatus(fmt.Sprintf("Erro ao salvar projects.yaml: %v", err), true)
			return
		}
	}

	a.projectsPane.SetProjects(a.opts.ProjectsFile)
	a.newModal.RefreshOptions(a.opts.ProjectsFile, a.opts.Config)
	a.setStatus(fmt.Sprintf("Projeto @%s excluído de projects.yaml.", projectID), false)
}

func (a *App) switchActiveAgent() {
	if a.opts.Config == nil {
		return
	}
	it := a.agentsPane.Current()
	if it == nil {
		return
	}
	a.opts.Config.ActiveAgent = it.Name
	a.agentsPane.ActiveAgent = it.Name
	a.newModal.RefreshOptions(a.opts.ProjectsFile, a.opts.Config)
	if a.opts.HomeDir != "" {
		cfgPath := filepath.Join(a.opts.HomeDir, "config.yaml")
		if err := config.SaveConfig(cfgPath, a.opts.Config); err != nil {
			a.setStatus(fmt.Sprintf("Erro ao salvar config.yaml: %v", err), true)
			return
		}
	}
	a.setStatus(fmt.Sprintf("Agente ativo alterado para %s (%s / %s).", it.Name, it.Config.Models.Orchestrator, it.Config.Models.Executor), false)
}

func (a *App) reloadAllFromDisk() tea.Cmd {
	if a.opts.HomeDir != "" {
		if cfg, err := config.LoadConfig(filepath.Join(a.opts.HomeDir, "config.yaml")); err == nil {
			a.opts.Config = cfg
			a.agentsPane.SetConfig(cfg)
		}
		if pf, err := config.LoadProjects(filepath.Join(a.opts.HomeDir, "projects.yaml")); err == nil {
			a.opts.ProjectsFile = pf
			a.projectsPane.SetProjects(pf)
		}
		a.newModal.RefreshOptions(a.opts.ProjectsFile, a.opts.Config)
	}
	if a.artCache != nil {
		a.artCache.invalidateAll()
	}
	cmd := a.reloadRuns(a.selectedRunIDOr(""))
	a.setStatus("Workspace recarregado do disco.", false)
	return cmd
}

// reloadRuns re-lists every run (reads all meta.json): only at startup, on explicit refresh
// and when a run is created/resumed. FSM events update the affected RunMeta in place instead.
func (a *App) reloadRuns(selectRunID string) tea.Cmd {
	if a.opts.Store == nil {
		return nil
	}
	runs, err := a.opts.Store.ListRuns()
	if err != nil {
		return nil
	}
	a.demandsPane.Runs = runs
	if selectRunID != "" {
		a.demandsPane.SelectByID(selectRunID)
	} else if a.demandsPane.Selected >= len(runs) && len(runs) > 0 {
		a.demandsPane.Selected = len(runs) - 1
	}
	return a.loadSelectedRunArtifacts()
}

// updateRunMeta mutates the in-memory RunMeta of runID (no disk I/O). It falls back to a full
// reloadRuns only when the run is unknown to the list.
func (a *App) updateRunMeta(runID string, mutate func(*store.RunMeta)) tea.Cmd {
	for i := range a.demandsPane.Runs {
		if a.demandsPane.Runs[i].RunID == runID {
			mutate(&a.demandsPane.Runs[i])
			if cur := a.demandsPane.Current(); cur != nil && cur.RunID == runID {
				a.rightPane.Artifacts.Meta = cur
				a.rightPane.RefreshViewport()
			}
			return nil
		}
	}
	return a.reloadRuns(a.selectedRunIDOr(runID))
}

func (a *App) selectedRunIDOr(fallback string) string {
	if cur := a.demandsPane.Current(); cur != nil {
		return cur.RunID
	}
	return fallback
}

// loadSelectedRunArtifacts shows the selected run's artifacts from the in-memory cache and,
// when they are missing or stale, returns a tea.Cmd that refreshes them from disk.
func (a *App) loadSelectedRunArtifacts() tea.Cmd {
	cur := a.demandsPane.Current()
	if cur == nil || a.artCache == nil {
		a.rightPane.Artifacts = panes.RunArtifacts{}
		a.rightPane.RefreshViewport()
		return nil
	}
	art, _, fresh := a.artCache.get(cur.RunID)
	a.applyArtifacts(cur, art) // stale (or empty) data stays visible until the refresh lands
	if fresh {
		return nil
	}
	cache, runID := a.artCache, cur.RunID
	return func() tea.Msg {
		cache.load(runID)
		return artifactsLoadedMsg{runID: runID}
	}
}

func (a *App) applyArtifacts(cur *store.RunMeta, art panes.RunArtifacts) {
	art.Meta = cur
	art.Worktrees = a.rightPane.Artifacts.Worktrees
	a.rightPane.Artifacts = art
	a.rightPane.RefreshViewport()
}

// handleArtifactsLoaded applies a finished background load if that run is still selected;
// results for a selection the user already left are discarded.
func (a *App) handleArtifactsLoaded(msg artifactsLoadedMsg) tea.Cmd {
	cur := a.demandsPane.Current()
	if cur == nil || cur.RunID != msg.runID || a.artCache == nil {
		return nil
	}
	art, exists, fresh := a.artCache.get(msg.runID)
	if !exists {
		return nil
	}
	a.applyArtifacts(cur, art)
	if a.pendingQuestionsInit == msg.runID && art.Questions != nil {
		a.pendingQuestionsInit = ""
		a.rightPane.InitQuestionsForm(art.Questions)
		a.rightPane.SetTab(panes.TabQuestions)
	}
	if !fresh {
		return a.loadSelectedRunArtifacts() // invalidated while loading: refresh once more
	}
	return nil
}

func (a *App) setStatus(msg string, isErr bool) {
	a.statusMsg = msg
	a.statusIsErr = isErr
}

func (a *App) executePaletteCommand(cmdID string) (tea.Model, tea.Cmd) {
	for _, c := range appCommands {
		if c.paletteID != "" && c.paletteID == cmdID {
			return a, c.run(a)
		}
	}
	return a, nil
}

// appCommand is one TUI action reachable from a global key and/or the Ctrl+K Command Palette
// (modals.DefaultPaletteCommands lists the palette IDs and their labels).
type appCommand struct {
	paletteID string   // "" = key-only
	keys      []string // nil = palette-only
	run       func(a *App) tea.Cmd
}

// appCommands is the single table behind global shortcuts and the Command Palette.
var appCommands = []appCommand{
	{keys: []string{"ctrl+k"}, run: func(a *App) tea.Cmd { return a.cmdPalette.Show() }},
	{keys: []string{"q"}, run: (*App).quitIfIdle},
	{paletteID: "help", keys: []string{"?"}, run: func(a *App) tea.Cmd { a.showHelp = true; return nil }},
	{paletteID: "new_demand", keys: []string{"n"}, run: (*App).openNewDemand},
	{paletteID: "resume_demand", run: (*App).resumeSelectedDemand},
	{paletteID: "new_project", run: func(a *App) tea.Cmd { return a.projectModal.ShowCreate(a.opts.ProjectsFile) }},
	{paletteID: "toggle_sidebar", keys: []string{"b"}, run: (*App).toggleSidebar},
	{paletteID: "focus_demands", keys: []string{"1"}, run: func(a *App) tea.Cmd { return a.focusSidebar(FocusDemands) }},
	{paletteID: "focus_projects", keys: []string{"2"}, run: func(a *App) tea.Cmd { return a.focusSidebar(FocusProjects) }},
	{paletteID: "focus_agents", keys: []string{"3"}, run: func(a *App) tea.Cmd { return a.focusSidebar(FocusAgents) }},
	{keys: []string{"4"}, run: func(a *App) tea.Cmd { a.focus = FocusRight; return nil }},
	{keys: []string{"["}, run: func(a *App) tea.Cmd { a.rightPane.PrevTab(); return nil }},
	{keys: []string{"]"}, run: func(a *App) tea.Cmd { a.rightPane.NextTab(); return nil }},
	{paletteID: "tab_summary", run: func(a *App) tea.Cmd { return a.showTab(panes.TabSummary) }},
	{paletteID: "tab_questions", run: func(a *App) tea.Cmd { return a.showTab(panes.TabQuestions) }},
	{paletteID: "tab_spec", run: func(a *App) tea.Cmd { return a.showTab(panes.TabSpec) }},
	{paletteID: "tab_logs", run: func(a *App) tea.Cmd { return a.showTab(panes.TabLogs) }},
	{paletteID: "tab_diff", run: func(a *App) tea.Cmd { return a.showTab(panes.TabDiffPR) }},
	{paletteID: "reload", keys: []string{"R"}, run: (*App).reloadAllFromDisk},
}

func commandForKey(key string) (appCommand, bool) {
	for _, c := range appCommands {
		for _, k := range c.keys {
			if k == key {
				return c, true
			}
		}
	}
	return appCommand{}, false
}

func (a *App) quitIfIdle() tea.Cmd {
	if a.activeSession != nil {
		a.setStatus("Run ativa em andamento. Use Ctrl+C para cancelar antes de sair.", true)
		return nil
	}
	return tea.Quit
}

func (a *App) openNewDemand() tea.Cmd {
	prefill := ""
	if a.focus == FocusProjects {
		if proj := a.projectsPane.Current(); proj != nil {
			prefill = "@" + proj.ID + " "
		}
	}
	a.newModal.RefreshOptions(a.opts.ProjectsFile, a.opts.Config)
	return a.newModal.Show(prefill)
}

func (a *App) toggleSidebar() tea.Cmd {
	a.sidebarHidden = !a.sidebarHidden
	if a.sidebarHidden {
		a.focus = FocusRight
	}
	a.recalcLayout()
	return nil
}

func (a *App) focusSidebar(f FocusArea) tea.Cmd {
	a.sidebarHidden = false
	a.focus = f
	a.recalcLayout()
	return nil
}

func (a *App) showTab(tab panes.RightTab) tea.Cmd {
	a.focus = FocusRight
	a.rightPane.SetTab(tab)
	return nil
}

func (a *App) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if a.newModal.Open || a.projectModal.Open || a.deleteModal.Open || a.cmdPalette.Open || a.showHelp {
		return a, nil
	}
	const bodyTop = 1 // header (1)
	leftW, _, _, hDemands, hProjects, _ := a.layoutDims()

	// Mouse wheel scrolling
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		if msg.X < leftW && !a.sidebarHidden {
			switch {
			case msg.Y < bodyTop+hDemands:
				a.demandsPane.Move(-1)
				return a, a.loadSelectedRunArtifacts()
			case msg.Y < bodyTop+hDemands+hProjects:
				a.projectsPane.Move(-1)
			default:
				a.agentsPane.Move(-1)
			}
		} else {
			a.rightPane.Viewport.ScrollUp(3)
		}
		return a, nil

	case tea.MouseButtonWheelDown:
		if msg.X < leftW && !a.sidebarHidden {
			switch {
			case msg.Y < bodyTop+hDemands:
				a.demandsPane.Move(1)
				return a, a.loadSelectedRunArtifacts()
			case msg.Y < bodyTop+hDemands+hProjects:
				a.projectsPane.Move(1)
			default:
				a.agentsPane.Move(1)
			}
		} else {
			a.rightPane.Viewport.ScrollDown(3)
		}
		return a, nil
	}

	// Left click: focus panes, select demands, or switch right-pane tabs
	if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
		if msg.Y < bodyTop || msg.Y >= a.height-1 {
			return a, nil
		}
		if !a.sidebarHidden && msg.X < leftW {
			switch {
			case msg.Y < bodyTop+hDemands:
				a.focus = FocusDemands
				rowOffset := msg.Y - (bodyTop + 1) // pane top border (1)
				if a.demandsPane.SelectAtVisibleRow(rowOffset, hDemands) {
					return a, a.loadSelectedRunArtifacts()
				}
			case msg.Y < bodyTop+hDemands+hProjects:
				a.focus = FocusProjects
			default:
				a.focus = FocusAgents
			}
			return a, nil
		}

		// Right pane click
		a.focus = FocusRight
		if msg.Y == bodyTop { // tabs are embedded in the pane's top border
			relX := msg.X - leftW - 2 // "╭─"
			if tab, ok := a.rightPane.TabAtX(a.theme, relX); ok {
				a.rightPane.SetTab(tab)
			}
		}
	}

	return a, nil
}

func (a *App) formatActivityBanner() string {
	if a.activeSession == nil {
		return ""
	}
	// Do not show running spinner banner when paused at an interactive human checkpoint.
	switch a.activePhase {
	case store.StateAwaitingAnswers, store.StateAwaitingSpecApproval, store.StateAwaitingDeliveryApproval:
		return ""
	}

	elapsed := time.Since(a.activePhaseStarted)
	if elapsed < 0 {
		elapsed = 0
	}
	mins := int(elapsed.Minutes())
	secs := int(elapsed.Seconds()) % 60

	phaseLabel := string(a.activePhase)
	switch a.activePhase {
	case store.StatePreflight:
		phaseLabel = "PREFLIGHT (coletando contexto)"
	case store.StateDiscovery:
		phaseLabel = "DISCOVERY (mapeando arquitetura)"
	case store.StateSpec:
		phaseLabel = "SPEC (gerando especificação canônica)"
	case store.StateExecute:
		phaseLabel = "EXECUTE (aplicando plano em worktree)"
	case store.StateGate1:
		phaseLabel = "GATE 1 (checks determinísticos e scope guard)"
	case store.StateCritic:
		phaseLabel = "BLIND CRITIC (revisão independente)"
	case store.StateConsolidate:
		phaseLabel = "CONSOLIDATE (memória .koda/ e Spec As-Built)"
	case store.StateDelivery:
		phaseLabel = "DELIVERY (branch, commits e PR)"
	}

	agentInfo := a.activeAgentName
	if agentInfo == "" && a.opts.Config != nil {
		agentInfo = a.opts.Config.ActiveAgent
	}
	return fmt.Sprintf("%s %s (%02d:%02d) · %s — aguarde, acompanhe em Logs -p",
		a.spinner.View(), phaseLabel, mins, secs, agentInfo)
}

func (a *App) layoutDims() (leftW, rightW, bodyH, hDemands, hProjects, hAgents int) {
	w := a.width
	if w < 60 {
		w = 60
	}
	h := a.height
	if h < 18 {
		h = 18
	}

	if a.sidebarHidden {
		leftW = 0
		rightW = w
	} else {
		leftW = panes.Clamp((w*30)/100, 28, 42)
		rightW = w - leftW
	}

	bodyH = h - 2 // header (1) + footer (1)
	hAgents = panes.Clamp(len(a.agentsPane.Items)+2, 4, 7)
	hProjects = panes.Clamp(len(a.projectsPane.Items)+2, 4, 9)
	hDemands = bodyH - hAgents - hProjects
	for hDemands < 6 && (hProjects > 4 || hAgents > 4) {
		if hProjects > 4 {
			hProjects--
		} else {
			hAgents--
		}
		hDemands = bodyH - hAgents - hProjects
	}
	return
}

func (a *App) recalcLayout() {
	_, rightW, bodyH, _, _, _ := a.layoutDims()
	a.rightPane.SetSize(rightW, bodyH)
	a.newModal.SetWidth(a.width)
	a.projectModal.SetWidth(a.width)
	a.deleteModal.SetWidth(a.width)
	a.cmdPalette.SetWidth(a.width)
}

// View implements tea.Model.
func (a *App) View() string {
	backdrop := lipgloss.WithWhitespaceBackground(panes.ColorBG)
	if a.cmdPalette.Open {
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, a.cmdPalette.View(a.theme), backdrop)
	}
	if a.newModal.Open {
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, a.newModal.View(a.theme), backdrop)
	}
	if a.projectModal.Open {
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, a.projectModal.View(a.theme), backdrop)
	}
	if a.deleteModal.Open {
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, a.deleteModal.View(a.theme), backdrop)
	}
	if a.showHelp {
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, RenderHelpOverlay(a.theme, a.width), backdrop)
	}

	leftW, rightW, bodyH, hDemands, hProjects, hAgents := a.layoutDims()

	// Update live activity banner & resume eligibility before rendering right pane.
	a.rightPane.ActivityBannerText = a.formatActivityBanner()
	curRun := a.demandsPane.Current()
	a.rightPane.CanResume = a.activeSession == nil && curRun != nil && curRun.State != store.StateDone
	a.rightPane.Welcome = panes.WelcomeInfo{
		Projects:    a.projectsPane.Items,
		Agents:      a.agentsPane.Items,
		ActiveAgent: a.agentsPane.ActiveAgent,
	}
	if a.rightPane.Artifacts.Meta == nil && a.rightPane.ActiveTab == panes.TabSummary && a.rightPane.WelcomeNeedsRefresh() {
		a.rightPane.Theme = a.theme
		a.rightPane.RefreshViewport() // welcome dashboard reflects live projects/agents
	}

	var currentState store.RunState
	if curRun != nil {
		currentState = curRun.State
	}
	if a.activeSession != nil && a.activePhase != "" {
		currentState = a.activePhase
	}
	header := a.renderHeader(currentState)

	// Detail pane: pipeline line follows the selected demand (or the live phase of the active run).
	pipeState := currentState
	if curRun != nil && a.activeSession != nil && curRun.RunID != a.activeRunID {
		pipeState = curRun.State
	}
	if pk := (pipelineCacheKey{width: rightW - 4, state: pipeState, set: true}); pk != a.pipelineKey {
		a.pipelineKey, a.pipelineLine = pk, a.theme.RenderPipelineInline(rightW-4, pipeState)
	}
	a.rightPane.PipelineLine = a.pipelineLine
	rightCol := a.rightPane.View(a.theme, rightW, bodyH, a.focus == FocusRight)

	var body string
	if a.sidebarHidden {
		body = rightCol
	} else {
		a.demandsPane.ActiveGlyph = ""
		if a.activeSession != nil {
			a.demandsPane.ActiveGlyph = a.spinner.View()
		}
		p1 := a.demandsPane.View(a.theme, leftW, hDemands, a.focus == FocusDemands, a.activeRunID)
		p2 := a.projectsPane.View(a.theme, leftW, hProjects, a.focus == FocusProjects)
		p3 := a.agentsPane.View(a.theme, leftW, hAgents, a.focus == FocusAgents)
		leftCol := lipgloss.JoinVertical(lipgloss.Left, p1, p2, p3)
		body = lipgloss.JoinHorizontal(lipgloss.Top, leftCol, rightCol)
	}

	footer := a.renderFooter()

	return lipgloss.JoinVertical(lipgloss.Left, header, body, footer)
}

// renderHeader renders the top bar, cached by every input it reads (the elapsed timer
// changes the key once per second while a run is active).
func (a *App) renderHeader(currentState store.RunState) string {
	key := headerCacheKey{width: a.width, state: currentState, status: a.statusMsg, statusIsErr: a.statusIsErr, populated: true}
	if a.opts.Config != nil && a.opts.Config.ActiveAgent != "" {
		key.hasAgent, key.agent = true, a.opts.Config.ActiveAgent
		if ag, ok := a.opts.Config.Agents[key.agent]; ok && ag.Models.Orchestrator != "" {
			key.hasModels, key.orch, key.exec = true, ag.Models.Orchestrator, ag.Models.Executor
		}
	}
	if a.activeSession != nil && !a.activePhaseStarted.IsZero() {
		elapsed := time.Since(a.activePhaseStarted).Round(time.Second)
		key.elapsed = fmt.Sprintf("%02d:%02d", int(elapsed.Minutes()), int(elapsed.Seconds())%60)
	}
	if key == a.headerKey {
		return a.headerCache
	}

	// Header (Painéis layout): brand chip · active agent · state · mode ........ status · timer · ^K
	bg := panes.ColorBG
	sp := panes.StyleOnBG(bg, bg, false).Render(" ")

	headerLeft := panes.StyleOnBG(panes.ColorDarkText, panes.ColorAccent, true).Render(" ◆ KODA ") + sp + sp
	if a.opts.Config != nil && a.opts.Config.ActiveAgent != "" {
		name := a.opts.Config.ActiveAgent
		headerLeft += panes.StyleOnBG(panes.ColorWarn, bg, true).Render("★ ") + panes.StyleOnBG(panes.ColorText, bg, true).Render(name)
		if ag, ok := a.opts.Config.Agents[name]; ok && ag.Models.Orchestrator != "" {
			headerLeft += panes.StyleOnBG(panes.ColorMuted, bg, false).Render(fmt.Sprintf(" %s/%s", ag.Models.Orchestrator, ag.Models.Executor))
		}
		headerLeft += sp + sp
	}
	headerLeft += a.theme.StateBadge(currentState) + sp
	if panes.IsWorktreePhase(currentState) {
		headerLeft += panes.StyleOnBG(panes.ColorInfo, panes.ColorInfoSoft, true).Render(" WORKTREE ")
	} else {
		headerLeft += panes.StyleOnBG(panes.ColorMuted, panes.ColorSurfaceAlt, false).Render(" READ-ONLY ")
	}

	headerRight := panes.Keycap("^K") + panes.StyleOnBG(panes.ColorMuted, bg, false).Render(" comandos")
	if a.activeSession != nil && !a.activePhaseStarted.IsZero() {
		headerRight = panes.StyleOnBG(panes.ColorMuted, bg, false).Render("tempo ") +
			panes.StyleOnBG(panes.ColorSubtext, bg, true).Render(key.elapsed) +
			sp + sp + sp + headerRight
	}
	if avail := a.width - lipgloss.Width(headerLeft) - lipgloss.Width(headerRight) - 6; a.statusMsg != "" && avail >= 12 {
		fg := panes.ColorSubtext
		msg := a.statusMsg
		if a.statusIsErr {
			fg, msg = panes.ColorErr, "✗ "+msg
		}
		headerRight = panes.StyleOnBG(fg, bg, a.statusIsErr).Render(panes.Truncate(msg, avail)) + sp + sp + sp + headerRight
	}
	a.headerKey, a.headerCache = key, panes.FillLine(a.width, bg, headerLeft, headerRight)
	return a.headerCache
}

// renderFooter renders the key-hint bar, cached by width and focus.
func (a *App) renderFooter() string {
	key := footerCacheKey{width: a.width, projectHints: a.focus == FocusProjects, set: true}
	if key == a.footerKey {
		return a.footerCache
	}
	bg := panes.ColorBG
	// Footer (lazygit style): key · description │ … ............ ~/.koda
	hints := GlobalKeyHints()
	if key.projectHints {
		hints = ProjectKeyHints()
	}
	footerRight := panes.StyleOnBG(panes.ColorDim, bg, false).Render("~/.koda · 0-token gitops")
	fSep := panes.StyleOnBG(panes.ColorHairlineLo, bg, false).Render("  │  ")
	rightW := lipgloss.Width(footerRight)
	footerLeft, leftW := "", 0
	for i, h := range hints {
		part := panes.StyleOnBG(panes.ColorAccent, bg, true).Render(h.Key) + panes.StyleOnBG(panes.ColorMuted, bg, false).Render(" "+h.Desc)
		if i > 0 {
			part = fSep + part
		}
		partW := lipgloss.Width(part)
		if leftW+partW+rightW+4 > a.width {
			break
		}
		footerLeft += part
		leftW += partW
	}
	a.footerKey, a.footerCache = key, panes.FillLine(a.width, bg, footerLeft, footerRight)
	return a.footerCache
}

func waitForFSMEvent(runID string, ch <-chan orchestrator.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return fsmEventsClosedMsg{runID: runID}
		}
		return fsmEventMsg{runID: runID, ev: ev, ch: ch}
	}
}

func waitForFSMDone(runID string, ch <-chan orchestrator.Result) tea.Cmd {
	return func() tea.Msg {
		res := <-ch
		return fsmDoneMsg{runID: runID, res: res}
	}
}
