package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"bitrail/internal/core/bus"
	"bitrail/internal/core/engine"
	"bitrail/internal/core/router"
	"bitrail/internal/store"
)

var (
	styleBorder  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("60")).Padding(0, 1)
	styleHeader  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("111"))
	stylePlan    = lipgloss.NewStyle().Foreground(lipgloss.Color("117"))
	styleOverride = lipgloss.NewStyle().Foreground(lipgloss.Color("221")).Bold(true)
	styleSel     = lipgloss.NewStyle().Background(lipgloss.Color("236")).Foreground(lipgloss.Color("255")).Bold(true)
	styleDim     = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	styleWarn    = lipgloss.NewStyle().Foreground(lipgloss.Color("215")).Bold(true)
	styleOK      = lipgloss.NewStyle().Foreground(lipgloss.Color("114")).Bold(true)
	styleErr     = lipgloss.NewStyle().Foreground(lipgloss.Color("204")).Bold(true)
)

type focusMode int

const (
	focusPrompt focusMode = iota
	focusDemands
)

type busEventMsg struct{ ev bus.Event }
type tickMsg time.Time
type attachFinishedMsg struct {
	demandID string
	err      error
}

// App is a strict Thin Client in Bubble Tea consuming only ControlPlane + EventBus.
type App struct {
	cp     *engine.ControlPlane
	evCh   <-chan bus.Event
	unsub  func()

	width  int
	height int
	focus  focusMode

	input       textinput.Model
	agents      []string
	agentIdx    int
	override    *router.Override
	preview     *engine.PlanPreview
	previewErr  string

	demands     []*store.Demand
	selectedIdx int
	statusMsg   string
	statusIsErr bool
}

// NewApp constructs the thin-client Cockpit TUI wired to cp.
func NewApp(cp *engine.ControlPlane) *App {
	ti := textinput.New()
	ti.Placeholder = "Digite @projeto e descreva o problema (BitRail infere lane, skills e worktree)..."
	ti.Focus()
	ti.CharLimit = 2000

	agents := []string{"claude", "agy", "codex"}
	agentIdx := 0
	if cfg := cp.GlobalConfig(); cfg != nil {
		for i, a := range agents {
			if a == cfg.DefaultAgent {
				agentIdx = i
				break
			}
		}
	}

	evCh, unsub := cp.Bus().Subscribe(128)
	app := &App{
		cp:       cp,
		evCh:     evCh,
		unsub:    unsub,
		width:    100,
		height:   30,
		focus:    focusPrompt,
		input:    ti,
		agents:   agents,
		agentIdx: agentIdx,
	}
	app.refreshDemands()
	app.refreshPreview()
	return app
}

// Run launches the Bubble Tea Mission Control Cockpit.
func Run(cp *engine.ControlPlane) error {
	app := NewApp(cp)
	defer app.unsub()
	p := tea.NewProgram(app, tea.WithAltScreen())
	_, err := p.Run()
	return err
}

func (a *App) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, a.waitEvent(), a.tick())
}

func (a *App) waitEvent() tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-a.evCh
		if !ok {
			return nil
		}
		return busEventMsg{ev: ev}
	}
}

func (a *App) tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height
		a.input.Width = max(20, msg.Width-10)
		return a, nil

	case tickMsg:
		return a, a.tick()

	case busEventMsg:
		a.refreshDemands()
		if msg.ev.Type == bus.EventDemandBlocked || msg.ev.Type == bus.EventDemandFailed {
			a.statusMsg = msg.ev.Message
			a.statusIsErr = true
		} else if msg.ev.Type == bus.EventDemandDone || msg.ev.Type == bus.EventDemandPhase {
			a.statusMsg = fmt.Sprintf("[%s] %s: %s", msg.ev.DemandID, msg.ev.Phase, msg.ev.Message)
			a.statusIsErr = false
		}
		return a, a.waitEvent()

	case attachFinishedMsg:
		a.refreshDemands()
		if msg.err != nil {
			a.statusMsg = fmt.Sprintf("Attach error (%s): %v", msg.demandID, msg.err)
			a.statusIsErr = true
		} else {
			a.statusMsg = fmt.Sprintf("Detached from %s (sessão continua em background)", msg.demandID)
			a.statusIsErr = false
		}
		return a, nil

	case tea.KeyMsg:
		return a.handleKey(msg)
	}
	return a, nil
}

func (a *App) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "ctrl+c":
		if a.focus == focusPrompt && a.input.Value() != "" {
			a.input.SetValue("")
			a.override = nil
			a.refreshPreview()
			return a, nil
		}
		a.cp.Shutdown()
		return a, tea.Quit

	case "ctrl+a":
		a.agentIdx = (a.agentIdx + 1) % len(a.agents)
		a.statusMsg = "CLI ativo -> " + a.agents[a.agentIdx]
		a.statusIsErr = false
		return a, nil

	case "ctrl+l":
		a.cycleLaneOverride()
		return a, nil

	case "ctrl+b":
		a.toggleCriticOverride()
		return a, nil

	case "tab":
		if a.focus == focusPrompt {
			if a.autocompleteMention() {
				a.refreshPreview()
				return a, nil
			}
			a.focus = focusDemands
			a.input.Blur()
			return a, nil
		}
		a.focus = focusPrompt
		a.input.Focus()
		return a, nil
	}

	if a.focus == focusDemands {
		return a.handleDemandsKey(key)
	}
	return a.handlePromptKey(msg)
}

func (a *App) handlePromptKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if a.input.Value() != "" {
			a.input.SetValue("")
			a.override = nil
			a.refreshPreview()
			return a, nil
		}
		if a.statusMsg != "" {
			a.statusMsg = ""
			a.statusIsErr = false
			return a, nil
		}
		a.cp.Shutdown()
		return a, tea.Quit

	case "down":
		if len(a.demands) > 0 {
			a.focus = focusDemands
			a.input.Blur()
			return a, nil
		}

	case "enter":
		prompt := strings.TrimSpace(a.input.Value())
		if prompt == "" {
			if sel := a.selectedDemand(); sel != nil {
				return a, a.openOrResumeSelected(sel)
			}
			return a, nil
		}
		dem, err := a.cp.Submit(context.Background(), engine.SubmitRequest{
			Prompt:        prompt,
			Agent:         a.agents[a.agentIdx],
			Override:      a.override,
			AutoBootstrap: true,
			AutoApprove:   false,
			Cols:          a.width,
			Rows:          a.height,
		})
		if err != nil {
			a.statusMsg = err.Error()
			a.statusIsErr = true
			return a, nil
		}
		a.input.SetValue("")
		a.override = nil
		a.refreshDemands()
		a.selectedIdx = 0
		a.refreshPreview()
		a.statusMsg = fmt.Sprintf("Demanda %s criada (%s) · Enter para Attach (Ctrl+\\ ou Ctrl+] para voltar)", dem.ID, dem.Lane)
		a.statusIsErr = false
		return a, nil
	}

	var cmd tea.Cmd
	a.input, cmd = a.input.Update(msg)
	a.refreshPreview()
	return a, cmd
}

func (a *App) handleDemandsKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q":
		a.cp.Shutdown()
		return a, tea.Quit
	case "esc":
		if a.statusMsg != "" {
			a.statusMsg = ""
			a.statusIsErr = false
			return a, nil
		}
		a.cp.Shutdown()
		return a, tea.Quit
	case "i", "n":
		a.focus = focusPrompt
		a.input.Focus()
		return a, nil
	case "up", "k":
		if a.selectedIdx > 0 {
			a.selectedIdx--
		} else {
			a.focus = focusPrompt
			a.input.Focus()
		}
	case "down", "j":
		if a.selectedIdx < len(a.demands)-1 {
			a.selectedIdx++
		}
	case "enter", "r":
		if sel := a.selectedDemand(); sel != nil {
			return a, a.openOrResumeSelected(sel)
		}
	case "y":
		if sel := a.selectedDemand(); sel != nil {
			if err := a.cp.Approve(sel.ID); err != nil {
				a.statusMsg = err.Error()
				a.statusIsErr = true
			} else {
				a.statusMsg = "Plano aprovado para " + sel.ID
				a.statusIsErr = false
			}
		}
	case "x":
		if sel := a.selectedDemand(); sel != nil {
			if err := a.cp.CancelDemand(sel.ID); err != nil {
				a.statusMsg = err.Error()
				a.statusIsErr = true
			} else {
				a.statusMsg = "Cancelamento enviado para " + sel.ID
				a.statusIsErr = false
			}
		}
	case "c":
		if sel := a.selectedDemand(); sel != nil {
			if err := a.cp.CleanupWorktree(context.Background(), sel.ID, false); err != nil {
				a.statusMsg = "Worktree protegido: " + err.Error()
				a.statusIsErr = true
			} else {
				a.statusMsg = "Worktree limpo com segurança para " + sel.ID
				a.statusIsErr = false
			}
		}
	}
	return a, nil
}

func (a *App) openOrResumeSelected(sel *store.Demand) tea.Cmd {
	if sel == nil {
		return nil
	}
	if sel.Phase == store.PhaseAwaitingApproval {
		_ = a.cp.Approve(sel.ID)
		return a.attachCmd(sel.ID)
	}
	if a.cp.HasLiveSession(sel.ID) || (!sel.Phase.IsTerminal() && sel.Phase != store.PhaseBlocked) {
		return a.attachCmd(sel.ID)
	}
	// Finished/interrupted demand: resume via persisted native_session_id when available.
	if err := a.cp.ResumeDemand(context.Background(), sel.ID, a.width, a.height); err != nil {
		a.statusMsg = err.Error()
		a.statusIsErr = true
		return nil
	}
	a.refreshDemands()
	a.statusMsg = fmt.Sprintf("Retomando sessão de %s...", sel.ID)
	a.statusIsErr = false
	return a.attachCmd(sel.ID)
}

func (a *App) attachCmd(demandID string) tea.Cmd {
	cmd := &ptyAttachCommand{cp: a.cp, demandID: demandID}
	return tea.Exec(cmd, func(err error) tea.Msg {
		return attachFinishedMsg{demandID: demandID, err: err}
	})
}

func (a *App) cycleLaneOverride() {
	order := []router.Lane{"", router.LaneFast, router.LanePlan, router.LaneInspect}
	var cur router.Lane
	if a.override != nil {
		cur = a.override.Lane
	}
	next := order[1]
	for i, l := range order {
		if l == cur {
			next = order[(i+1)%len(order)]
			break
		}
	}
	if a.override == nil {
		a.override = &router.Override{}
	}
	a.override.Lane = next
	if a.override.Lane == "" && a.override.BlindCritic == nil {
		a.override = nil
	}
	a.refreshPreview()
}

func (a *App) toggleCriticOverride() {
	if a.override == nil {
		a.override = &router.Override{}
	}
	cur := true
	if a.preview != nil && a.preview.Plan != nil {
		cur = a.preview.Plan.BlindCritic
	}
	next := !cur
	a.override.BlindCritic = &next
	a.refreshPreview()
}

func (a *App) autocompleteMention() bool {
	val := a.input.Value()
	idx := strings.LastIndex(val, "@")
	if idx < 0 {
		return false
	}
	prefix := strings.ToLower(val[idx+1:])
	if strings.Contains(prefix, " ") {
		return false
	}
	for _, alias := range a.cp.GlobalConfig().SortedAliases() {
		if strings.HasPrefix(strings.ToLower(alias), prefix) {
			a.input.SetValue(val[:idx] + "@" + alias + " ")
			a.input.CursorEnd()
			return true
		}
	}
	return false
}

func (a *App) refreshPreview() {
	val := strings.TrimSpace(a.input.Value())
	if val == "" {
		a.preview = nil
		a.previewErr = ""
		return
	}
	p, err := a.cp.PreviewPlan(val, a.override)
	if err != nil {
		a.preview = nil
		a.previewErr = err.Error()
		return
	}
	a.preview = p
	a.previewErr = ""
}

func (a *App) refreshDemands() {
	list, err := a.cp.ListDemands(context.Background(), 30)
	if err == nil {
		a.demands = list
		if a.selectedIdx >= len(a.demands) {
			a.selectedIdx = max(0, len(a.demands)-1)
		}
	}
}

func (a *App) selectedDemand() *store.Demand {
	if len(a.demands) == 0 || a.selectedIdx < 0 || a.selectedIdx >= len(a.demands) {
		return nil
	}
	return a.demands[a.selectedIdx]
}

func (a *App) View() string {
	w := max(72, a.width-2)

	// 1. Header + Prompt + 1-line RF-02 Auto-Triage Preview
	hdr := styleHeader.Render(fmt.Sprintf("BitRail Mission Control  ·  CLI: %s  ·  Detach: Ctrl+\\ ou Ctrl+]", a.agents[a.agentIdx]))
	promptLine := "❯ " + a.input.View()

	var planLine string
	switch {
	case a.previewErr != "":
		planLine = styleErr.Render("! " + a.previewErr)
	case a.preview != nil:
		st := stylePlan
		if a.preview.Plan.Overridden {
			st = styleOverride
		}
		boot := ""
		if a.preview.NeedsBootstrap {
			boot = "  " + styleWarn.Render("[auto-bootstrap]")
		}
		planLine = st.Render(a.preview.SummaryOneLine) + boot + "  " + styleDim.Render("(^L lane · ^B critic)")
	default:
		planLine = styleDim.Render("[auto-triage pronto · digite @projeto + objetivo · ^A CLI · ^L override lane · ^B critic]")
	}
	topBox := styleBorder.Width(w).Render(hdr + "\n" + promptLine + "\n" + planLine)

	// 2. Live Demands Table (RF-04)
	listH := max(5, (a.height-12)/2)
	var rows []string
	if len(a.demands) == 0 {
		rows = append(rows, styleDim.Render("Nenhuma demanda registrada ainda. Digite @projeto e pressione Enter."))
	} else {
		for i, d := range a.demands {
			if i >= listH {
				break
			}
			projs := "@" + strings.Join(d.Projects, ",@")
			elapsed := formatElapsed(d)
			inputBadge := ""
			if d.NeedsInput {
				inputBadge = styleWarn.Render(" [INPUT]")
			}
			phaseStr := renderPhase(d.Phase)
			line := fmt.Sprintf(" %-19s %-14s %-7s %-18s %6s%s", d.ID, truncate(projs, 14), d.Lane, phaseStr, elapsed, inputBadge)
			if i == a.selectedIdx {
				line = styleSel.Width(w - 2).Render("▸" + line)
			} else {
				line = " " + line
			}
			rows = append(rows, line)
		}
	}
	demandsBox := styleBorder.Width(w).Render(styleHeader.Render("Demandas Live") + "\n" + strings.Join(rows, "\n"))

	// 3. Live Session Tail Panel (RF-04)
	tailH := max(3, a.height-15-len(rows))
	var tailTitle string
	var tailLines []string
	if sel := a.selectedDemand(); sel != nil {
		tailTitle = fmt.Sprintf("Live Tail · %s (%s)", sel.ID, sel.Branch)
		tailLines = a.cp.TailDemand(sel.ID, tailH)
		if len(tailLines) == 0 {
			if sel.ErrorMsg != "" {
				tailLines = []string{styleErr.Render(sel.ErrorMsg)}
			} else {
				tailLines = []string{styleDim.Render("(sem saída live no ring buffer; pressione Enter para Attach/Resume)")}
			}
		}
	} else {
		tailTitle = "Live Tail"
		tailLines = []string{styleDim.Render("Selecione uma demanda para acompanhar a saída em tempo real.")}
	}
	tailBox := styleBorder.Width(w).Render(styleHeader.Render(tailTitle) + "\n" + strings.Join(tailLines, "\n"))

	// 4. Dedicated Status Line + Persistent Key Help Palette (NEVER hidden by status/error messages)
	statusLine := styleDim.Render("Pronto.")
	if a.statusMsg != "" {
		msg := truncate(a.statusMsg, max(20, w-4))
		if a.statusIsErr {
			statusLine = styleErr.Render("✖ " + msg)
		} else {
			statusLine = styleOK.Render("✓ " + msg)
		}
	}
	helpLine := styleDim.Render("Enter Attach/Resume · Tab Foco · y Aprovar · x Cancelar · c Limpar WT · ^A CLI · ^L Lane · ^B Critic · q Sair")
	return topBox + "\n" + demandsBox + "\n" + tailBox + "\n " + statusLine + "\n " + helpLine
}

func renderPhase(p store.DemandPhase) string {
	switch p {
	case store.PhaseDone:
		return styleOK.Render(string(p))
	case store.PhaseBlocked, store.PhaseFailed:
		return styleErr.Render(string(p))
	case store.PhaseAwaitingApproval:
		return styleWarn.Render(string(p))
	default:
		return string(p)
	}
}

func formatElapsed(d *store.Demand) string {
	end := time.Now().UTC()
	if d.FinishedAt != nil {
		end = *d.FinishedAt
	}
	dur := end.Sub(d.CreatedAt).Round(time.Second)
	if dur < 0 {
		dur = 0
	}
	return dur.String()
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return s[:maxLen]
	}
	return s[:maxLen-1] + "…"
}
