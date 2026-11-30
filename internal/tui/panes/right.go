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
// glamour Markdown rendering, live progress banner, and interactive human checkpoints.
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
	// Reserve lines for: underline tab bar (2) + optional banner/action bar (3)
	vpH := maxInt(4, height-5)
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

	// Guard against accidental premature Ctrl+S on multi-question forms.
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
		x += w + 1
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
	if tab == p.ActiveTab {
		return theme.TabActive.Render(label)
	}
	return theme.TabInactive.Render(label)
}

// RefreshViewport rebuilds the content for scrollable tabs (Summary, Spec, Logs, Diff&PR).
func (p *RightPane) RefreshViewport() {
	wrapW := maxInt(20, p.Viewport.Width)
	switch p.ActiveTab {
	case TabSummary:
		p.Viewport.SetContent(p.renderSummaryContent(wrapW))
	case TabQuestions:
		if !p.QuestionsActive {
			p.Viewport.SetContent(WrapText(p.renderReadOnlyQuestions(), wrapW))
		}
	case TabSpec:
		p.Viewport.SetContent(p.renderSpecContent())
	case TabLogs:
		p.Viewport.SetContent(p.renderLogsContent(wrapW))
	case TabDiffPR:
		p.Viewport.SetContent(p.renderDiffPRContent(wrapW))
	}
}

// View renders the complete Atelier Noir detail panel with underline tabs, status/checkpoint banner,
// accurately sized scrollable viewport, and contextual action bar.
func (p *RightPane) View(theme Theme, width, height int, focused bool) string {
	p.Theme = theme
	innerW := maxInt(20, width-4)
	innerH := maxInt(4, height)

	// 1. Underline tab bar with subtle focus accent
	tabs := make([]string, len(rightTabLabels))
	for i, lbl := range rightTabLabels {
		tabs[i] = p.renderSingleTab(theme, RightTab(i), lbl)
	}
	tabRow := lipgloss.JoinHorizontal(lipgloss.Bottom, joinWithGap(tabs, " ")...)

	// Fill remaining tab bar bottom border cleanly
	tabBarW := lipgloss.Width(tabRow)
	if pad := innerW - tabBarW; pad > 0 {
		hint := ""
		if pad >= 22 {
			focusTag := "  "
			if focused {
				focusTag = theme.AccentBar.Render("▎ ")
			}
			hint = focusTag + theme.ItemMuted.Render("[ / ] abas · [b] zoom")
		}
		filler := lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(ColorHairline).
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
				Truncate(fmt.Sprintf("⚡ PERGUNTA %d/%d — Pressione [Enter] para confirmar e ir para a próxima", p.QuestionIdx+1, len(p.Drafts)), maxInt(10, innerW-2)),
			)
		}
	} else if p.ActiveTab == TabSpec && p.SpecApprovalActive {
		banner = theme.CheckpointBanner.Width(innerW).Render(
			Truncate("⚡ SPEC PRONTA — Revise abaixo e pressione [a] Aprovar, [r] Revisar ou [x] Cancelar", maxInt(10, innerW-2)),
		)
	} else if p.ActiveTab == TabDiffPR && p.DeliveryApprovalActive {
		banner = theme.CheckpointBanner.Width(innerW).Render(
			Truncate("⚡ ENTREGA PRONTA — Escolha a estratégia abaixo e pressione [Enter]", maxInt(10, innerW-2)),
		)
	} else if p.QuestionsActive {
		banner = theme.CheckpointBanner.Width(innerW).Render(
			Truncate("⚡ AÇÃO NECESSÁRIA — Perguntas pendentes na aba [Perguntas ●]", maxInt(10, innerW-2)),
		)
	} else if p.SpecApprovalActive {
		banner = theme.CheckpointBanner.Width(innerW).Render(
			Truncate("⚡ AÇÃO NECESSÁRIA — Spec pronta para aprovação na aba [Spec ●]", maxInt(10, innerW-2)),
		)
	} else if p.DeliveryApprovalActive {
		banner = theme.CheckpointBanner.Width(innerW).Render(
			Truncate("⚡ AÇÃO NECESSÁRIA — Escolha a entrega na aba [Diff & PR ●]", maxInt(10, innerW-2)),
		)
	} else if p.CanResume && p.ActiveTab == TabSummary && p.Artifacts.Meta != nil {
		banner = theme.WarnBanner.Width(innerW).Render(
			Truncate(fmt.Sprintf("↻ Demanda em estado %s — pressione [r] para retomar do último artefato salvo", p.Artifacts.Meta.State), maxInt(10, innerW-2)),
		)
	}

	// 3. Contextual action bar
	var actionBar string
	if p.ActiveTab == TabQuestions && p.QuestionsActive {
		enterLabel := "Confirmar e Próxima →"
		if p.QuestionIdx >= len(p.Drafts)-1 {
			enterLabel = "Confirmar"
		}
		actionBar = theme.ActionBar.Width(innerW).Render(
			strings.Join([]string{
				theme.FormatKeyHint("↑/↓", "Opção"),
				theme.FormatKeyHint("Space", "Marcar"),
				theme.FormatKeyHint("Enter", enterLabel),
				theme.FormatKeyHint("←/→", "Navegar"),
				theme.FormatKeyHint("e", "Nota"),
				theme.FormatKeyHint("Ctrl+S", "Enviar Todas"),
			}, "  "),
		)
	} else if p.ActiveTab == TabSpec && p.SpecApprovalActive {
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
		actionBar = theme.ActionBar.Width(innerW).Render(
			strings.Join([]string{
				theme.FormatKeyHint("↑/↓", "Estratégia"),
				theme.FormatKeyHint("Enter", "Executar Delivery (0 tokens)"),
			}, "  "),
		)
	} else if p.CanResume && p.ActiveTab == TabSummary {
		actionBar = theme.ActionBar.Width(innerW).Render(
			theme.FormatKeyHint("r", "Retomar Demanda (reaproveita artefatos e worktree)"),
		)
	}

	// 4. Exact dynamic height budget for viewport (prevents overflow on all tabs)
	usedLines := lipgloss.Height(tabRow)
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

	sections := []string{tabRow}
	if banner != "" {
		sections = append(sections, banner)
	}
	sections = append(sections, body)
	if actionBar != "" {
		sections = append(sections, actionBar)
	}

	content := lipgloss.JoinVertical(lipgloss.Left, sections...)
	return theme.RightFrame.Width(maxInt(22, width)).Height(innerH).Render(content)
}

func joinWithGap(items []string, gap string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items)*2-1)
	for i, it := range items {
		if i > 0 {
			out = append(out, gap)
		}
		out = append(out, it)
	}
	return out
}

func (p *RightPane) renderSummaryContent(wrapW int) string {
	t := p.Theme
	meta := p.Artifacts.Meta
	if meta == nil {
		return t.ItemMuted.Render("Nenhuma demanda selecionada.\n\nPressione [n] para iniciar uma Nova Demanda (@projeto texto) ou [Ctrl+K] para abrir a Command Palette.")
	}

	var b strings.Builder

	// Top error / escalation callout if present
	if strings.TrimSpace(meta.Error) != "" {
		errLine := WrapText("Erro: "+meta.Error, wrapW)
		b.WriteString(t.ErrorText.Render(errLine) + "\n\n")
	}

	// Contexto da Demanda (clean Atelier Noir typography)
	b.WriteString(t.CardTitle.Render("CONTEXTO DA DEMANDA") + "\n")
	b.WriteString(t.Divider.Render(strings.Repeat("─", minInt(wrapW, 56))) + "\n")

	fmt.Fprintf(&b, "%s  %s\n", t.ItemMuted.Render("Run ID:  "), t.ItemNormal.Render(meta.RunID))
	fmt.Fprintf(&b, "%s  %s\n", t.ItemMuted.Render("Estado:  "), t.StateBadge(meta.State))
	fmt.Fprintf(&b, "%s  %s\n", t.ItemMuted.Render("Projetos:"), t.PaneTitleFocus.Render(formatProjectTags(meta.Projects)))
	fmt.Fprintf(&b, "%s  %s\n", t.ItemMuted.Render("Agente:  "), t.ItemNormal.Render(fmt.Sprintf("%s (%s → %s)", meta.Agent, meta.OrchestratorModel, meta.ExecutorModel)))
	promptWrapped := WrapText("Prompt:   "+meta.Prompt, wrapW)
	b.WriteString(promptWrapped + "\n\n")

	// Dual Gate & Spec Scorecard
	b.WriteString(t.CardTitle.Render("DUAL GATE & QUALIDADE") + "\n")
	b.WriteString(t.Divider.Render(strings.Repeat("─", minInt(wrapW, 56))) + "\n")

	if p.Artifacts.Spec != nil {
		fmt.Fprintf(&b, "  %s %s (%s / %s)\n",
			t.BadgeOK.Render("✓"),
			t.ItemNormal.Render(p.Artifacts.Spec.Title),
			p.Artifacts.Spec.CommitType,
			p.Artifacts.Spec.BranchSlug,
		)
	} else {
		fmt.Fprintf(&b, "  %s\n", t.ItemMuted.Render("○ Spec ainda não gerada"))
	}

	if p.Artifacts.Gate1 != nil {
		g := p.Artifacts.Gate1
		status := t.BadgeOK.Render("✓ PASS")
		if !g.Passed {
			status = t.BadgeErr.Render("✗ FAIL")
		}
		fmt.Fprintf(&b, "  Gate 1 (pass %d): %s  %s\n",
			g.Pass,
			status,
			t.ItemMuted.Render(fmt.Sprintf("checks=%d · scope_violations=%d", len(g.ProjectChecks), len(g.ScopeViolations))),
		)
	} else {
		fmt.Fprintf(&b, "  %s\n", t.ItemMuted.Render("○ Gate 1 (Checks + Diff Scope Guard): aguardando execução"))
	}

	if p.Artifacts.Review != nil {
		r := p.Artifacts.Review
		verdict := t.BadgeOK.Render("✓ APPROVE")
		if r.Verdict != "approve" {
			verdict = t.BadgeErr.Render("✗ " + strings.ToUpper(r.Verdict))
		}
		fmt.Fprintf(&b, "  Blind Critic (pass %d): %s  %s\n",
			r.Pass,
			verdict,
			t.ItemMuted.Render(fmt.Sprintf("defects=%d", len(r.Defects))),
		)
	} else {
		fmt.Fprintf(&b, "  %s\n", t.ItemMuted.Render("○ Blind Critic (revisão independente): pendente"))
	}

	// Artifacts status pills
	b.WriteByte('\n')
	b.WriteString(t.CardTitle.Render("ARTEFATOS VERSIONADOS") + "\n")
	b.WriteString(t.Divider.Render(strings.Repeat("─", minInt(wrapW, 56))) + "\n")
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
	var pills []string
	for _, ae := range artEntries {
		if ae.ready {
			pills = append(pills, t.BadgeOK.Render("✓ "+ae.name))
		} else {
			pills = append(pills, t.ItemMuted.Render("○ "+ae.name))
		}
	}
	b.WriteString("  " + strings.Join(pills[:4], "  ") + "\n")
	b.WriteString("  " + strings.Join(pills[4:], "  ") + "\n")

	if p.Artifacts.Delivery != nil {
		b.WriteByte('\n')
		b.WriteString(t.CardTitle.Render(fmt.Sprintf("DELIVERY (%s)", p.Artifacts.Delivery.Strategy)) + "\n")
		b.WriteString(t.Divider.Render(strings.Repeat("─", minInt(wrapW, 56))) + "\n")
		for _, r := range p.Artifacts.Delivery.Repositories {
			line := fmt.Sprintf("  @%s  branch=%s  commits=%d  pushed=%v", r.Project, r.Branch, len(r.Commits), r.Pushed)
			if r.PRURL != "" {
				line += "  pr=" + r.PRURL
			}
			b.WriteString(WrapText(line, wrapW) + "\n")
		}
	}

	if meta.State == store.StateEscalated && len(p.Artifacts.Worktrees) > 0 {
		b.WriteByte('\n')
		b.WriteString(t.ErrorText.Render("WORKTREES PRESERVADOS PARA INSPEÇÃO MANUAL") + "\n")
		for proj, path := range p.Artifacts.Worktrees {
			b.WriteString(WrapText(fmt.Sprintf("  - @%s: %s", proj, path), wrapW) + "\n")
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

	// Visual stepper across all questions (e.g., [✓ Q1] [▸ Q2] [○ Q3])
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
	fmt.Fprintf(&b, "%s  %s\n\n", strings.Join(steps, "  "), theme.ItemMuted.Render(fmt.Sprintf("(%d/%d confirmadas)", p.confirmedCount(), len(p.Drafts))))
	fmt.Fprintf(&b, "%s  %s  %s\n",
		theme.BadgeWarn.Render(fmt.Sprintf("Pergunta %d/%d", p.QuestionIdx+1, len(p.Drafts))),
		theme.PaneTitleFocus.Render("@"+d.Question.Project),
		theme.ItemMuted.Render("· "+d.Question.Type),
	)
	b.WriteString(theme.Divider.Render(strings.Repeat("─", minInt(width, 60))) + "\n")
	fmt.Fprintf(&b, "%s\n", theme.ItemNormal.Bold(true).Render(WrapText(d.Question.Question, maxInt(20, width))))
	fmt.Fprintf(&b, "%s\n\n", theme.ItemMuted.Render(WrapText("Por que importa: "+d.Question.WhyItMatters, maxInt(20, width))))

	if d.Question.Type == "free_text" {
		b.WriteString(theme.ItemMuted.Render("Resposta:") + "\n")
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
			line := WrapText(fmt.Sprintf("%s%s %s", cursor, mark, opt), maxInt(20, width-2))
			if idx == d.OptionCursor {
				b.WriteString(theme.AccentBar.Render("▎") + theme.ItemSelected.Render(" "+line) + "\n")
			} else {
				b.WriteString("  " + line + "\n")
			}
		}
		b.WriteString("\n" + theme.ItemMuted.Render("Nota opcional ([e] editar):") + "\n  " + d.CustomInput.View() + "\n")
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
		return p.Theme.ItemMuted.Render("Spec (05-spec.md) ainda não gerada para esta demanda.")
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
		return p.Theme.ItemMuted.Render("Nenhum log -p disponível para esta demanda ainda.")
	}

	wrapped := WrapText(raw.String(), wrapW)
	lines := strings.Split(wrapped, "\n")
	out := make([]string, len(lines))
	for i, ln := range lines {
		out[i] = p.Theme.FormatLogLine(ln)
	}
	return strings.Join(out, "\n")
}

func (p *RightPane) renderDeliverySelector(theme Theme, width int) string {
	var b strings.Builder
	b.WriteString(theme.CardTitle.Render("ENTREGA DETERMINÍSTICA (0 TOKENS · internal/gitops)") + "\n")
	for i, s := range DeliveryStrategies {
		desc := deliveryStrategyDescriptions[s]
		if i == p.DeliveryIdx {
			row := fmt.Sprintf(" ▸ %-15s  %s", s, desc)
			b.WriteString(theme.AccentBar.Render("▎") + theme.ItemSelected.Width(maxInt(10, width-1)).Render(Truncate(row, maxInt(10, width-1))) + "\n")
		} else {
			row := fmt.Sprintf("   %-15s  %s", s, desc)
			b.WriteString(theme.ItemMuted.Render(Truncate(row, width)) + "\n")
		}
	}
	return b.String()
}

func (p *RightPane) renderDiffPRContent(wrapW int) string {
	t := p.Theme
	var b strings.Builder

	if p.Artifacts.Gate1 != nil {
		g := p.Artifacts.Gate1
		badge := t.BadgeOK.Render("✓ PASS")
		if !g.Passed {
			badge = t.BadgeErr.Render("✗ FAIL")
		}
		b.WriteString(t.CardTitle.Render(fmt.Sprintf("GATE 1 — CHECKS & SCOPE GUARD (Pass %d)", g.Pass)) + "  " + badge + "\n")
		b.WriteString(t.Divider.Render(strings.Repeat("─", minInt(wrapW, 56))) + "\n")
		if len(g.ScopeViolations) > 0 {
			b.WriteString(t.ErrorText.Render("  Scope Violations:") + "\n")
			for _, v := range g.ScopeViolations {
				b.WriteString(t.ErrorText.Render(WrapText(fmt.Sprintf("    ✗ @%s %s (%s)", v.Project, v.File, v.Status), wrapW)) + "\n")
			}
		} else {
			b.WriteString(t.BadgeOK.Render("  ✓ Scope Guard: 0 violações fora da Spec") + "\n")
		}
		for _, c := range g.ProjectChecks {
			mark := t.BadgeOK.Render("✓")
			if c.ExitCode != 0 {
				mark = t.BadgeErr.Render("✗")
			}
			line := WrapText(fmt.Sprintf("@%s `%s` -> exit=%d (%dms)", c.Project, c.Command, c.ExitCode, c.DurationMs), maxInt(16, wrapW-4))
			b.WriteString("  " + mark + " " + line + "\n")
		}
		b.WriteByte('\n')
	}

	if p.Artifacts.Review != nil {
		r := p.Artifacts.Review
		badge := t.BadgeOK.Render("✓ APPROVE")
		if r.Verdict != "approve" {
			badge = t.BadgeErr.Render("✗ " + strings.ToUpper(r.Verdict))
		}
		b.WriteString(t.CardTitle.Render(fmt.Sprintf("BLIND CRITIC (Pass %d)", r.Pass)) + "  " + badge + "\n")
		b.WriteString(t.Divider.Render(strings.Repeat("─", minInt(wrapW, 56))) + "\n")
		if len(r.Defects) == 0 {
			b.WriteString(t.BadgeOK.Render("  ✓ Sem defeitos apontados.") + "\n")
		}
		for _, d := range r.Defects {
			sevStyle := t.BadgeMuted
			if d.Severity == "blocker" || d.Severity == "major" {
				sevStyle = t.BadgeErr
			} else if d.Severity == "minor" {
				sevStyle = t.BadgeWarn
			}
			head := fmt.Sprintf("  %s %s @%s %s", sevStyle.Render("["+strings.ToUpper(d.Severity)+"]"), t.ItemMuted.Render(d.ID), d.Project, d.File)
			b.WriteString(head + "\n")
			b.WriteString("    " + WrapText(d.Issue, maxInt(16, wrapW-4)) + "\n")
		}
		b.WriteByte('\n')
	}

	if p.Artifacts.Consolidation != nil {
		c := p.Artifacts.Consolidation
		b.WriteString(t.CardTitle.Render("CONSOLIDAÇÃO AS-BUILT & .koda/") + "\n")
		b.WriteString(t.Divider.Render(strings.Repeat("─", minInt(wrapW, 56))) + "\n")
		fmt.Fprintf(&b, "  Specs As-Built: %d  ·  Memory Updates: %d\n\n", len(c.AsBuiltSpecs), len(c.MemoryUpdates))
	}

	if p.Artifacts.Delivery != nil {
		d := p.Artifacts.Delivery
		b.WriteString(t.CardTitle.Render(fmt.Sprintf("DELIVERY (%s)", d.Strategy)) + "\n")
		b.WriteString(t.Divider.Render(strings.Repeat("─", minInt(wrapW, 56))) + "\n")
		for _, r := range d.Repositories {
			b.WriteString("  " + t.PaneTitleFocus.Render("@"+r.Project) + "\n")
			fmt.Fprintf(&b, "    Branch:  %s (base: %s)\n", r.Branch, r.BaseBranch)
			fmt.Fprintf(&b, "    Commits: %d\n", len(r.Commits))
			for _, cm := range r.Commits {
				b.WriteString(WrapText(fmt.Sprintf("      - %s %s", cm.SHA, cm.Message), wrapW) + "\n")
			}
			fmt.Fprintf(&b, "    Pushed:  %v\n", r.Pushed)
			if r.PRURL != "" {
				b.WriteString("    PR URL:  " + t.BadgeOK.Render(r.PRURL) + "\n")
			}
		}
	}

	if b.Len() == 0 {
		return t.ItemMuted.Render("Aguardando resultados de Gate 1, Blind Critic e Delivery.")
	}
	return b.String()
}
