package panes

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	"koda/internal/contracts"
	"koda/internal/store"
)

// RightTab identifies one of the 5 tabs in the right detail pane (70%).
type RightTab int

const (
	TabSummary RightTab = iota
	TabQuestions
	TabSpec
	TabLogs
	TabDiffPR
)

var rightTabLabels = []string{
	"Resumo",
	"Perguntas",
	"Spec",
	"Logs -p",
	"Diff & PR",
}

// DeliveryStrategies lists the deterministic delivery options in display order.
var DeliveryStrategies = []string{
	"commit_push_pr",
	"commit_push",
	"commit_only",
	"discard",
}

// RunArtifacts holds the loaded artifacts for the currently inspected run.
type RunArtifacts struct {
	Meta          *store.RunMeta
	ContextMD     string
	DiscoveryMD   string
	Questions     *contracts.QuestionsReport
	Answers       *contracts.AnswersReport
	Spec          *contracts.Spec
	SpecMD        string
	ExecutionLog  string
	Gate1         *contracts.Gate1Report
	Review        *contracts.ReviewReport
	Consolidation *contracts.ConsolidationReport
	Delivery      *contracts.DeliveryReport
	Worktrees     map[string]string
}

// QuestionDraft stores the interactive form state for one clarifying question.
type QuestionDraft struct {
	Question        contracts.Question
	OptionCursor    int
	SelectedOptions map[int]bool
	CustomInput     textinput.Model
}

// RightPane manages the 70% right panel with 5 tabs, scrollable viewports,
// glamour Markdown rendering, and interactive human checkpoints.
type RightPane struct {
	ActiveTab RightTab
	Viewport  viewport.Model

	Width  int
	Height int

	Artifacts RunArtifacts
	LiveLogs  []string

	// Interactive state for AWAITING_ANSWERS
	QuestionsActive bool
	QuestionIdx     int
	Drafts          []QuestionDraft
	EditingNote     bool

	// Interactive state for AWAITING_SPEC_APPROVAL
	SpecApprovalActive bool
	RevisingSpec       bool
	RevisionInput      textinput.Model

	// Interactive state for AWAITING_DELIVERY_APPROVAL
	DeliveryApprovalActive bool
	DeliveryIdx            int

	lastRenderedSpecMD string
	lastRenderedWidth  int
	cachedSpecRender   string
}

// NewRightPane initializes a RightPane with default inputs and viewport.
func NewRightPane() *RightPane {
	vp := viewport.New(60, 20)
	rev := textinput.New()
	rev.Placeholder = "Descreva os ajustes desejados na Spec..."
	rev.CharLimit = 500
	return &RightPane{
		ActiveTab:     TabSummary,
		Viewport:      vp,
		RevisionInput: rev,
	}
}

// SetSize resizes the pane and its viewport.
func (p *RightPane) SetSize(width, height int) {
	p.Width = width
	p.Height = height
	innerW := maxInt(20, width-4)
	// Reserve lines for: tab bar (1) + separator (1) + borders (2) + optional action bar (2)
	vpH := maxInt(4, height-6)
	p.Viewport.Width = innerW
	p.Viewport.Height = vpH
	p.RevisionInput.Width = maxInt(20, innerW-4)
	for i := range p.Drafts {
		p.Drafts[i].CustomInput.Width = maxInt(20, innerW-6)
	}
	p.RefreshViewport()
}

// SetTab switches the active right tab and refreshes viewport content.
func (p *RightPane) SetTab(tab RightTab) {
	if tab < TabSummary {
		tab = TabDiffPR
	}
	if tab > TabDiffPR {
		tab = TabSummary
	}
	p.ActiveTab = tab
	p.RefreshViewport()
	p.Viewport.GotoTop()
}

// NextTab cycles to the next tab.
func (p *RightPane) NextTab() {
	p.SetTab((p.ActiveTab + 1) % RightTab(len(rightTabLabels)))
}

// PrevTab cycles to the previous tab.
func (p *RightPane) PrevTab() {
	p.SetTab((p.ActiveTab - 1 + RightTab(len(rightTabLabels))) % RightTab(len(rightTabLabels)))
}

// AppendLog appends a live log line and auto-scrolls when viewing TabLogs.
func (p *RightPane) AppendLog(line string) {
	const maxLiveLogs = 2000
	p.LiveLogs = append(p.LiveLogs, line)
	if len(p.LiveLogs) > maxLiveLogs {
		p.LiveLogs = p.LiveLogs[len(p.LiveLogs)-maxLiveLogs:]
	}
	if p.ActiveTab == TabLogs {
		atBottom := p.Viewport.AtBottom()
		p.RefreshViewport()
		if atBottom {
			p.Viewport.GotoBottom()
		}
	}
}

// InitQuestionsForm initializes interactive drafts from a QuestionsReport.
func (p *RightPane) InitQuestionsForm(qr *contracts.QuestionsReport) {
	p.Drafts = nil
	p.QuestionIdx = 0
	p.EditingNote = false
	if qr == nil || len(qr.Questions) == 0 {
		p.QuestionsActive = false
		return
	}
	p.QuestionsActive = true
	for _, q := range qr.Questions {
		ti := textinput.New()
		ti.CharLimit = 400
		ti.Width = maxInt(20, p.Viewport.Width-6)
		if q.Type == "free_text" {
			ti.Placeholder = "Digite sua resposta..."
			if q.Default != "" {
				ti.SetValue(q.Default)
			}
		} else {
			ti.Placeholder = "Nota opcional (pressione 'e' para editar)..."
		}
		sel := make(map[int]bool)
		if q.Type != "free_text" && len(q.Options) > 0 {
			matched := false
			for idx, opt := range q.Options {
				if q.Default != "" && strings.EqualFold(strings.TrimSpace(opt), strings.TrimSpace(q.Default)) {
					sel[idx] = true
					matched = true
					break
				}
			}
			if !matched {
				sel[0] = true
			}
		}
		p.Drafts = append(p.Drafts, QuestionDraft{
			Question:        q,
			OptionCursor:    0,
			SelectedOptions: sel,
			CustomInput:     ti,
		})
	}
	if len(p.Drafts) > 0 && p.Drafts[0].Question.Type == "free_text" {
		p.EditingNote = true
		p.Drafts[0].CustomInput.Focus()
	}
}

// BuildAnswersReport constructs a validated Contract B AnswersReport from current drafts.
func (p *RightPane) BuildAnswersReport(runID string) *contracts.AnswersReport {
	rep := &contracts.AnswersReport{
		SchemaVersion: 1,
		RunID:         runID,
		AnsweredAt:    time.Now().UTC().Format(time.RFC3339),
		Answers:       make([]contracts.Answer, 0, len(p.Drafts)),
	}
	for _, d := range p.Drafts {
		ans := contracts.Answer{
			QuestionID: d.Question.ID,
		}
		if d.Question.Type == "free_text" {
			val := strings.TrimSpace(d.CustomInput.Value())
			if val == "" {
				val = d.Question.Default
			}
			if val != "" {
				ans.SelectedOptions = []string{val}
			}
		} else {
			for idx, opt := range d.Question.Options {
				if d.SelectedOptions[idx] {
					ans.SelectedOptions = append(ans.SelectedOptions, opt)
				}
			}
			if len(ans.SelectedOptions) == 0 && d.Question.Default != "" {
				ans.SelectedOptions = []string{d.Question.Default}
			}
			ans.CustomNote = strings.TrimSpace(d.CustomInput.Value())
		}
		rep.Answers = append(rep.Answers, ans)
	}
	return rep
}

// SelectedDeliveryStrategy returns the currently highlighted delivery strategy.
func (p *RightPane) SelectedDeliveryStrategy() string {
	idx := Clamp(p.DeliveryIdx, 0, len(DeliveryStrategies)-1)
	return DeliveryStrategies[idx]
}

// SetDefaultDeliveryStrategy moves the delivery selector to match strategy.
func (p *RightPane) SetDefaultDeliveryStrategy(strategy string) {
	for i, s := range DeliveryStrategies {
		if s == strategy {
			p.DeliveryIdx = i
			return
		}
	}
	p.DeliveryIdx = 0
}

// IsTyping reports whether an inline text input inside the right pane currently has focus.
func (p *RightPane) IsTyping() bool {
	return p.EditingNote || p.RevisingSpec
}

// HandleInput processes key events when the right pane is focused (or in an active text input).
// Returns (handled, cmd, submitAction) where submitAction is one of "", "answers", "spec_approve", "spec_revise", "spec_cancel", "delivery".
func (p *RightPane) HandleInput(msg tea.KeyMsg) (bool, tea.Cmd, string) {
	// 1. Revision feedback input mode
	if p.RevisingSpec {
		switch msg.String() {
		case "esc":
			p.RevisingSpec = false
			p.RevisionInput.Blur()
			return true, nil, ""
		case "enter":
			p.RevisingSpec = false
			p.RevisionInput.Blur()
			return true, nil, "spec_revise"
		default:
			var cmd tea.Cmd
			p.RevisionInput, cmd = p.RevisionInput.Update(msg)
			return true, cmd, ""
		}
	}

	// 2. Questions interactive form
	if p.ActiveTab == TabQuestions && p.QuestionsActive && len(p.Drafts) > 0 {
		d := &p.Drafts[p.QuestionIdx]
		if p.EditingNote {
			switch msg.String() {
			case "esc":
				p.EditingNote = false
				d.CustomInput.Blur()
				return true, nil, ""
			case "ctrl+s":
				p.EditingNote = false
				d.CustomInput.Blur()
				return true, nil, "answers"
			case "tab":
				p.EditingNote = false
				d.CustomInput.Blur()
				p.moveQuestion(1)
				return true, nil, ""
			case "enter":
				if d.Question.Type == "free_text" && p.QuestionIdx < len(p.Drafts)-1 {
					p.EditingNote = false
					d.CustomInput.Blur()
					p.moveQuestion(1)
					return true, nil, ""
				}
				p.EditingNote = false
				d.CustomInput.Blur()
				return true, nil, ""
			default:
				var cmd tea.Cmd
				d.CustomInput, cmd = d.CustomInput.Update(msg)
				return true, cmd, ""
			}
		}

		switch msg.String() {
		case "ctrl+s":
			return true, nil, "answers"
		case "tab", "right", "l":
			p.moveQuestion(1)
			return true, nil, ""
		case "shift+tab", "left", "h":
			p.moveQuestion(-1)
			return true, nil, ""
		case "up", "k":
			if len(d.Question.Options) > 0 {
				d.OptionCursor = Clamp(d.OptionCursor-1, 0, len(d.Question.Options)-1)
			}
			return true, nil, ""
		case "down", "j":
			if len(d.Question.Options) > 0 {
				d.OptionCursor = Clamp(d.OptionCursor+1, 0, len(d.Question.Options)-1)
			}
			return true, nil, ""
		case " ", "enter":
			if d.Question.Type == "free_text" {
				p.EditingNote = true
				d.CustomInput.Focus()
				return true, nil, ""
			}
			if len(d.Question.Options) > 0 {
				if d.Question.Type == "single_choice" {
					for k := range d.SelectedOptions {
						delete(d.SelectedOptions, k)
					}
					d.SelectedOptions[d.OptionCursor] = true
				} else {
					d.SelectedOptions[d.OptionCursor] = !d.SelectedOptions[d.OptionCursor]
				}
			}
			return true, nil, ""
		case "e":
			p.EditingNote = true
			d.CustomInput.Focus()
			return true, nil, ""
		}
	}

	// 3. Spec approval actions
	if p.ActiveTab == TabSpec && p.SpecApprovalActive {
		switch msg.String() {
		case "a":
			return true, nil, "spec_approve"
		case "r":
			p.RevisingSpec = true
			p.RevisionInput.SetValue("")
			p.RevisionInput.Focus()
			return true, nil, ""
		case "x":
			return true, nil, "spec_cancel"
		}
	}

	// 4. Delivery approval selector
	if p.ActiveTab == TabDiffPR && p.DeliveryApprovalActive {
		switch msg.String() {
		case "up", "k":
			p.DeliveryIdx = Clamp(p.DeliveryIdx-1, 0, len(DeliveryStrategies)-1)
			return true, nil, ""
		case "down", "j":
			p.DeliveryIdx = Clamp(p.DeliveryIdx+1, 0, len(DeliveryStrategies)-1)
			return true, nil, ""
		case "enter":
			return true, nil, "delivery"
		}
	}

	// 5. Default viewport scrolling
	switch msg.String() {
	case "up", "k":
		p.Viewport.ScrollUp(1)
		return true, nil, ""
	case "down", "j":
		p.Viewport.ScrollDown(1)
		return true, nil, ""
	case "pgup", "ctrl+u":
		p.Viewport.HalfPageUp()
		return true, nil, ""
	case "pgdown", "ctrl+d":
		p.Viewport.HalfPageDown()
		return true, nil, ""
	case "g":
		p.Viewport.GotoTop()
		return true, nil, ""
	case "G":
		p.Viewport.GotoBottom()
		return true, nil, ""
	}

	return false, nil, ""
}

func (p *RightPane) moveQuestion(delta int) {
	if len(p.Drafts) == 0 {
		return
	}
	p.QuestionIdx = (p.QuestionIdx + delta + len(p.Drafts)) % len(p.Drafts)
	if p.Drafts[p.QuestionIdx].Question.Type == "free_text" {
		p.EditingNote = true
		p.Drafts[p.QuestionIdx].CustomInput.Focus()
	}
}

// RefreshViewport rebuilds the content for scrollable tabs (Summary, Spec, Logs, Diff&PR).
func (p *RightPane) RefreshViewport() {
	switch p.ActiveTab {
	case TabSummary:
		p.Viewport.SetContent(p.renderSummaryContent())
	case TabQuestions:
		if !p.QuestionsActive {
			p.Viewport.SetContent(p.renderReadOnlyQuestions())
		}
	case TabSpec:
		p.Viewport.SetContent(p.renderSpecContent())
	case TabLogs:
		p.Viewport.SetContent(p.renderLogsContent())
	case TabDiffPR:
		p.Viewport.SetContent(p.renderDiffPRContent())
	}
}

// View renders the complete 70% right panel with tab bar, body, and contextual action bar.
func (p *RightPane) View(theme Theme, width, height int, focused bool) string {
	innerW := maxInt(20, width-4)
	innerH := maxInt(4, height-2)

	boxStyle := theme.PaneInactive
	if focused {
		boxStyle = theme.PaneActive
	}

	// Tab bar
	tabs := make([]string, len(rightTabLabels))
	for i, lbl := range rightTabLabels {
		label := lbl
		if RightTab(i) == TabQuestions && p.QuestionsActive {
			label += " ●"
		}
		if RightTab(i) == TabSpec && p.SpecApprovalActive {
			label += " ●"
		}
		if RightTab(i) == TabDiffPR && p.DeliveryApprovalActive {
			label += " ●"
		}
		if RightTab(i) == p.ActiveTab {
			tabs[i] = theme.TabActive.Render(label)
		} else {
			tabs[i] = theme.TabInactive.Render(label)
		}
	}
	tabBar := lipgloss.JoinHorizontal(lipgloss.Top, strings.Join(tabs, " "))

	// Body + optional action bar
	var body string
	var actionBar string

	if p.ActiveTab == TabQuestions && p.QuestionsActive {
		body = p.renderInteractiveQuestions(theme, innerW)
		actionBar = theme.ActionBar.Width(innerW).Render(
			strings.Join([]string{
				theme.FormatKeyHint("Tab/Shift+Tab", "Pergunta"),
				theme.FormatKeyHint("↑/↓", "Opção"),
				theme.FormatKeyHint("Space", "Marcar"),
				theme.FormatKeyHint("e", "Nota"),
				theme.FormatKeyHint("Ctrl+S", "Enviar Respostas"),
			}, "  "),
		)
	} else {
		body = p.Viewport.View()
		if p.ActiveTab == TabSpec && p.SpecApprovalActive {
			if p.RevisingSpec {
				actionBar = theme.ActionBar.Width(innerW).Render(
					"Feedback de revisão: " + p.RevisionInput.View() + "  " + theme.FormatKeyHint("Enter", "Enviar") + " " + theme.FormatKeyHint("Esc", "Cancelar"),
				)
			} else {
				actionBar = theme.ActionBar.Width(innerW).Render(
					strings.Join([]string{
						theme.FormatKeyHint("a", "Aprovar Spec"),
						theme.FormatKeyHint("r", "Revisar com feedback"),
						theme.FormatKeyHint("x", "Cancelar run"),
					}, "  "),
				)
			}
		} else if p.ActiveTab == TabDiffPR && p.DeliveryApprovalActive {
			body = p.renderDeliverySelector(theme, innerW) + "\n\n" + p.Viewport.View()
			actionBar = theme.ActionBar.Width(innerW).Render(
				strings.Join([]string{
					theme.FormatKeyHint("↑/↓", "Estratégia"),
					theme.FormatKeyHint("Enter", "Executar Delivery (0 tokens)"),
				}, "  "),
			)
		}
	}

	sections := []string{tabBar, body}
	if actionBar != "" {
		sections = append(sections, actionBar)
	}

	content := lipgloss.JoinVertical(lipgloss.Left, sections...)
	return boxStyle.Width(maxInt(22, width-2)).Height(innerH).Render(content)
}

func (p *RightPane) renderSummaryContent() string {
	meta := p.Artifacts.Meta
	if meta == nil {
		return "Nenhuma demanda selecionada.\n\nPressione [n] para iniciar uma Nova Demanda (@projeto texto)."
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Run ID:   %s\n", meta.RunID)
	fmt.Fprintf(&b, "Estado:   %s\n", meta.State)
	fmt.Fprintf(&b, "Projetos: @%s\n", strings.Join(meta.Projects, ", @"))
	fmt.Fprintf(&b, "Agente:   %s (orch=%s | exec=%s)\n", meta.Agent, meta.OrchestratorModel, meta.ExecutorModel)
	fmt.Fprintf(&b, "Prompt:   %s\n\n", meta.Prompt)

	b.WriteString("Pipeline FSM (Fases 1-8):\n")
	stages := []store.RunState{
		store.StatePreflight,
		store.StateDiscovery,
		store.StateAwaitingAnswers,
		store.StateSpec,
		store.StateAwaitingSpecApproval,
		store.StateExecute,
		store.StateGate1,
		store.StateCritic,
		store.StateConsolidate,
		store.StateAwaitingDeliveryApproval,
		store.StateDelivery,
		store.StateDone,
	}
	parts := make([]string, 0, len(stages))
	for _, st := range stages {
		if st == meta.State {
			parts = append(parts, "["+string(st)+"]")
		} else {
			parts = append(parts, string(st))
		}
	}
	b.WriteString("  " + strings.Join(parts, " -> ") + "\n\n")

	if p.Artifacts.Spec != nil {
		fmt.Fprintf(&b, "Spec: %s (%s / %s)\n", p.Artifacts.Spec.Title, p.Artifacts.Spec.CommitType, p.Artifacts.Spec.BranchSlug)
	}
	if p.Artifacts.Gate1 != nil {
		fmt.Fprintf(&b, "Gate 1 (pass %d): passed=%v | checks=%d | scope_violations=%d\n",
			p.Artifacts.Gate1.Pass, p.Artifacts.Gate1.Passed, len(p.Artifacts.Gate1.ProjectChecks), len(p.Artifacts.Gate1.ScopeViolations))
	}
	if p.Artifacts.Review != nil {
		fmt.Fprintf(&b, "Blind Critic (pass %d): verdict=%s | defects=%d\n",
			p.Artifacts.Review.Pass, p.Artifacts.Review.Verdict, len(p.Artifacts.Review.Defects))
	}
	if p.Artifacts.Delivery != nil {
		fmt.Fprintf(&b, "Delivery (%s):\n", p.Artifacts.Delivery.Strategy)
		for _, r := range p.Artifacts.Delivery.Repositories {
			fmt.Fprintf(&b, "  - @%s: branch=%s commits=%d pushed=%v pr=%s\n",
				r.Project, r.Branch, len(r.Commits), r.Pushed, r.PRURL)
		}
	}
	if meta.State == store.StateEscalated && len(p.Artifacts.Worktrees) > 0 {
		b.WriteString("\nWorktrees preservados para inspeção manual:\n")
		for proj, path := range p.Artifacts.Worktrees {
			fmt.Fprintf(&b, "  - @%s: %s\n", proj, path)
		}
	}
	return b.String()
}

func (p *RightPane) renderInteractiveQuestions(theme Theme, width int) string {
	if len(p.Drafts) == 0 {
		return "Nenhuma pergunta pendente."
	}
	d := p.Drafts[p.QuestionIdx]
	var b strings.Builder
	fmt.Fprintf(&b, "Pergunta %d/%d  [%s] (@%s) — %s\n",
		p.QuestionIdx+1, len(p.Drafts), d.Question.ID, d.Question.Project, d.Question.Type)
	b.WriteString(strings.Repeat("─", minInt(width, 60)) + "\n")
	fmt.Fprintf(&b, "%s\n", d.Question.Question)
	fmt.Fprintf(&b, "%s\n\n", theme.ItemMuted.Render("Por que importa: "+d.Question.WhyItMatters))

	if d.Question.Type == "free_text" {
		b.WriteString("Resposta:\n")
		b.WriteString("  " + d.CustomInput.View() + "\n")
	} else {
		for idx, opt := range d.Question.Options {
			cursor := "  "
			if idx == d.OptionCursor {
				cursor = "▸ "
			}
			mark := "( )"
			if d.Question.Type == "multi_choice" {
				mark = "[ ]"
			}
			if d.SelectedOptions[idx] {
				if d.Question.Type == "multi_choice" {
					mark = "[x]"
				} else {
					mark = "(●)"
				}
			}
			line := fmt.Sprintf("%s%s %s", cursor, mark, opt)
			if idx == d.OptionCursor {
				b.WriteString(theme.ItemSelected.Render(line) + "\n")
			} else {
				b.WriteString(line + "\n")
			}
		}
		b.WriteString("\nNota opcional:\n  " + d.CustomInput.View() + "\n")
	}
	return b.String()
}

func (p *RightPane) renderReadOnlyQuestions() string {
	if p.Artifacts.Questions == nil {
		return "Nenhuma pergunta gerada para esta demanda ainda."
	}
	qr := p.Artifacts.Questions
	var b strings.Builder
	fmt.Fprintf(&b, "Status: %s | Perguntas: %d\n\n", qr.Status, len(qr.Questions))
	ansMap := make(map[string]contracts.Answer)
	if p.Artifacts.Answers != nil {
		for _, a := range p.Artifacts.Answers.Answers {
			ansMap[a.QuestionID] = a
		}
	}
	for _, q := range qr.Questions {
		fmt.Fprintf(&b, "[%s] (@%s) %s\n", q.ID, q.Project, q.Question)
		fmt.Fprintf(&b, "  Motivo: %s\n", q.WhyItMatters)
		if a, ok := ansMap[q.ID]; ok {
			fmt.Fprintf(&b, "  Resposta: %s", strings.Join(a.SelectedOptions, ", "))
			if a.CustomNote != "" {
				fmt.Fprintf(&b, " (nota: %s)", a.CustomNote)
			}
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (p *RightPane) renderSpecContent() string {
	md := strings.TrimSpace(p.Artifacts.SpecMD)
	if md == "" {
		return "Spec (05-spec.md) ainda não gerada para esta demanda."
	}
	wrapWidth := maxInt(30, p.Viewport.Width-2)
	if md == p.lastRenderedSpecMD && wrapWidth == p.lastRenderedWidth && p.cachedSpecRender != "" {
		return p.cachedSpecRender
	}
	rendered, err := renderMarkdownGlamour(md, wrapWidth)
	if err != nil || strings.TrimSpace(rendered) == "" {
		rendered = md
	}
	p.lastRenderedSpecMD = md
	p.lastRenderedWidth = wrapWidth
	p.cachedSpecRender = rendered
	return rendered
}

func renderMarkdownGlamour(md string, width int) (string, error) {
	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle("dark"),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return "", err
	}
	return r.Render(md)
}

func (p *RightPane) renderLogsContent() string {
	var b strings.Builder
	if len(p.LiveLogs) > 0 {
		b.WriteString(strings.Join(p.LiveLogs, "\n"))
	}
	if strings.TrimSpace(p.Artifacts.ExecutionLog) != "" {
		if b.Len() > 0 {
			b.WriteString("\n\n--- 06-execution.log ---\n")
		}
		b.WriteString(p.Artifacts.ExecutionLog)
	}
	if b.Len() == 0 {
		return "Nenhum log -p disponível para esta demanda ainda."
	}
	return b.String()
}

func (p *RightPane) renderDeliverySelector(theme Theme, width int) string {
	var b strings.Builder
	b.WriteString(theme.PaneTitleFocus.Render("Aprovação de Entrega Determinística (0 tokens):"))
	b.WriteByte('\n')
	for i, s := range DeliveryStrategies {
		cursor := "  "
		if i == p.DeliveryIdx {
			cursor = "▸ "
		}
		line := cursor + s
		if i == p.DeliveryIdx {
			b.WriteString(theme.ItemSelected.Width(minInt(width, 40)).Render(line) + "\n")
		} else {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

func (p *RightPane) renderDiffPRContent() string {
	var b strings.Builder
	if p.Artifacts.Gate1 != nil {
		g := p.Artifacts.Gate1
		fmt.Fprintf(&b, "=== Gate 1 (Pass %d) — passed=%v ===\n", g.Pass, g.Passed)
		if len(g.ScopeViolations) > 0 {
			b.WriteString("Scope Violations:\n")
			for _, v := range g.ScopeViolations {
				fmt.Fprintf(&b, "  - @%s %s (%s)\n", v.Project, v.File, v.Status)
			}
		}
		for _, c := range g.ProjectChecks {
			fmt.Fprintf(&b, "  - @%s `%s` -> exit=%d (%dms)\n", c.Project, c.Command, c.ExitCode, c.DurationMs)
		}
		b.WriteByte('\n')
	}

	if p.Artifacts.Review != nil {
		r := p.Artifacts.Review
		fmt.Fprintf(&b, "=== Blind Critic (Pass %d) — verdict=%s ===\n", r.Pass, r.Verdict)
		if len(r.Defects) == 0 {
			b.WriteString("  Sem defeitos apontados.\n")
		}
		for _, d := range r.Defects {
			fmt.Fprintf(&b, "  - [%s][%s] @%s %s: %s\n", d.ID, d.Severity, d.Project, d.File, d.Issue)
		}
		b.WriteByte('\n')
	}

	if p.Artifacts.Consolidation != nil {
		c := p.Artifacts.Consolidation
		fmt.Fprintf(&b, "=== Consolidação As-Built & .koda/ ===\n")
		fmt.Fprintf(&b, "  Specs As-Built: %d | Memory Updates: %d\n\n", len(c.AsBuiltSpecs), len(c.MemoryUpdates))
	}

	if p.Artifacts.Delivery != nil {
		d := p.Artifacts.Delivery
		fmt.Fprintf(&b, "=== Delivery (%s) ===\n", d.Strategy)
		for _, r := range d.Repositories {
			fmt.Fprintf(&b, "  @%s\n", r.Project)
			fmt.Fprintf(&b, "    Branch:  %s (base: %s)\n", r.Branch, r.BaseBranch)
			fmt.Fprintf(&b, "    Commits: %d\n", len(r.Commits))
			for _, cm := range r.Commits {
				fmt.Fprintf(&b, "      - %s %s\n", cm.SHA, cm.Message)
			}
			fmt.Fprintf(&b, "    Pushed:  %v\n", r.Pushed)
			if r.PRURL != "" {
				fmt.Fprintf(&b, "    PR URL:  %s\n", r.PRURL)
			}
		}
	}

	if b.Len() == 0 {
		return "Aguardando resultados de Gate 1, Blind Critic e Delivery."
	}
	return b.String()
}
