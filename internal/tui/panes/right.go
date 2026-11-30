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

// RightTab identifies one of the 5 tabs in the right detail pane.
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

var deliveryStrategyDescriptions = map[string]string{
	"commit_push_pr": "Branch + commits atômicos + push + gh pr create (0 tokens)",
	"commit_push":    "Branch + commits atômicos + git push (sem abrir PR)",
	"commit_only":    "Apenas commits locais na branch isolada",
	"discard":        "Descartar alterações do worktree sem aplicar",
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
	RunLog        string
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
	Confirmed       bool
}

// RightPane manages the Atelier Noir detail panel with 5 underline tabs, scrollable viewports,
// elevated surface cards, glamour Markdown rendering, live progress banner, and human checkpoints.
type RightPane struct {
	ActiveTab RightTab
	Viewport  viewport.Model
	Theme     Theme

	Width  int
	Height int

	Artifacts     RunArtifacts
	LiveLogs      []string
	LiveLogsRunID string
	streamPrefix  string
	streamOpen    bool

	// Live activity banner text shown while an LLM/FSM phase is running.
	ActivityBannerText string
	// CanResume indicates that the currently selected demand can be resumed (no active session, state != DONE).
	CanResume bool

	// Interactive state for AWAITING_ANSWERS
	QuestionsActive   bool
	QuestionIdx       int
	Drafts            []QuestionDraft
	EditingNote       bool
	pendingSubmitWarn string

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

// NewRightPane initializes a RightPane with default Atelier Noir theme, inputs, and viewport.
func NewRightPane() *RightPane {
	vp := viewport.New(60, 20)
	vp.Style = lipgloss.NewStyle().Background(ColorBG).Foreground(ColorText)
	rev := textinput.New()
	rev.Placeholder = "Descreva os ajustes desejados na Spec..."
	rev.CharLimit = 500
	return &RightPane{
		ActiveTab:     TabSummary,
		Viewport:      vp,
		Theme:         DefaultTheme(),
		RevisionInput: rev,
	}
}

// SetSize resizes the pane and its viewport.
func (p *RightPane) SetSize(width, height int) {
	p.Width = width
	p.Height = height
	innerW := maxInt(20, width-4)
	vpH := maxInt(4, height-5)
	p.Viewport.Width = innerW
	p.Viewport.Height = vpH
	p.RevisionInput.Width = maxInt(20, innerW-4)
	for i := range p.Drafts {
		p.Drafts[i].CustomInput.Width = maxInt(20, innerW-10)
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
	p.Viewport.SetXOffset(0)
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

// ResetLiveLogs clears buffered live logs and binds them to runID.
func (p *RightPane) ResetLiveLogs(runID string) {
	p.LiveLogs = nil
	p.LiveLogsRunID = runID
	p.streamPrefix = ""
	p.streamOpen = false
}

// AppendLog appends a live log line and auto-scrolls when viewing TabLogs.
func (p *RightPane) AppendLog(line string) {
	const maxLiveLogs = 2000
	p.streamOpen = false
	p.streamPrefix = ""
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

// AppendStreamText appends incremental text deltas cleanly without starting a new line per token.
func (p *RightPane) AppendStreamText(prefix, delta string) {
	const maxLiveLogs = 2000
	if delta == "" {
		return
	}
	delta = strings.ReplaceAll(delta, "\r\n", "\n")
	parts := strings.Split(delta, "\n")
	for i, part := range parts {
		if i > 0 {
			p.streamOpen = false
		}
		if part == "" {
			continue
		}
		if p.streamOpen && p.streamPrefix == prefix && len(p.LiveLogs) > 0 {
			p.LiveLogs[len(p.LiveLogs)-1] += part
		} else {
			p.LiveLogs = append(p.LiveLogs, prefix+part)
			p.streamPrefix = prefix
			p.streamOpen = true
		}
	}
	if strings.HasSuffix(delta, "\n") {
		p.streamOpen = false
	}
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
	p.pendingSubmitWarn = ""
	if qr == nil || len(qr.Questions) == 0 {
		p.QuestionsActive = false
		return
	}
	p.QuestionsActive = true
	for _, q := range qr.Questions {
		ti := textinput.New()
		ti.CharLimit = 400
		ti.Width = maxInt(20, p.Viewport.Width-10)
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
// Returns (handled, cmd, submitAction) where submitAction is one of "", "answers", "spec_approve", "spec_revise", "spec_cancel", "delivery", "resume".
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
				p.pendingSubmitWarn = ""
				d.CustomInput.Blur()
				return true, nil, ""
			case "ctrl+s":
				p.EditingNote = false
				d.CustomInput.Blur()
				return p.trySubmitAnswers()
			case "tab":
				p.EditingNote = false
				p.pendingSubmitWarn = ""
				d.Confirmed = true
				d.CustomInput.Blur()
				p.moveQuestion(1)
				return true, nil, ""
			case "enter":
				p.EditingNote = false
				p.pendingSubmitWarn = ""
				d.Confirmed = true
				d.CustomInput.Blur()
				if d.Question.Type == "free_text" && p.QuestionIdx < len(p.Drafts)-1 {
					p.moveQuestion(1)
				}
				return true, nil, ""
			default:
				p.pendingSubmitWarn = ""
				var cmd tea.Cmd
				d.CustomInput, cmd = d.CustomInput.Update(msg)
				return true, cmd, ""
			}
		}

		switch msg.String() {
		case "ctrl+s":
			return p.trySubmitAnswers()
		case "tab", "right", "l":
			p.pendingSubmitWarn = ""
			p.moveQuestion(1)
			return true, nil, ""
		case "shift+tab", "left", "h":
			p.pendingSubmitWarn = ""
			p.moveQuestion(-1)
			return true, nil, ""
		case "up", "k":
			p.pendingSubmitWarn = ""
			if len(d.Question.Options) > 0 {
				d.OptionCursor = Clamp(d.OptionCursor-1, 0, len(d.Question.Options)-1)
			}
			return true, nil, ""
		case "down", "j":
			p.pendingSubmitWarn = ""
			if len(d.Question.Options) > 0 {
				d.OptionCursor = Clamp(d.OptionCursor+1, 0, len(d.Question.Options)-1)
			}
			return true, nil, ""
		case "pgup", "ctrl+u":
			p.Viewport.HalfPageUp()
			return true, nil, ""
		case "pgdown", "ctrl+d":
			p.Viewport.HalfPageDown()
			return true, nil, ""
		case " ":
			p.pendingSubmitWarn = ""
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
				d.Confirmed = true
			}
			return true, nil, ""
		case "enter":
			p.pendingSubmitWarn = ""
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
				} else if len(d.SelectedOptions) == 0 {
					d.SelectedOptions[d.OptionCursor] = true
				}
			}
			d.Confirmed = true
			if p.QuestionIdx < len(p.Drafts)-1 {
				p.moveQuestion(1)
			}
			return true, nil, ""
		case "e":
			p.pendingSubmitWarn = ""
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

	// 4.5. Resume interrupted/failed demand when idle
	if p.CanResume && !p.QuestionsActive && !p.SpecApprovalActive && !p.DeliveryApprovalActive {
		if msg.String() == "r" {
			return true, nil, "resume"
		}
	}

	// 5. Default viewport scrolling (vertical + horizontal)
	switch msg.String() {
	case "up", "k":
		p.Viewport.ScrollUp(1)
		return true, nil, ""
	case "down", "j":
		p.Viewport.ScrollDown(1)
		return true, nil, ""
	case "left", "h":
		before := p.Viewport.View()
		p.Viewport.ScrollLeft(4)
		if msg.String() == "h" && p.Viewport.View() == before {
			return false, nil, ""
		}
		return true, nil, ""
	case "right", "l":
		p.Viewport.ScrollRight(4)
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

func (p *RightPane) trySubmitAnswers() (bool, tea.Cmd, string) {
	if len(p.Drafts) == 0 {
		return true, nil, "answers"
	}
	p.Drafts[p.QuestionIdx].Confirmed = true

	if len(p.Drafts) > 1 && p.pendingSubmitWarn == "" {
		firstUnconfirmed := -1
		unconfirmedCount := 0
		for i, d := range p.Drafts {
			if !d.Confirmed {
				unconfirmedCount++
				if firstUnconfirmed == -1 {
					firstUnconfirmed = i
				}
			}
		}
		if unconfirmedCount > 0 {
			p.QuestionIdx = firstUnconfirmed
			p.Viewport.GotoTop()
			if p.Drafts[p.QuestionIdx].Question.Type == "free_text" {
				p.EditingNote = true
				p.Drafts[p.QuestionIdx].CustomInput.Focus()
			}
			p.pendingSubmitWarn = fmt.Sprintf(
				"Faltam %d pergunta(s) sem revisão. Use Enter para avançar ou Ctrl+S de novo para enviar com padrões.",
				unconfirmedCount,
			)
			return true, nil, ""
		}
	}

	p.pendingSubmitWarn = ""
	return true, nil, "answers"
}

func (p *RightPane) moveQuestion(delta int) {
	if len(p.Drafts) == 0 {
		return
	}
	p.QuestionIdx = (p.QuestionIdx + delta + len(p.Drafts)) % len(p.Drafts)
	p.Viewport.GotoTop()
	if p.Drafts[p.QuestionIdx].Question.Type == "free_text" {
		p.EditingNote = true
		p.Drafts[p.QuestionIdx].CustomInput.Focus()
	}
}

func (p *RightPane) confirmedCount() int {
	n := 0
	for _, d := range p.Drafts {
		if d.Confirmed {
			n++
		}
	}
	return n
}

// TabAtX maps an X offset relative to the inner left edge of the right pane tab bar to a RightTab.
func (p *RightPane) TabAtX(theme Theme, relX int) (RightTab, bool) {
	if relX < 0 {
		return TabSummary, false
	}
	x := 0
	for i, lbl := range rightTabLabels {
		rendered := p.renderSingleTab(theme, RightTab(i), lbl)
		w := lipgloss.Width(rendered)
		if relX >= x && relX < x+w {
			return RightTab(i), true
		}
		x += w
	}
	return TabSummary, false
}

func (p *RightPane) tabHasAlert(tab RightTab) bool {
	switch {
	case tab == TabQuestions && p.QuestionsActive:
		return true
	case tab == TabSpec && p.SpecApprovalActive:
		return true
	case tab == TabDiffPR && p.DeliveryApprovalActive:
		return true
	default:
		return false
	}
}

func (p *RightPane) renderSingleTab(theme Theme, tab RightTab, base string) string {
	label := base
	if p.tabHasAlert(tab) {
		label = base + " " + theme.TabDot.Render("●")
	}
	padX := 2
	if p.Width > 0 && p.Width < 70 {
		padX = 1
	}
	if tab == p.ActiveTab {
		return theme.TabActive.Padding(0, padX).Render(label)
	}
	return theme.TabInactive.Padding(0, padX).Render(label)
}

// RefreshViewport rebuilds the content for scrollable tabs (Summary, Questions read-only, Spec, Logs, Diff&PR).
func (p *RightPane) RefreshViewport() {
	wrapW := maxInt(20, p.Viewport.Width)
	switch p.ActiveTab {
	case TabSummary:
		p.Viewport.SetContent(p.renderSummaryContent(wrapW))
	case TabQuestions:
		if !p.QuestionsActive {
			p.Viewport.SetContent(p.renderReadOnlyQuestions(wrapW))
		}
	case TabSpec:
		p.Viewport.SetContent(p.renderSpecContent(wrapW))
	case TabLogs:
		p.Viewport.SetContent(p.renderLogsContent(wrapW))
	case TabDiffPR:
		p.Viewport.SetContent(p.renderDiffPRContent(wrapW))
	}
}

// View renders the complete Atelier Noir detail panel with continuous underline tabs,
// status/checkpoint banner, accurately sized scrollable viewport, and contextual action bar.
func (p *RightPane) View(theme Theme, width, height int, focused bool) string {
	p.Theme = theme
	innerW := maxInt(20, width-4)
	innerH := maxInt(4, height)

	// 1. Continuous underline tab bar (zero broken gaps between tab underlines)
	tabs := make([]string, len(rightTabLabels))
	for i, lbl := range rightTabLabels {
		tabs[i] = p.renderSingleTab(theme, RightTab(i), lbl)
	}
	tabRow := lipgloss.JoinHorizontal(lipgloss.Bottom, tabs...)

	tabBarW := lipgloss.Width(tabRow)
	if pad := innerW - tabBarW; pad > 0 {
		hint := ""
		if pad >= 24 {
			hint = StyleOnBG(ColorMuted, ColorBG, false).Render("[ / ] abas · [b] zoom")
		}
		filler := lipgloss.NewStyle().
			Background(ColorBG).
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(ColorHairline).
			BorderBackground(ColorBG).
			Width(pad).
			Align(lipgloss.Right).
			Render(hint)
		tabRow = lipgloss.JoinHorizontal(lipgloss.Bottom, tabRow, filler)
	}

	// 2. Contextual live activity or checkpoint banner
	var banner string
	if p.ActivityBannerText != "" {
		banner = theme.ActivityBanner.Width(innerW).Render(Truncate(p.ActivityBannerText, maxInt(10, innerW-2)))
	} else if p.ActiveTab == TabQuestions && p.QuestionsActive && len(p.Drafts) > 0 {
		if p.pendingSubmitWarn != "" {
			banner = theme.WarnBanner.Width(innerW).Render(Truncate("⚠ "+p.pendingSubmitWarn, maxInt(10, innerW-2)))
		} else if p.confirmedCount() == len(p.Drafts) {
			banner = theme.CheckpointBanner.Width(innerW).Render(
				Truncate(fmt.Sprintf("✓ %d/%d perguntas confirmadas — pressione [Ctrl+S] para enviar e gerar a Spec", len(p.Drafts), len(p.Drafts)), maxInt(10, innerW-2)),
			)
		} else {
			banner = theme.CheckpointBanner.Width(innerW).Render(
				Truncate(fmt.Sprintf("▸ PERGUNTA %d/%d — Pressione [Enter] para confirmar e ir para a próxima", p.QuestionIdx+1, len(p.Drafts)), maxInt(10, innerW-2)),
			)
		}
	} else if p.ActiveTab == TabSpec && p.SpecApprovalActive {
		banner = theme.CheckpointBanner.Width(innerW).Render(
			Truncate("▸ SPEC PRONTA — Revise abaixo e pressione [a] Aprovar, [r] Revisar ou [x] Cancelar", maxInt(10, innerW-2)),
		)
	} else if p.ActiveTab == TabDiffPR && p.DeliveryApprovalActive {
		banner = theme.CheckpointBanner.Width(innerW).Render(
			Truncate("▸ ENTREGA PRONTA — Escolha a estratégia abaixo e pressione [Enter]", maxInt(10, innerW-2)),
		)
	} else if p.QuestionsActive {
		banner = theme.CheckpointBanner.Width(innerW).Render(
			Truncate("▸ AÇÃO NECESSÁRIA — Perguntas pendentes na aba [Perguntas ●]", maxInt(10, innerW-2)),
		)
	} else if p.SpecApprovalActive {
		banner = theme.CheckpointBanner.Width(innerW).Render(
			Truncate("▸ AÇÃO NECESSÁRIA — Spec pronta para aprovação na aba [Spec ●]", maxInt(10, innerW-2)),
		)
	} else if p.DeliveryApprovalActive {
		banner = theme.CheckpointBanner.Width(innerW).Render(
			Truncate("▸ AÇÃO NECESSÁRIA — Escolha a entrega na aba [Diff & PR ●]", maxInt(10, innerW-2)),
		)
	} else if p.CanResume && p.ActiveTab == TabSummary && p.Artifacts.Meta != nil {
		banner = theme.WarnBanner.Width(innerW).Render(
			Truncate(fmt.Sprintf("↻ Demanda em estado %s — pressione [r] para retomar do último artefato salvo", p.Artifacts.Meta.State), maxInt(10, innerW-2)),
		)
	}

	// 3. Contextual action bar with continuous ColorSurface background
	var actionBar string
	sp2 := StyleOnBG(ColorText, ColorSurface, false).Render("  ")
	if p.ActiveTab == TabQuestions && p.QuestionsActive {
		enterLabel := "Confirmar e Próxima →"
		if p.QuestionIdx >= len(p.Drafts)-1 {
			enterLabel = "Confirmar"
		}
		barContent := strings.Join([]string{
			theme.FormatKeyHintOn("↑/↓", "Opção", ColorSurface),
			theme.FormatKeyHintOn("Space", "Marcar", ColorSurface),
			theme.FormatKeyHintOn("Enter", enterLabel, ColorSurface),
			theme.FormatKeyHintOn("←/→", "Navegar", ColorSurface),
			theme.FormatKeyHintOn("e", "Nota", ColorSurface),
			theme.FormatKeyHintOn("Ctrl+S", "Enviar Todas", ColorSurface),
		}, sp2)
		actionBar = theme.ActionBar.Width(innerW).Render(barContent)
	} else if p.ActiveTab == TabSpec && p.SpecApprovalActive {
		if p.RevisingSpec {
			barContent := StyleOnBG(ColorSubtext, ColorSurface, false).Render("Feedback de revisão: ") +
				p.RevisionInput.View() + sp2 +
				theme.FormatKeyHintOn("Enter", "Enviar", ColorSurface) + sp2 +
				theme.FormatKeyHintOn("Esc", "Cancelar", ColorSurface)
			actionBar = theme.ActionBar.Width(innerW).Render(barContent)
		} else {
			barContent := strings.Join([]string{
				theme.FormatKeyHintOn("a", "Aprovar Spec", ColorSurface),
				theme.FormatKeyHintOn("r", "Revisar com feedback", ColorSurface),
				theme.FormatKeyHintOn("x", "Cancelar run", ColorSurface),
			}, sp2)
			actionBar = theme.ActionBar.Width(innerW).Render(barContent)
		}
	} else if p.ActiveTab == TabDiffPR && p.DeliveryApprovalActive {
		barContent := strings.Join([]string{
			theme.FormatKeyHintOn("↑/↓", "Estratégia", ColorSurface),
			theme.FormatKeyHintOn("Enter", "Executar Delivery (0 tokens)", ColorSurface),
		}, sp2)
		actionBar = theme.ActionBar.Width(innerW).Render(barContent)
	} else if p.CanResume && p.ActiveTab == TabSummary {
		actionBar = theme.ActionBar.Width(innerW).Render(
			theme.FormatKeyHintOn("r", "Retomar Demanda (reaproveita artefatos e worktree)", ColorSurface),
		)
	}

	// 4. Exact dynamic height budget for viewport (prevents overflow on all tabs)
	usedLines := lipgloss.Height(tabRow) + 1 // +1 spacer line below tab underline
	if banner != "" {
		usedLines += lipgloss.Height(banner)
	}
	if actionBar != "" {
		usedLines += lipgloss.Height(actionBar)
	}

	var deliveryBlock string
	if p.ActiveTab == TabDiffPR && p.DeliveryApprovalActive {
		deliveryBlock = p.renderDeliverySelector(theme, innerW)
		usedLines += lipgloss.Height(deliveryBlock) + 1
	}

	vpH := maxInt(3, innerH-usedLines)
	p.Viewport.Width = innerW
	p.Viewport.Height = vpH

	// 5. Render body
	var body string
	if p.ActiveTab == TabQuestions && p.QuestionsActive {
		p.Viewport.SetContent(p.renderInteractiveQuestions(theme, innerW))
		body = p.Viewport.View()
	} else if deliveryBlock != "" {
		body = deliveryBlock + "\n" + p.Viewport.View()
	} else {
		body = p.Viewport.View()
	}

	spacer := StyleOnBG(ColorBG, ColorBG, false).Width(innerW).Render("")
	sections := []string{tabRow}
	if banner != "" {
		sections = append(sections, banner)
	}
	sections = append(sections, spacer, body)
	if actionBar != "" {
		sections = append(sections, actionBar)
	}

	content := lipgloss.JoinVertical(lipgloss.Left, sections...)
	return theme.RightFrame.Width(maxInt(22, width)).Height(innerH).Render(content)
}

func renderWrappedLinesOnBG(text string, width int, fg, bg lipgloss.Color, bold bool) string {
	wrapped := WrapText(text, maxInt(12, width))
	lines := strings.Split(wrapped, "\n")
	st := StyleOnBG(fg, bg, bold)
	for i, ln := range lines {
		lines[i] = st.Width(maxInt(12, width)).Render(ln)
	}
	return strings.Join(lines, "\n")
}

func (p *RightPane) renderSummaryContent(wrapW int) string {
	t := p.Theme
	meta := p.Artifacts.Meta
	if meta == nil {
		emptyBody := renderWrappedLinesOnBG(
			"Pressione [n] para iniciar uma Nova Demanda (@projeto texto) ou [Ctrl+K] para abrir a Command Palette.",
			maxInt(16, wrapW-6), ColorSubtext, ColorSurface, false,
		)
		return t.RenderCard(wrapW, StyleOnBG(ColorAccent, ColorSurface, true).Render("BEM-VINDO AO KODA"), "", emptyBody, false)
	}

	var blocks []string
	cardInnerW := maxInt(14, wrapW-6)

	// 1. Error / Escalation Alert Card
	if strings.TrimSpace(meta.Error) != "" {
		errBody := renderWrappedLinesOnBG("Erro: "+meta.Error, cardInnerW, ColorErr, ColorErrSoft, true)
		blocks = append(blocks, t.RenderCard(
			wrapW,
			StyleOnBG(ColorErr, ColorErrSoft, true).Render("! ALERTA DA EXECUÇÃO"),
			StyleOnBG(ColorErr, ColorErrSoft, false).Render(string(meta.State)),
			errBody,
			true,
		))
	}

	// 2. Contexto da Demanda Card
	bg := ColorSurface
	var ctxLines []string
	ctxLines = append(ctxLines, renderWrappedLinesOnBG(meta.Prompt, cardInnerW, ColorText, bg, true))
	ctxLines = append(ctxLines, StyleOnBG(ColorSurface, bg, false).Width(cardInnerW).Render(""))

	metaRow1 := StyleOnBG(ColorMuted, bg, false).Render("Estado: ") + t.StateBadge(meta.State) +
		StyleOnBG(ColorMuted, bg, false).Render("   Repos: ") + StyleOnBG(ColorAccent, bg, true).Render(formatProjectTags(meta.Projects))
	ctxLines = append(ctxLines, alignOnBG(metaRow1, "", cardInnerW, bg))

	agentInfo := fmt.Sprintf("Agente: %s (%s → %s)", meta.Agent, meta.OrchestratorModel, meta.ExecutorModel)
	ctxLines = append(ctxLines, renderWrappedLinesOnBG(agentInfo, cardInnerW, ColorSubtext, bg, false))
	if p.Artifacts.Spec != nil {
		specLine := fmt.Sprintf("Spec:   %s (%s · %s)", p.Artifacts.Spec.Title, p.Artifacts.Spec.CommitType, p.Artifacts.Spec.BranchSlug)
		ctxLines = append(ctxLines, renderWrappedLinesOnBG(specLine, cardInnerW, ColorOK, bg, false))
	}

	blocks = append(blocks, t.RenderCard(
		wrapW,
		StyleOnBG(ColorAccent, bg, true).Render("CONTEXTO DA DEMANDA"),
		StyleOnBG(ColorMuted, bg, false).Render(meta.RunID),
		strings.Join(ctxLines, "\n"),
		false,
	))

	// 3. Dual Gate Scorecard & Artefatos Versionados (2-column grid on wide terminals!)
	renderDualGateCard := func(w int) string {
		iw := maxInt(12, w-6)
		var gLines []string

		if p.Artifacts.Gate1 != nil {
			g := p.Artifacts.Gate1
			stPill := t.PillOK.Render("✓ PASS")
			if !g.Passed {
				stPill = t.PillErr.Render("✗ FAIL")
			}
			gLines = append(gLines, alignOnBG(
				StyleOnBG(ColorText, bg, false).Render(fmt.Sprintf("Gate 1 (pass %d)", g.Pass)),
				stPill, iw, bg,
			))
			gLines = append(gLines, renderWrappedLinesOnBG(
				fmt.Sprintf("checks: %d · scope_violations: %d", len(g.ProjectChecks), len(g.ScopeViolations)),
				iw, ColorMuted, bg, false,
			))
		} else {
			gLines = append(gLines, alignOnBG(
				StyleOnBG(ColorSubtext, bg, false).Render("Gate 1 (Checks + Scope)"),
				t.PillMuted.Render("○ WAIT"), iw, bg,
			))
		}

		gLines = append(gLines, StyleOnBG(ColorSurface, bg, false).Width(iw).Render(""))

		if p.Artifacts.Review != nil {
			r := p.Artifacts.Review
			vPill := t.PillOK.Render("✓ APPROVE")
			if r.Verdict != "approve" {
				vPill = t.PillErr.Render("✗ " + strings.ToUpper(r.Verdict))
			}
			gLines = append(gLines, alignOnBG(
				StyleOnBG(ColorText, bg, false).Render(fmt.Sprintf("Blind Critic (pass %d)", r.Pass)),
				vPill, iw, bg,
			))
			gLines = append(gLines, renderWrappedLinesOnBG(
				fmt.Sprintf("defects apontados: %d", len(r.Defects)),
				iw, ColorMuted, bg, false,
			))
		} else {
			gLines = append(gLines, alignOnBG(
				StyleOnBG(ColorSubtext, bg, false).Render("Blind Critic"),
				t.PillMuted.Render("○ WAIT"), iw, bg,
			))
		}

		return t.RenderCard(w, StyleOnBG(ColorAccent, bg, true).Render("DUAL GATE VERIFICATION"), "", strings.Join(gLines, "\n"), false)
	}

	renderArtifactsCard := func(w int) string {
		iw := maxInt(12, w-6)
		artEntries := []struct {
			name  string
			ready bool
		}{
			{"01-context.md", strings.TrimSpace(p.Artifacts.ContextMD) != ""},
			{"02-discovery.md", strings.TrimSpace(p.Artifacts.DiscoveryMD) != ""},
			{"03-questions.json", p.Artifacts.Questions != nil},
			{"05-spec.md", strings.TrimSpace(p.Artifacts.SpecMD) != ""},
			{"06-gate1.json", p.Artifacts.Gate1 != nil},
			{"07-review.json", p.Artifacts.Review != nil},
			{"08-consolidation.json", p.Artifacts.Consolidation != nil},
			{"09-delivery.json", p.Artifacts.Delivery != nil},
		}
		var rows []string
		for i := 0; i < len(artEntries); i += 2 {
			a := artEntries[i]
			b := artEntries[i+1]
			fmtEntry := func(name string, ready bool) string {
				if ready {
					return StyleOnBG(ColorOK, bg, true).Render("✓ ") + StyleOnBG(ColorText, bg, false).Render(name)
				}
				return StyleOnBG(ColorDim, bg, false).Render("○ " + name)
			}
			rows = append(rows, alignOnBG(fmtEntry(a.name, a.ready), fmtEntry(b.name, b.ready), iw, bg))
		}
		return t.RenderCard(w, StyleOnBG(ColorAccent, bg, true).Render("ARTEFATOS VERSIONADOS"), "", strings.Join(rows, "\n"), false)
	}

	if wrapW >= 80 {
		leftW := (wrapW - 2) / 2
		rightW := wrapW - 2 - leftW
		gap := StyleOnBG(ColorBG, ColorBG, false).Render("  ")
		blocks = append(blocks, lipgloss.JoinHorizontal(lipgloss.Top, renderDualGateCard(leftW), gap, renderArtifactsCard(rightW)))
	} else {
		blocks = append(blocks, renderDualGateCard(wrapW), renderArtifactsCard(wrapW))
	}

	// 4. Delivery Card
	if p.Artifacts.Delivery != nil {
		var dLines []string
		for _, r := range p.Artifacts.Delivery.Repositories {
			line := fmt.Sprintf("@%s  branch=%s  commits=%d  pushed=%v", r.Project, r.Branch, len(r.Commits), r.Pushed)
			if r.PRURL != "" {
				line += "  pr=" + r.PRURL
			}
			dLines = append(dLines, renderWrappedLinesOnBG(line, cardInnerW, ColorText, bg, false))
		}
		blocks = append(blocks, t.RenderCard(
			wrapW,
			StyleOnBG(ColorOK, bg, true).Render("✓ DELIVERY DETERMINÍSTICO"),
			StyleOnBG(ColorMuted, bg, false).Render(p.Artifacts.Delivery.Strategy),
			strings.Join(dLines, "\n"),
			false,
		))
	}

	// 5. Escalated Worktrees Card
	if meta.State == store.StateEscalated && len(p.Artifacts.Worktrees) > 0 {
		var wLines []string
		for proj, path := range p.Artifacts.Worktrees {
			wLines = append(wLines, renderWrappedLinesOnBG(fmt.Sprintf("@%s: %s", proj, path), cardInnerW, ColorText, ColorErrSoft, false))
		}
		blocks = append(blocks, t.RenderCard(
			wrapW,
			StyleOnBG(ColorErr, ColorErrSoft, true).Render("WORKTREES PRESERVADOS"),
			"",
			strings.Join(wLines, "\n"),
			true,
		))
	}

	return strings.Join(blocks, "\n\n")
}

func (p *RightPane) renderInteractiveQuestions(theme Theme, width int) string {
	if len(p.Drafts) == 0 {
		return StyleOnBG(ColorMuted, ColorBG, false).Render("Nenhuma pergunta pendente.")
	}
	d := p.Drafts[p.QuestionIdx]
	bg := ColorSurface
	cardInnerW := maxInt(16, width-6)

	// Stepper pills across all questions
	steps := make([]string, len(p.Drafts))
	for i, dr := range p.Drafts {
		id := dr.Question.ID
		if id == "" {
			id = fmt.Sprintf("Q%d", i+1)
		}
		switch {
		case i == p.QuestionIdx:
			steps[i] = theme.StepperCurrent.Render("▸ " + id)
		case dr.Confirmed:
			steps[i] = theme.StepperDone.Render("✓ " + id)
		default:
			steps[i] = theme.StepperPending.Render("○ " + id)
		}
	}
	stepperBar := alignOnBG(
		strings.Join(steps, StyleOnBG(ColorBG, ColorBG, false).Render("  ")),
		StyleOnBG(ColorMuted, ColorBG, false).Render(fmt.Sprintf("%d/%d confirmadas · Contrato B", p.confirmedCount(), len(p.Drafts))),
		width, ColorBG,
	)

	var bodyLines []string
	bodyLines = append(bodyLines, renderWrappedLinesOnBG(d.Question.Question, cardInnerW, ColorText, bg, true))
	bodyLines = append(bodyLines, renderWrappedLinesOnBG("Por que importa: "+d.Question.WhyItMatters, cardInnerW, ColorMuted, bg, false))
	bodyLines = append(bodyLines, StyleOnBG(bg, bg, false).Width(cardInnerW).Render(""))

	if d.Question.Type == "free_text" {
		bodyLines = append(bodyLines, StyleOnBG(ColorSubtext, bg, true).Render("Resposta:"))
		bodyLines = append(bodyLines, "  "+d.CustomInput.View())
	} else {
		for idx, opt := range d.Question.Options {
			isCursor := idx == d.OptionCursor
			isSelected := d.SelectedOptions[idx]
			rowBG := bg
			if isCursor {
				rowBG = ColorAccentSoft
			}

			mark := "( )"
			if d.Question.Type == "multi_choice" {
				mark = "[ ]"
			}
			if isSelected {
				if d.Question.Type == "multi_choice" {
					mark = "[x]"
				} else {
					mark = "(●)"
				}
			}

			bar := StyleOnBG(ColorDim, rowBG, false).Render(" ")
			if isCursor {
				bar = StyleOnBG(ColorAccent, rowBG, true).Render("▎")
			}
			markFG := ColorMuted
			if isSelected {
				markFG = ColorOK
			}
			prefix := bar + StyleOnBG(markFG, rowBG, isSelected).Render(" "+mark+" ")
			wrappedOpt := WrapText(opt, maxInt(12, cardInnerW-7))
			optLines := strings.Split(wrappedOpt, "\n")
			for li, ol := range optLines {
				if li == 0 {
					bodyLines = append(bodyLines, alignOnBG(prefix+StyleOnBG(ColorText, rowBG, isCursor || isSelected).Render(ol), "", cardInnerW, rowBG))
				} else {
					bodyLines = append(bodyLines, alignOnBG(StyleOnBG(ColorText, rowBG, isCursor || isSelected).Render("      "+ol), "", cardInnerW, rowBG))
				}
			}
		}
		bodyLines = append(bodyLines, StyleOnBG(bg, bg, false).Width(cardInnerW).Render(""))
		bodyLines = append(bodyLines, StyleOnBG(ColorMuted, bg, false).Width(cardInnerW).Render("Nota opcional ([e] editar):"))
		bodyLines = append(bodyLines, "  "+d.CustomInput.View())
	}

	qHeaderLeft := theme.PillWarn.Render(d.Question.ID) +
		StyleOnBG(ColorAccent, bg, true).Render("  @"+d.Question.Project) +
		StyleOnBG(ColorMuted, bg, false).Render(" · "+d.Question.Type)
	qHeaderRight := StyleOnBG(ColorMuted, bg, false).Render(fmt.Sprintf("Pergunta %d/%d", p.QuestionIdx+1, len(p.Drafts)))

	card := theme.RenderCard(width, qHeaderLeft, qHeaderRight, strings.Join(bodyLines, "\n"), false)
	return stepperBar + "\n\n" + card
}

func (p *RightPane) renderReadOnlyQuestions(wrapW int) string {
	t := p.Theme
	if p.Artifacts.Questions == nil {
		empty := renderWrappedLinesOnBG("Nenhuma pergunta gerada para esta demanda ainda.", maxInt(16, wrapW-6), ColorMuted, ColorSurface, false)
		return t.RenderCard(wrapW, StyleOnBG(ColorAccent, ColorSurface, true).Render("PERGUNTAS DE CLARIFICAÇÃO"), "", empty, false)
	}
	qr := p.Artifacts.Questions
	ansMap := make(map[string]contracts.Answer)
	if p.Artifacts.Answers != nil {
		for _, a := range p.Artifacts.Answers.Answers {
			ansMap[a.QuestionID] = a
		}
	}

	var blocks []string
	// Status header strip
	statusPill := t.PillOK.Render("✓ " + qr.Status)
	if len(ansMap) < len(qr.Questions) {
		statusPill = t.PillWarn.Render("? " + qr.Status)
	}
	topMeta := alignOnBG(
		statusPill+StyleOnBG(ColorSubtext, ColorBG, false).Render(fmt.Sprintf("  %d/%d respondidas", len(ansMap), len(qr.Questions))),
		StyleOnBG(ColorMuted, ColorBG, false).Render("Contrato B · read-only"),
		wrapW, ColorBG,
	)
	blocks = append(blocks, topMeta)

	bg := ColorSurface
	cardInnerW := maxInt(16, wrapW-6)

	for _, q := range qr.Questions {
		ans, answered := ansMap[q.ID]
		badge := t.PillMuted.Render("○ Pendente")
		if answered {
			badge = t.PillOK.Render("✓ Respondida")
		}
		hLeft := t.PillWarn.Render(q.ID) + StyleOnBG(ColorAccent, bg, true).Render("  @"+q.Project)

		var qLines []string
		qLines = append(qLines, renderWrappedLinesOnBG(q.Question, cardInnerW, ColorText, bg, true))
		qLines = append(qLines, renderWrappedLinesOnBG("Motivo: "+q.WhyItMatters, cardInnerW, ColorMuted, bg, false))
		if answered {
			qLines = append(qLines, StyleOnBG(bg, bg, false).Width(cardInnerW).Render(""))
			ansText := "✓ Resposta: " + strings.Join(ans.SelectedOptions, ", ")
			if ans.CustomNote != "" {
				ansText += " (nota: " + ans.CustomNote + ")"
			}
			qLines = append(qLines, renderWrappedLinesOnBG(ansText, cardInnerW, ColorOK, ColorOKSoft, true))
		}
		blocks = append(blocks, t.RenderCard(wrapW, hLeft, badge, strings.Join(qLines, "\n"), false))
	}

	return strings.Join(blocks, "\n\n")
}

func (p *RightPane) renderSpecContent(wrapW int) string {
	t := p.Theme
	md := strings.TrimSpace(p.Artifacts.SpecMD)
	if md == "" {
		empty := renderWrappedLinesOnBG("Spec (05-spec.md) ainda não gerada para esta demanda.", maxInt(16, wrapW-6), ColorMuted, ColorSurface, false)
		return t.RenderCard(wrapW, StyleOnBG(ColorAccent, ColorSurface, true).Render("ESPECIFICAÇÃO CANÔNICA"), "", empty, false)
	}
	renderW := maxInt(30, p.Viewport.Width-2)
	if md != p.lastRenderedSpecMD || renderW != p.lastRenderedWidth || p.cachedSpecRender == "" {
		rendered, err := renderMarkdownGlamour(md, renderW)
		if err != nil || strings.TrimSpace(rendered) == "" {
			rendered = md
		}
		p.lastRenderedSpecMD = md
		p.lastRenderedWidth = renderW
		p.cachedSpecRender = rendered
	}

	if p.Artifacts.Spec != nil {
		sp := p.Artifacts.Spec
		bg := ColorSurface
		cardInnerW := maxInt(16, wrapW-6)
		hLeft := StyleOnBG(ColorAccent, bg, true).Render(sp.Title)
		hRight := t.PillRun.Render(sp.CommitType) + StyleOnBG(bg, bg, false).Render(" ") + t.PillMuted.Render(sp.BranchSlug)
		metaLine := fmt.Sprintf("Ordem de execução: %s", formatProjectTags(sp.ExecutionOrder))
		headerCard := t.RenderCard(wrapW, hLeft, hRight, renderWrappedLinesOnBG(metaLine, cardInnerW, ColorSubtext, bg, false), false)
		return headerCard + "\n" + p.cachedSpecRender
	}
	return p.cachedSpecRender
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

func (p *RightPane) renderLogsContent(wrapW int) string {
	var raw strings.Builder
	showLive := len(p.LiveLogs) > 0 && (p.LiveLogsRunID == "" || (p.Artifacts.Meta != nil && p.Artifacts.Meta.RunID == p.LiveLogsRunID))
	if showLive {
		raw.WriteString(strings.Join(p.LiveLogs, "\n"))
	} else if strings.TrimSpace(p.Artifacts.RunLog) != "" {
		raw.WriteString(strings.TrimRight(p.Artifacts.RunLog, "\n"))
	}
	if strings.TrimSpace(p.Artifacts.ExecutionLog) != "" {
		if raw.Len() > 0 {
			raw.WriteString("\n\n--- 06-execution.log ---\n")
		}
		raw.WriteString(p.Artifacts.ExecutionLog)
	}
	if raw.Len() == 0 {
		empty := renderWrappedLinesOnBG("Nenhum log -p disponível para esta demanda ainda.", maxInt(16, wrapW-6), ColorMuted, ColorSurface, false)
		return p.Theme.RenderCard(wrapW, StyleOnBG(ColorAccent, ColorSurface, true).Render("STREAM -p"), "", empty, false)
	}

	header := alignOnBG(
		StyleOnBG(ColorOK, ColorBG, true).Render("● ")+StyleOnBG(ColorMuted, ColorBG, false).Render("Stream -p · Process Group isolado"),
		StyleOnBG(ColorMuted, ColorBG, false).Render("[g] topo · [G] fim"),
		wrapW, ColorBG,
	)

	wrapped := WrapText(raw.String(), wrapW)
	lines := strings.Split(wrapped, "\n")
	out := make([]string, 0, len(lines)+2)
	out = append(out, header, StyleOnBG(ColorHairline, ColorBG, false).Render(strings.Repeat("─", wrapW)))
	for _, ln := range lines {
		out = append(out, p.Theme.FormatLogLine(ln))
	}
	return strings.Join(out, "\n")
}

func (p *RightPane) renderDeliverySelector(theme Theme, width int) string {
	bg := ColorSurface
	innerW := maxInt(16, width-6)
	var rows []string
	for i, s := range DeliveryStrategies {
		desc := deliveryStrategyDescriptions[s]
		if i == p.DeliveryIdx {
			bar := StyleOnBG(ColorAccent, ColorAccentSoft, true).Render("▎")
			row := fmt.Sprintf(" ▸ %-15s  %s", s, desc)
			rows = append(rows, bar+StyleOnBG(ColorText, ColorAccentSoft, true).Width(maxInt(10, innerW-1)).Render(Truncate(row, maxInt(10, innerW-1))))
		} else {
			row := fmt.Sprintf("   %-15s  %s", s, desc)
			rows = append(rows, StyleOnBG(ColorMuted, bg, false).Width(innerW).Render(Truncate(row, innerW)))
		}
	}
	return theme.RenderCard(
		width,
		StyleOnBG(ColorOK, bg, true).Render("▸ ENTREGA DETERMINÍSTICA (0 TOKENS)"),
		StyleOnBG(ColorMuted, bg, false).Render("internal/gitops"),
		strings.Join(rows, "\n"),
		false,
	)
}

func (p *RightPane) renderDiffPRContent(wrapW int) string {
	t := p.Theme
	bg := ColorSurface
	var blocks []string

	renderGate1 := func(w int) string {
		g := p.Artifacts.Gate1
		iw := maxInt(14, w-6)
		badge := t.PillOK.Render("✓ PASS")
		if !g.Passed {
			badge = t.PillErr.Render("✗ FAIL")
		}
		var lines []string
		if len(g.ScopeViolations) > 0 {
			lines = append(lines, StyleOnBG(ColorErr, bg, true).Width(iw).Render("Scope Violations:"))
			for _, v := range g.ScopeViolations {
				lines = append(lines, renderWrappedLinesOnBG(fmt.Sprintf("✗ @%s %s (%s)", v.Project, v.File, v.Status), iw, ColorErr, bg, false))
			}
		} else {
			lines = append(lines, StyleOnBG(ColorOK, bg, true).Width(iw).Render("✓ Scope Guard: 0 violações fora da Spec"))
		}
		for _, c := range g.ProjectChecks {
			mark := "✓"
			fg := ColorOK
			if c.ExitCode != 0 {
				mark = "✗"
				fg = ColorErr
			}
			lines = append(lines, renderWrappedLinesOnBG(
				fmt.Sprintf("%s @%s `%s` -> exit=%d (%dms)", mark, c.Project, c.Command, c.ExitCode, c.DurationMs),
				iw, fg, bg, false,
			))
		}
		return t.RenderCard(w, StyleOnBG(ColorAccent, bg, true).Render(fmt.Sprintf("GATE 1 (Pass %d)", g.Pass)), badge, strings.Join(lines, "\n"), !g.Passed)
	}

	renderCritic := func(w int) string {
		r := p.Artifacts.Review
		iw := maxInt(14, w-6)
		badge := t.PillOK.Render("✓ APPROVE")
		if r.Verdict != "approve" {
			badge = t.PillErr.Render("✗ " + strings.ToUpper(r.Verdict))
		}
		var lines []string
		if len(r.Defects) == 0 {
			lines = append(lines, StyleOnBG(ColorOK, bg, true).Width(iw).Render("✓ Sem defeitos apontados."))
		}
		for _, d := range r.Defects {
			sevPill := t.PillMuted.Render(strings.ToUpper(d.Severity))
			if d.Severity == "blocker" || d.Severity == "major" {
				sevPill = t.PillErr.Render(strings.ToUpper(d.Severity))
			} else if d.Severity == "minor" {
				sevPill = t.PillWarn.Render(strings.ToUpper(d.Severity))
			}
			head := sevPill + StyleOnBG(ColorSubtext, bg, false).Render(fmt.Sprintf(" %s @%s %s", d.ID, d.Project, d.File))
			lines = append(lines, alignOnBG(head, "", iw, bg))
			lines = append(lines, renderWrappedLinesOnBG("  "+d.Issue, iw, ColorText, bg, false))
		}
		return t.RenderCard(w, StyleOnBG(ColorAccent, bg, true).Render(fmt.Sprintf("BLIND CRITIC (Pass %d)", r.Pass)), badge, strings.Join(lines, "\n"), r.Verdict != "approve")
	}

	if p.Artifacts.Gate1 != nil && p.Artifacts.Review != nil && wrapW >= 80 {
		leftW := (wrapW - 2) / 2
		rightW := wrapW - 2 - leftW
		gap := StyleOnBG(ColorBG, ColorBG, false).Render("  ")
		blocks = append(blocks, lipgloss.JoinHorizontal(lipgloss.Top, renderGate1(leftW), gap, renderCritic(rightW)))
	} else {
		if p.Artifacts.Gate1 != nil {
			blocks = append(blocks, renderGate1(wrapW))
		}
		if p.Artifacts.Review != nil {
			blocks = append(blocks, renderCritic(wrapW))
		}
	}

	if p.Artifacts.Consolidation != nil {
		c := p.Artifacts.Consolidation
		iw := maxInt(14, wrapW-6)
		body := renderWrappedLinesOnBG(
			fmt.Sprintf("Specs As-Built: %d  ·  Atualizações de memória .koda/: %d", len(c.AsBuiltSpecs), len(c.MemoryUpdates)),
			iw, ColorText, bg, false,
		)
		blocks = append(blocks, t.RenderCard(wrapW, StyleOnBG(ColorAccent, bg, true).Render("CONSOLIDAÇÃO AS-BUILT & .koda/"), t.PillOK.Render("✓ OK"), body, false))
	}

	if p.Artifacts.Delivery != nil {
		d := p.Artifacts.Delivery
		iw := maxInt(14, wrapW-6)
		var lines []string
		for _, r := range d.Repositories {
			lines = append(lines, StyleOnBG(ColorAccent, bg, true).Width(iw).Render("@"+r.Project))
			lines = append(lines, renderWrappedLinesOnBG(fmt.Sprintf("  Branch:  %s (base: %s)", r.Branch, r.BaseBranch), iw, ColorText, bg, false))
			lines = append(lines, renderWrappedLinesOnBG(fmt.Sprintf("  Commits: %d · Pushed: %v", len(r.Commits), r.Pushed), iw, ColorSubtext, bg, false))
			for _, cm := range r.Commits {
				lines = append(lines, renderWrappedLinesOnBG(fmt.Sprintf("    - %s %s", cm.SHA, cm.Message), iw, ColorMuted, bg, false))
			}
			if r.PRURL != "" {
				lines = append(lines, renderWrappedLinesOnBG("  PR URL:  "+r.PRURL, iw, ColorOK, bg, true))
			}
		}
		blocks = append(blocks, t.RenderCard(wrapW, StyleOnBG(ColorOK, bg, true).Render("DELIVERY"), StyleOnBG(ColorMuted, bg, false).Render(d.Strategy), strings.Join(lines, "\n"), false))
	}

	if len(blocks) == 0 {
		empty := renderWrappedLinesOnBG("Aguardando resultados de Gate 1, Blind Critic e Delivery.", maxInt(16, wrapW-6), ColorMuted, ColorSurface, false)
		return t.RenderCard(wrapW, StyleOnBG(ColorAccent, ColorSurface, true).Render("DUAL GATE & DELIVERY"), "", empty, false)
	}
	return strings.Join(blocks, "\n\n")
}
