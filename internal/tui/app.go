package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"koda/internal/agents"
	"koda/internal/config"
	"koda/internal/contracts"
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

	spinner spinner.Model

	activeSession   *orchestrator.RunSession
	activeRunID     string
	cancelRequested bool
	showHelp        bool

	statusMsg   string
	statusIsErr bool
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
		opts:      opts,
		theme:     panes.DefaultTheme(),
		width:     120,
		height:    36,
		focus:     FocusDemands,
		rightPane: panes.NewRightPane(),
		newModal:  modals.NewDemand(opts.ProjectsFile, opts.Config),
		spinner:   sp,
		statusMsg: "Pronto. Pressione [n] para iniciar uma Nova Demanda.",
	}
	app.projectsPane.SetProjects(opts.ProjectsFile)
	app.agentsPane.SetConfig(opts.Config)
	app.reloadRuns("")
	app.recalcLayout()
	return app
}

// Run launches the Bubble Tea program in alt-screen mode.
func Run(opts Options) error {
	app := NewApp(opts)
	p := tea.NewProgram(app, tea.WithAltScreen())
	_, err := p.Run()
	return err
}

// Init implements tea.Model.
func (a *App) Init() tea.Cmd {
	return a.spinner.Tick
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
		return a, cmd

	case fsmEventMsg:
		return a.handleFSMEvent(msg)

	case fsmEventsClosedMsg:
		return a, nil

	case fsmDoneMsg:
		return a.handleFSMDone(msg)

	case actionErrorMsg:
		a.setStatus(msg.err.Error(), true)
		return a, nil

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

	// If typing inside an inline right-pane input (question note / spec revision), route directly.
	if a.rightPane.IsTyping() {
		handled, cmd, action := a.rightPane.HandleInput(msg)
		if handled {
			return a.dispatchRightAction(action, cmd)
		}
	}

	// Global shortcuts
	switch msg.String() {
	case "q":
		if a.activeSession != nil {
			a.setStatus("Run ativa em andamento. Use Ctrl+C para cancelar antes de sair.", true)
			return a, nil
		}
		return a, tea.Quit
	case "?":
		a.showHelp = true
		return a, nil
	case "n":
		prefill := ""
		if a.focus == FocusProjects {
			if proj := a.projectsPane.Current(); proj != nil {
				prefill = "@" + proj.ID + " "
			}
		}
		a.newModal.RefreshOptions(a.opts.ProjectsFile, a.opts.Config)
		return a, a.newModal.Show(prefill)
	case "1":
		a.focus = FocusDemands
		return a, nil
	case "2":
		a.focus = FocusProjects
		return a, nil
	case "3":
		a.focus = FocusAgents
		return a, nil
	case "4":
		a.focus = FocusRight
		return a, nil
	case "[":
		a.rightPane.PrevTab()
		return a, nil
	case "]":
		a.rightPane.NextTab()
		return a, nil
	case "R":
		a.reloadAllFromDisk()
		return a, nil
	}

	// Focus-specific navigation
	switch a.focus {
	case FocusDemands:
		switch msg.String() {
		case "j", "down":
			a.demandsPane.Move(1)
			a.loadSelectedRunArtifacts()
		case "k", "up":
			a.demandsPane.Move(-1)
			a.loadSelectedRunArtifacts()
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
	if a.activeSession == nil {
		a.setStatus("Nenhuma sessão FSM ativa para receber esta ação.", true)
		return a, baseCmd
	}

	sess := a.activeSession
	runID := sess.RunID()

	switch action {
	case "answers":
		rep := a.rightPane.BuildAnswersReport(runID)
		a.rightPane.QuestionsActive = false
		a.rightPane.EditingNote = false
		a.setStatus("Respostas enviadas! Gerando Spec...", false)
		return a, tea.Batch(baseCmd, func() tea.Msg {
			if err := sess.SubmitAnswers(rep); err != nil {
				return actionErrorMsg{err: err}
			}
			return nil
		})

	case "spec_approve":
		a.rightPane.SpecApprovalActive = false
		a.setStatus("Spec aprovada! Executando ChangePlan em worktree...", false)
		return a, tea.Batch(baseCmd, func() tea.Msg {
			if err := sess.SubmitSpecDecision(orchestrator.SpecDecision{
				Action:   "approve",
				Approved: true,
			}); err != nil {
				return actionErrorMsg{err: err}
			}
			return nil
		})

	case "spec_revise":
		fb := strings.TrimSpace(a.rightPane.RevisionInput.Value())
		a.rightPane.SpecApprovalActive = false
		a.setStatus("Solicitando revisão da Spec com feedback...", false)
		return a, tea.Batch(baseCmd, func() tea.Msg {
			if err := sess.SubmitSpecDecision(orchestrator.SpecDecision{
				Action:   "revise",
				Feedback: fb,
			}); err != nil {
				return actionErrorMsg{err: err}
			}
			return nil
		})

	case "spec_cancel":
		a.rightPane.SpecApprovalActive = false
		a.setStatus("Cancelando run na aprovação de Spec...", true)
		return a, tea.Batch(baseCmd, func() tea.Msg {
			if err := sess.SubmitSpecDecision(orchestrator.SpecDecision{
				Action: "cancel",
			}); err != nil {
				return actionErrorMsg{err: err}
			}
			return nil
		})

	case "delivery":
		strat := a.rightPane.SelectedDeliveryStrategy()
		a.rightPane.DeliveryApprovalActive = false
		a.setStatus(fmt.Sprintf("Executando Delivery determinístico (%s)...", strat), false)
		return a, tea.Batch(baseCmd, func() tea.Msg {
			if err := sess.SubmitDeliveryDecision(orchestrator.DeliveryDecision{
				Strategy: strat,
			}); err != nil {
				return actionErrorMsg{err: err}
			}
			return nil
		})
	}

	return a, baseCmd
}

func (a *App) startDemand(prompt, agentOverride string) tea.Cmd {
	if a.activeSession != nil {
		a.setStatus("Já existe uma demanda em execução. Aguarde concluir ou cancele com Ctrl+C.", true)
		return nil
	}
	if a.opts.Config == nil || a.opts.ProjectsFile == nil || a.opts.Store == nil {
		a.setStatus("Workspace KODA não carregado (execute 'koda init').", true)
		return nil
	}

	agentName := strings.TrimSpace(agentOverride)
	if agentName == "" {
		agentName = a.opts.Config.ActiveAgent
	}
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

	sess, err := engine.Start(context.Background(), orchestrator.StartOptions{
		Prompt:        prompt,
		AgentOverride: agentName,
	})
	if err != nil {
		a.setStatus(fmt.Sprintf("Erro ao iniciar demanda: %v", err), true)
		return nil
	}

	a.activeSession = sess
	a.activeRunID = sess.RunID()
	a.cancelRequested = false
	a.rightPane.LiveLogs = nil
	a.rightPane.QuestionsActive = false
	a.rightPane.SpecApprovalActive = false
	a.rightPane.DeliveryApprovalActive = false

	a.reloadRuns(a.activeRunID)
	a.rightPane.AppendLog(fmt.Sprintf("[KODA] Run %s iniciada (agent=%s)", a.activeRunID, agentName))
	a.rightPane.SetTab(panes.TabLogs)
	a.setStatus(fmt.Sprintf("Demanda %s iniciada (%s)...", a.activeRunID, agentName), false)

	return tea.Batch(
		waitForFSMEvent(a.activeRunID, sess.Events()),
		waitForFSMDone(a.activeRunID, sess.Done()),
	)
}

func (a *App) handleFSMEvent(msg fsmEventMsg) (tea.Model, tea.Cmd) {
	ev := msg.ev
	ts := ev.Timestamp.Format("15:04:05")

	switch ev.Type {
	case orchestrator.EventStateChanged:
		line := fmt.Sprintf("[%s] STATE %s -> %s", ts, ev.PrevState, ev.State)
		if ev.Message != "" {
			line += ": " + ev.Message
		}
		a.rightPane.AppendLog(line)
		a.setStatus(fmt.Sprintf("%s: %s", ev.State, ev.Message), false)
		a.reloadRuns(a.selectedRunIDOr(msg.runID))

	case orchestrator.EventArtifactWritten:
		a.rightPane.AppendLog(fmt.Sprintf("[%s] ARTIFACT %s (%s)", ts, ev.Artifact, ev.Phase))
		a.loadSelectedRunArtifacts()

	case orchestrator.EventAgentStream:
		if ev.Stream != nil && strings.TrimSpace(ev.Stream.Text) != "" {
			prefix := ev.Phase
			if ev.Project != "" {
				prefix += "/@" + ev.Project
			}
			a.rightPane.AppendLog(fmt.Sprintf("[%s] [%s] %s", ts, prefix, ev.Stream.Text))
		}

	case orchestrator.EventLog:
		a.rightPane.AppendLog(fmt.Sprintf("[%s] %s", ts, ev.Message))

	case orchestrator.EventGate1Result:
		if ev.Gate1 != nil {
			a.rightPane.AppendLog(fmt.Sprintf("[%s] GATE 1 (pass %d): passed=%v checks=%d scope_violations=%d",
				ts, ev.Gate1.Pass, ev.Gate1.Passed, len(ev.Gate1.ProjectChecks), len(ev.Gate1.ScopeViolations)))
			a.loadSelectedRunArtifacts()
		}

	case orchestrator.EventReviewResult:
		if ev.Review != nil {
			a.rightPane.AppendLog(fmt.Sprintf("[%s] BLIND CRITIC (pass %d): verdict=%s defects=%d",
				ts, ev.Review.Pass, ev.Review.Verdict, len(ev.Review.Defects)))
			a.loadSelectedRunArtifacts()
		}

	case orchestrator.EventConsolidationResult:
		a.rightPane.AppendLog(fmt.Sprintf("[%s] CONSOLIDATE concluído", ts))
		a.loadSelectedRunArtifacts()

	case orchestrator.EventDeliveryResult:
		a.rightPane.AppendLog(fmt.Sprintf("[%s] DELIVERY concluído", ts))
		a.loadSelectedRunArtifacts()

	case orchestrator.EventAwaitingHuman:
		a.rightPane.AppendLog(fmt.Sprintf("[%s] CHECKPOINT %s: %s", ts, ev.State, ev.Message))
		a.reloadRuns(msg.runID)
		a.focus = FocusRight
		switch ev.State {
		case store.StateAwaitingAnswers:
			a.rightPane.InitQuestionsForm(a.rightPane.Artifacts.Questions)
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

	case orchestrator.EventError:
		a.rightPane.AppendLog(fmt.Sprintf("[%s] ERROR: %v", ts, ev.Err))
		a.setStatus(fmt.Sprintf("Erro: %v", ev.Err), true)
	}

	if a.activeSession != nil && a.activeSession.RunID() == msg.runID {
		return a, waitForFSMEvent(msg.runID, a.activeSession.Events())
	}
	return a, nil
}

func (a *App) handleFSMDone(msg fsmDoneMsg) (tea.Model, tea.Cmd) {
	a.activeSession = nil
	a.activeRunID = ""
	a.cancelRequested = false
	a.rightPane.QuestionsActive = false
	a.rightPane.SpecApprovalActive = false
	a.rightPane.DeliveryApprovalActive = false

	a.reloadRuns(msg.runID)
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

	return a, nil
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

func (a *App) reloadAllFromDisk() {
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
	a.reloadRuns(a.selectedRunIDOr(""))
	a.setStatus("Workspace recarregado do disco.", false)
}

func (a *App) reloadRuns(selectRunID string) {
	if a.opts.Store == nil {
		return
	}
	runs, err := a.opts.Store.ListRuns()
	if err != nil {
		return
	}
	a.demandsPane.Runs = runs
	if selectRunID != "" {
		a.demandsPane.SelectByID(selectRunID)
	} else if a.demandsPane.Selected >= len(runs) && len(runs) > 0 {
		a.demandsPane.Selected = len(runs) - 1
	}
	a.loadSelectedRunArtifacts()
}

func (a *App) selectedRunIDOr(fallback string) string {
	if cur := a.demandsPane.Current(); cur != nil {
		return cur.RunID
	}
	return fallback
}

func (a *App) loadSelectedRunArtifacts() {
	cur := a.demandsPane.Current()
	if cur == nil || a.opts.Store == nil {
		a.rightPane.Artifacts = panes.RunArtifacts{}
		a.rightPane.RefreshViewport()
		return
	}

	art := panes.RunArtifacts{
		Meta:      cur,
		Worktrees: a.rightPane.Artifacts.Worktrees,
	}
	st := a.opts.Store
	runID := cur.RunID

	if raw, err := st.ReadArtifact(runID, "01-context.md"); err == nil {
		art.ContextMD = string(raw)
	}
	if raw, err := st.ReadArtifact(runID, "02-discovery.md"); err == nil {
		art.DiscoveryMD = string(raw)
	}
	if raw, err := st.ReadArtifact(runID, "03-questions.json"); err == nil {
		var qr contracts.QuestionsReport
		if json.Unmarshal(raw, &qr) == nil {
			art.Questions = &qr
		}
	}
	if raw, err := st.ReadArtifact(runID, "04-answers.json"); err == nil {
		var ar contracts.AnswersReport
		if json.Unmarshal(raw, &ar) == nil {
			art.Answers = &ar
		}
	}
	if raw, err := st.ReadArtifact(runID, "05-spec.json"); err == nil {
		var sp contracts.Spec
		if json.Unmarshal(raw, &sp) == nil {
			art.Spec = &sp
		}
	}
	if raw, err := st.ReadArtifact(runID, "05-spec.md"); err == nil {
		art.SpecMD = string(raw)
	}
	if raw, err := st.ReadArtifact(runID, "06-execution.log"); err == nil {
		art.ExecutionLog = string(raw)
	}
	if raw, err := st.ReadArtifact(runID, "06-gate1.json"); err == nil {
		var g1 contracts.Gate1Report
		if json.Unmarshal(raw, &g1) == nil {
			art.Gate1 = &g1
		}
	}
	if raw, err := st.ReadArtifact(runID, "07-review.json"); err == nil {
		var rv contracts.ReviewReport
		if json.Unmarshal(raw, &rv) == nil {
			art.Review = &rv
		}
	}
	if raw, err := st.ReadArtifact(runID, "08-consolidation.json"); err == nil {
		var cr contracts.ConsolidationReport
		if json.Unmarshal(raw, &cr) == nil {
			art.Consolidation = &cr
		}
	}
	if raw, err := st.ReadArtifact(runID, "09-delivery.json"); err == nil {
		var dr contracts.DeliveryReport
		if json.Unmarshal(raw, &dr) == nil {
			art.Delivery = &dr
		}
	}

	a.rightPane.Artifacts = art
	a.rightPane.RefreshViewport()
}

func (a *App) setStatus(msg string, isErr bool) {
	a.statusMsg = msg
	a.statusIsErr = isErr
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

	leftW = (w * 30) / 100
	if leftW < 26 {
		leftW = 26
	}
	if leftW > 46 {
		leftW = 46
	}
	rightW = w - leftW
	if rightW < 34 {
		rightW = 34
	}

	bodyH = h - 2 // header (1) + footer (1)
	hDemands = (bodyH * 46) / 100
	hProjects = (bodyH * 28) / 100
	hAgents = bodyH - hDemands - hProjects
	if hDemands < 5 {
		hDemands = 5
	}
	if hProjects < 4 {
		hProjects = 4
	}
	if hAgents < 4 {
		hAgents = 4
	}
	return
}

func (a *App) recalcLayout() {
	_, rightW, bodyH, _, _, _ := a.layoutDims()
	a.rightPane.SetSize(rightW, bodyH)
	a.newModal.SetWidth(a.width)
}

// View implements tea.Model.
func (a *App) View() string {
	if a.newModal.Open {
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, a.newModal.View(a.theme))
	}
	if a.showHelp {
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, RenderHelpOverlay(a.theme, a.width))
	}

	leftW, rightW, bodyH, hDemands, hProjects, hAgents := a.layoutDims()

	// Header
	agentName := "-"
	if a.opts.Config != nil && a.opts.Config.ActiveAgent != "" {
		agentName = a.opts.Config.ActiveAgent
	}
	var stateBadge string
	if cur := a.demandsPane.Current(); cur != nil {
		stateBadge = a.theme.StateBadge(cur.State)
	} else {
		stateBadge = a.theme.StateBadge("")
	}
	runIndicator := ""
	if a.activeSession != nil {
		runIndicator = " " + a.spinner.View() + " " + a.activeRunID
	}
	statusText := a.statusMsg
	if a.statusIsErr {
		statusText = a.theme.ErrorText.Render(statusText)
	} else {
		statusText = a.theme.HeaderMeta.Render(statusText)
	}
	headerLine := fmt.Sprintf("%s  %s  %s%s  │  %s",
		a.theme.HeaderBrand.Render("KODA"),
		a.theme.HeaderMeta.Render("agent:"+agentName),
		stateBadge,
		runIndicator,
		statusText,
	)
	header := a.theme.Header.Width(a.width).Render(headerLine)

	// Left 30% column: [1] Demandas, [2] Projetos (@), [3] Agentes & Modelos
	p1 := a.demandsPane.View(a.theme, leftW, hDemands, a.focus == FocusDemands, a.activeRunID)
	p2 := a.projectsPane.View(a.theme, leftW, hProjects, a.focus == FocusProjects)
	p3 := a.agentsPane.View(a.theme, leftW, hAgents, a.focus == FocusAgents)
	leftCol := lipgloss.JoinVertical(lipgloss.Left, p1, p2, p3)

	// Right 70% panel
	rightCol := a.rightPane.View(a.theme, rightW, bodyH, a.focus == FocusRight)

	body := lipgloss.JoinHorizontal(lipgloss.Top, leftCol, rightCol)

	// Footer
	hints := GlobalKeyHints()
	hintParts := make([]string, len(hints))
	for i, h := range hints {
		hintParts[i] = a.theme.FormatKeyHint(h.Key, h.Desc)
	}
	footer := a.theme.Footer.Width(a.width).Render(strings.Join(hintParts, "  "))

	return lipgloss.JoinVertical(lipgloss.Left, header, body, footer)
}

func waitForFSMEvent(runID string, ch <-chan orchestrator.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return fsmEventsClosedMsg{runID: runID}
		}
		return fsmEventMsg{runID: runID, ev: ev}
	}
}

func waitForFSMDone(runID string, ch <-chan orchestrator.Result) tea.Cmd {
	return func() tea.Msg {
		res := <-ch
		return fsmDoneMsg{runID: runID, res: res}
	}
}
