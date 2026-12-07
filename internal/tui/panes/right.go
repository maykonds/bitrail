package panes

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	"bitrail/internal/contracts"
	"bitrail/internal/preflight"
	"bitrail/internal/store"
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

// rightTabShortLabels are used when the pane is too narrow for the full tab labels.
var rightTabShortLabels = []string{"Resumo", "Perg.", "Spec", "Logs", "Diff"}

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
	Impact        *preflight.ImpactReport // 01-impact.json (M24)
}

// AssumptionDraft stores interactive batch confirmation state for one Discovery assumption (M25).
type AssumptionDraft struct {
	Assumption contracts.Assumption
	Confirmed  bool // default true; Space toggles to false ("premissa falsa")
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

	Artifacts RunArtifacts
	// live is the live-log buffer shown in the Logs tab: the selected run's buffer (each run
	// owns one, see BindLive). Never nil.
	live *LiveLog
	// logs caches the rendering of the static run.log / 06-execution.log.
	logs logRenderCache
	// logsDirty defers the Logs viewport refresh to the next View (once per frame instead of
	// once per token); logsStick remembers whether the user was following the tail.
	logsDirty bool
	logsStick bool

	// Live activity banner text shown while an LLM/FSM phase is running.
	ActivityBannerText string
	// CanResume indicates that the currently selected demand can be resumed (no active session, state != DONE).
	CanResume bool
	// Welcome feeds the empty-state onboarding dashboard (no demand selected).
	Welcome WelcomeInfo
	// PipelineLine is the pre-rendered FSM track shown under the tabs (set by the app per render).
	PipelineLine string
	lastFocused  bool

	// Interactive state for AWAITING_ANSWERS
	QuestionsActive   bool
	QuestionIdx       int
	Drafts            []QuestionDraft
	Assumptions       []AssumptionDraft
	AssumptionIdx     int
	InAssumptions     bool
	EditingNote       bool
	pendingSubmitWarn string

	// Interactive state for AWAITING_SPEC_APPROVAL
	SpecApprovalActive bool
	RevisingSpec       bool
	RevisionInput      textinput.Model
	LegacyOversize     string
	OversizeWarned     bool

	// Interactive state for AWAITING_DELIVERY_APPROVAL
	DeliveryApprovalActive bool
	DeliveryIdx            int

	lastRenderedSpecMD string
	lastRenderedWidth  int
	cachedSpecRender   string

	// Render caches (C3): pure memoization, the rendered output is unchanged.
	lastWrapWidth  int // width the viewport content was last wrapped at
	tabsKey        tabSegmentsKey
	tabsCache      []string
	questionsKey   string
	questionsCache string
	welcomeKey     welcomeCacheKey
}

type tabSegmentsKey struct {
	width          int
	focused, valid bool
	tab            RightTab
	alerts         [3]bool
}

type welcomeCacheKey struct {
	projects *ProjectItem
	projN    int
	agents   *AgentItem
	agN      int
	active   string
	width    int
}

// viewportContentWidth is the single source of the viewport width for a pane width: content
// is wrapped (SetSize/RefreshViewport) and displayed (View) at exactly this width.
func viewportContentWidth(width int) int {
	return maxInt(18, maxInt(20, width-2)-2)
}

// NewRightPane initializes a RightPane with default Atelier Noir theme, inputs, and viewport.
func NewRightPane() *RightPane {
	vp := viewport.New(60, 20)
	vp.Style = lipgloss.NewStyle().Background(ColorBG).Foreground(ColorText)
	rev := textinput.New()
	rev.Placeholder = "Descreva os ajustes desejados na Spec..."
	rev.CharLimit = 500
	styleInputOnBG(&rev)
	return &RightPane{
		ActiveTab:     TabSummary,
		Viewport:      vp,
		Theme:         DefaultTheme(),
		RevisionInput: rev,
		live:          NewLiveLog(""),
	}
}

// CheckpointState is the interactive human-checkpoint state of one run (questions form,
// Spec approval/revision, delivery selector). With concurrent runs the pane shows the
// selected run's state; the app saves/restores it when the selection changes (M10).
type CheckpointState struct {
	QuestionsActive        bool
	QuestionIdx            int
	Drafts                 []QuestionDraft
	Assumptions            []AssumptionDraft
	AssumptionIdx          int
	InAssumptions          bool
	SpecApprovalActive     bool
	RevisingSpec           bool
	Revision               string
	LegacyOversize         string
	OversizeWarned         bool
	DeliveryApprovalActive bool
	DeliveryIdx            int
}

// Pending reports whether the run waits for a human decision.
func (c CheckpointState) Pending() bool {
	return c.QuestionsActive || c.SpecApprovalActive || c.DeliveryApprovalActive
}

// SaveCheckpoint snapshots the pane's interactive checkpoint state.
func (p *RightPane) SaveCheckpoint() CheckpointState {
	return CheckpointState{
		QuestionsActive:        p.QuestionsActive,
		QuestionIdx:            p.QuestionIdx,
		Drafts:                 p.Drafts,
		Assumptions:            p.Assumptions,
		AssumptionIdx:          p.AssumptionIdx,
		InAssumptions:          p.InAssumptions,
		SpecApprovalActive:     p.SpecApprovalActive,
		RevisingSpec:           p.RevisingSpec,
		Revision:               p.RevisionInput.Value(),
		LegacyOversize:         p.LegacyOversize,
		OversizeWarned:         p.OversizeWarned,
		DeliveryApprovalActive: p.DeliveryApprovalActive,
		DeliveryIdx:            p.DeliveryIdx,
	}
}

// RestoreCheckpoint replaces the pane's interactive checkpoint state with c (zero value =
// nothing pending). Inline inputs are blurred; the user re-enters them explicitly.
func (p *RightPane) RestoreCheckpoint(c CheckpointState) {
	p.QuestionsActive = c.QuestionsActive
	p.QuestionIdx = c.QuestionIdx
	p.Drafts = c.Drafts
	p.Assumptions = c.Assumptions
	p.AssumptionIdx = c.AssumptionIdx
	p.InAssumptions = c.InAssumptions
	p.EditingNote = false
	p.pendingSubmitWarn = ""
	p.SpecApprovalActive = c.SpecApprovalActive
	p.RevisingSpec = c.RevisingSpec
	p.LegacyOversize = c.LegacyOversize
	p.OversizeWarned = c.OversizeWarned
	p.RevisionInput.SetValue(c.Revision)
	if c.RevisingSpec {
		p.RevisionInput.Focus()
	} else {
		p.RevisionInput.Blur()
	}
	p.DeliveryApprovalActive = c.DeliveryApprovalActive
	p.DeliveryIdx = c.DeliveryIdx
	p.questionsKey = ""
	p.RefreshViewport()
}

// SetSize resizes the pane and its viewport.
func (p *RightPane) SetSize(width, height int) {
	p.Width = width
	p.Height = height
	innerW := maxInt(20, width-4)
	vpH := maxInt(4, height-5)
	p.Viewport.Width = viewportContentWidth(width)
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

// LiveLog is one run's buffer of live log entries plus its incremental rendering. Every
// active run owns one so concurrent runs never mix their streams (M10).
type LiveLog struct {
	RunID        string
	Entries      []string
	streamPrefix string
	streamOpen   bool
	render       logRenderCache
}

// NewLiveLog returns an empty buffer bound to runID.
func NewLiveLog(runID string) *LiveLog { return &LiveLog{RunID: runID} }

// Append appends a complete log line (closing any open stream line).
func (l *LiveLog) Append(line string) {
	l.streamOpen = false
	l.streamPrefix = ""
	l.Entries = append(l.Entries, line)
	l.prune()
}

// AppendStream appends incremental text deltas without starting a new line per token. An
// open stream line is capped at maxStreamLineBytes: further text continues on a new line
// with the same prefix, so a token storm never makes one line (and its re-wrap) unbounded.
func (l *LiveLog) AppendStream(prefix, delta string) {
	if delta == "" {
		return
	}
	delta = strings.ReplaceAll(delta, "\r\n", "\n")
	parts := strings.Split(delta, "\n")
	for i, part := range parts {
		if i > 0 {
			l.streamOpen = false
		}
		if part == "" {
			continue
		}
		last := len(l.Entries) - 1
		if l.streamOpen && l.streamPrefix == prefix && last >= 0 && len(l.Entries[last])+len(part) <= maxStreamLineBytes {
			l.Entries[last] += part
			l.render.invalidateFrom(last)
		} else {
			l.Entries = append(l.Entries, prefix+part)
			l.streamPrefix = prefix
			l.streamOpen = true
		}
	}
	if strings.HasSuffix(delta, "\n") {
		l.streamOpen = false
	}
	l.prune()
}

// prune keeps only the newest maxLiveLogs entries, copying them down in place so the backing
// array never grows unbounded; the render cache is pruned in lockstep.
func (l *LiveLog) prune() {
	excess := len(l.Entries) - maxLiveLogs
	if excess <= 0 {
		return
	}
	n := copy(l.Entries, l.Entries[excess:])
	clear(l.Entries[n:])
	l.Entries = l.Entries[:n]
	l.render.dropFront(excess)
}

// LiveLogs returns the entries of the bound live-log buffer.
func (p *RightPane) LiveLogs() []string { return p.live.Entries }

// Live returns the bound live-log buffer.
func (p *RightPane) Live() *LiveLog { return p.live }

// BindLive shows l in the Logs tab (nil = an empty, run-less buffer).
func (p *RightPane) BindLive(l *LiveLog) {
	if l == nil {
		l = NewLiveLog("")
	}
	if l == p.live {
		return
	}
	p.live = l
	p.logsDirty, p.logsStick = false, false
	if p.ActiveTab == TabLogs {
		p.RefreshViewport()
		p.Viewport.GotoBottom()
	}
}

// ResetLiveLogs binds a fresh, empty buffer for runID.
func (p *RightPane) ResetLiveLogs(runID string) { p.BindLive(NewLiveLog(runID)) }

// AppendLog appends a live log line to the bound buffer and auto-scrolls when viewing TabLogs.
func (p *RightPane) AppendLog(line string) { p.AppendLogTo(p.live, line) }

// AppendStreamText appends stream deltas to the bound buffer (see LiveLog.AppendStream).
func (p *RightPane) AppendStreamText(prefix, delta string) { p.AppendStreamTo(p.live, prefix, delta) }

// AppendLogTo appends line to l, refreshing the Logs tab only when l is the bound buffer.
func (p *RightPane) AppendLogTo(l *LiveLog, line string) {
	if l == nil {
		return
	}
	l.Append(line)
	if l == p.live {
		p.refreshLogsTab()
	}
}

// AppendStreamTo appends stream deltas to l, refreshing the Logs tab only when bound.
func (p *RightPane) AppendStreamTo(l *LiveLog, prefix, delta string) {
	if l == nil || delta == "" {
		return
	}
	l.AppendStream(prefix, delta)
	if l == p.live {
		p.refreshLogsTab()
	}
}

func (p *RightPane) refreshLogsTab() {
	if p.ActiveTab != TabLogs {
		return
	}
	if !p.logsDirty {
		p.logsStick = p.Viewport.AtBottom()
	}
	p.logsDirty = true
}

// FlushLogs applies a deferred Logs refresh (called by View; safe to call any time).
func (p *RightPane) FlushLogs() {
	if !p.logsDirty {
		return
	}
	stick := p.logsStick
	p.RefreshViewport()
	if stick {
		p.Viewport.GotoBottom()
	}
}

// InitQuestionsForm initializes interactive drafts and batch assumption toggles from a QuestionsReport.
func (p *RightPane) InitQuestionsForm(qr *contracts.QuestionsReport) {
	p.Drafts = nil
	p.Assumptions = nil
	p.QuestionIdx = 0
	p.AssumptionIdx = 0
	p.InAssumptions = false
	p.EditingNote = false
	p.pendingSubmitWarn = ""
	if qr == nil || (len(qr.Questions) == 0 && len(qr.Assumptions) == 0) {
		p.QuestionsActive = false
		return
	}
	p.QuestionsActive = true
	for _, a := range qr.Assumptions {
		p.Assumptions = append(p.Assumptions, AssumptionDraft{
			Assumption: a,
			Confirmed:  true,
		})
	}
	for _, q := range qr.Questions {
		ti := textinput.New()
		styleInputOnBG(&ti)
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
	if len(p.Drafts) == 0 && len(p.Assumptions) > 0 {
		p.InAssumptions = true
	} else if len(p.Drafts) > 0 && p.Drafts[0].Question.Type == "free_text" {
		p.EditingNote = true
		p.Drafts[0].CustomInput.Focus()
	}
}

// BuildAnswersReport constructs a validated Contract B AnswersReport from current drafts and assumption toggles.
func (p *RightPane) BuildAnswersReport(runID string) *contracts.AnswersReport {
	rep := &contracts.AnswersReport{
		SchemaVersion: 1,
		RunID:         runID,
		AnsweredAt:    time.Now().UTC().Format(time.RFC3339),
		Answers:       make([]contracts.Answer, 0, len(p.Drafts)),
	}
	for _, ad := range p.Assumptions {
		rep.AssumptionDecisions = append(rep.AssumptionDecisions, contracts.AssumptionDecision{
			AssumptionID: ad.Assumption.ID,
			Text:         ad.Assumption.Text,
			Confirmed:    ad.Confirmed,
		})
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
	key := msg.String()
	// 1. Revision feedback input mode
	if p.RevisingSpec {
		return p.handleRevisionInput(msg)
	}
	// 2. Questions & batch assumptions interactive form
	if p.ActiveTab == TabQuestions && p.QuestionsActive && (len(p.Drafts) > 0 || len(p.Assumptions) > 0) {
		if p.EditingNote {
			return p.handleNoteInput(msg)
		}
		if p.InAssumptions && len(p.Assumptions) > 0 {
			if handled, cmd, action := p.handleAssumptionsKey(key); handled {
				return handled, cmd, action
			}
		} else if len(p.Drafts) > 0 {
			if handled, cmd, action := p.handleQuestionsKey(key); handled {
				return handled, cmd, action
			}
		}
	}
	// 3. Spec approval actions
	if p.ActiveTab == TabSpec && p.SpecApprovalActive {
		switch key {
		case "A":
			if p.LegacyOversize != "" {
				return true, nil, "spec_approve_oversize"
			}
			return true, nil, "spec_approve"
		case "a":
			if p.LegacyOversize != "" {
				if !p.OversizeWarned {
					p.OversizeWarned = true
					return true, nil, ""
				}
				return true, nil, "spec_approve_oversize"
			}
			return true, nil, "spec_approve"
		case "r":
			p.OversizeWarned = false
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
		switch key {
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
	if key == "r" && p.CanResume && !p.QuestionsActive && !p.SpecApprovalActive && !p.DeliveryApprovalActive {
		return true, nil, "resume"
	}
	// 5. Default viewport scrolling (vertical + horizontal)
	return p.handleScrollKey(key)
}

func (p *RightPane) handleRevisionInput(msg tea.KeyMsg) (bool, tea.Cmd, string) {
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

// handleNoteInput routes keys while the free-text note of the current question is focused.
func (p *RightPane) handleNoteInput(msg tea.KeyMsg) (bool, tea.Cmd, string) {
	d := &p.Drafts[p.QuestionIdx]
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

// handleQuestionsKey handles navigation and option selection of the questions form.
func (p *RightPane) handleQuestionsKey(key string) (bool, tea.Cmd, string) {
	d := &p.Drafts[p.QuestionIdx]
	switch key {
	case "ctrl+s":
		return p.trySubmitAnswers()
	case "tab", "right", "l":
		p.pendingSubmitWarn = ""
		p.moveQuestion(1)
	case "shift+tab", "left", "h":
		p.pendingSubmitWarn = ""
		p.moveQuestion(-1)
	case "up", "k":
		p.pendingSubmitWarn = ""
		if len(d.Question.Options) > 0 {
			d.OptionCursor = Clamp(d.OptionCursor-1, 0, len(d.Question.Options)-1)
		}
	case "down", "j":
		p.pendingSubmitWarn = ""
		if len(d.Question.Options) > 0 {
			d.OptionCursor = Clamp(d.OptionCursor+1, 0, len(d.Question.Options)-1)
		}
	case "pgup", "ctrl+u":
		p.Viewport.HalfPageUp()
	case "pgdown", "ctrl+d":
		p.Viewport.HalfPageDown()
	case " ":
		p.pendingSubmitWarn = ""
		if d.Question.Type == "free_text" {
			p.startNote(d)
			return true, nil, ""
		}
		if len(d.Question.Options) > 0 {
			selectOption(d, true)
			d.Confirmed = true
		}
	case "enter":
		p.pendingSubmitWarn = ""
		if d.Question.Type == "free_text" {
			p.startNote(d)
			return true, nil, ""
		}
		if len(d.Question.Options) > 0 {
			selectOption(d, false)
		}
		d.Confirmed = true
		if p.QuestionIdx < len(p.Drafts)-1 {
			p.moveQuestion(1)
		}
	case "e":
		p.pendingSubmitWarn = ""
		p.startNote(d)
	case "p":
		if len(p.Assumptions) > 0 {
			p.pendingSubmitWarn = ""
			p.InAssumptions = true
		}
	default:
		return false, nil, ""
	}
	return true, nil, ""
}

// handleAssumptionsKey handles batch assumption toggling (Space) and navigation in TabQuestions.
func (p *RightPane) handleAssumptionsKey(key string) (bool, tea.Cmd, string) {
	switch key {
	case "ctrl+s":
		return p.trySubmitAnswers()
	case "up", "k":
		p.pendingSubmitWarn = ""
		p.AssumptionIdx = Clamp(p.AssumptionIdx-1, 0, len(p.Assumptions)-1)
	case "down", "j":
		p.pendingSubmitWarn = ""
		p.AssumptionIdx = Clamp(p.AssumptionIdx+1, 0, len(p.Assumptions)-1)
	case " ":
		p.pendingSubmitWarn = ""
		if p.AssumptionIdx >= 0 && p.AssumptionIdx < len(p.Assumptions) {
			p.Assumptions[p.AssumptionIdx].Confirmed = !p.Assumptions[p.AssumptionIdx].Confirmed
		}
	case "enter":
		p.pendingSubmitWarn = ""
		if p.AssumptionIdx < len(p.Assumptions)-1 {
			p.AssumptionIdx++
		}
	case "tab", "right", "l":
		p.pendingSubmitWarn = ""
		if len(p.Drafts) > 0 {
			p.InAssumptions = false
			p.QuestionIdx = 0
			p.focusCurrentQuestionIfText()
		}
	case "shift+tab", "left", "h":
		p.pendingSubmitWarn = ""
		if len(p.Drafts) > 0 {
			p.InAssumptions = false
			p.QuestionIdx = len(p.Drafts) - 1
			p.focusCurrentQuestionIfText()
		}
	case "p":
		if len(p.Drafts) > 0 {
			p.pendingSubmitWarn = ""
			p.InAssumptions = false
			p.focusCurrentQuestionIfText()
		}
	case "pgup", "ctrl+u":
		p.Viewport.HalfPageUp()
	case "pgdown", "ctrl+d":
		p.Viewport.HalfPageDown()
	default:
		return false, nil, ""
	}
	return true, nil, ""
}

func (p *RightPane) startNote(d *QuestionDraft) {
	p.EditingNote = true
	d.CustomInput.Focus()
}

// selectOption applies the cursor option: single_choice always selects it exclusively;
// multi_choice toggles it (space) or, on enter, selects it only when nothing is selected yet.
func selectOption(d *QuestionDraft, toggle bool) {
	if d.Question.Type == "single_choice" {
		clear(d.SelectedOptions)
		d.SelectedOptions[d.OptionCursor] = true
		return
	}
	if toggle {
		d.SelectedOptions[d.OptionCursor] = !d.SelectedOptions[d.OptionCursor]
	} else if len(d.SelectedOptions) == 0 {
		d.SelectedOptions[d.OptionCursor] = true
	}
}

func (p *RightPane) handleScrollKey(key string) (bool, tea.Cmd, string) {
	switch key {
	case "up", "k":
		p.Viewport.ScrollUp(1)
	case "down", "j":
		p.Viewport.ScrollDown(1)
	case "left", "h":
		before := p.Viewport.View()
		p.Viewport.ScrollLeft(4)
		if key == "h" && p.Viewport.View() == before {
			return false, nil, ""
		}
	case "right", "l":
		p.Viewport.ScrollRight(4)
	case "pgup", "ctrl+u":
		p.Viewport.HalfPageUp()
	case "pgdown", "ctrl+d":
		p.Viewport.HalfPageDown()
	case "g":
		p.Viewport.GotoTop()
	case "G":
		p.Viewport.GotoBottom()
	default:
		return false, nil, ""
	}
	return true, nil, ""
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
		if len(p.Assumptions) > 0 {
			p.InAssumptions = true
		}
		return
	}
	next := p.QuestionIdx + delta
	if len(p.Assumptions) > 0 {
		if next >= len(p.Drafts) {
			p.InAssumptions = true
			p.Viewport.GotoTop()
			return
		}
		if next < 0 {
			p.InAssumptions = true
			p.Viewport.GotoTop()
			return
		}
	}
	p.InAssumptions = false
	p.QuestionIdx = (next + len(p.Drafts)) % len(p.Drafts)
	p.Viewport.GotoTop()
	p.focusCurrentQuestionIfText()
}

func (p *RightPane) focusCurrentQuestionIfText() {
	if !p.InAssumptions && p.QuestionIdx >= 0 && p.QuestionIdx < len(p.Drafts) && p.Drafts[p.QuestionIdx].Question.Type == "free_text" {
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

// TabAtX maps an X offset relative to the first tab cell (pane x + 2, inside "╭─") to a RightTab.
func (p *RightPane) TabAtX(theme Theme, relX int) (RightTab, bool) {
	if relX < 0 {
		return TabSummary, false
	}
	x := 0
	for i, seg := range p.tabSegments(p.lastFocused) {
		w := lipgloss.Width(seg)
		if relX >= x && relX < x+w {
			return RightTab(i), true
		}
		x += w + 1 // "─" separator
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

// tabSegments renders each tab as embedded in the pane's top border: the active tab is a solid chip,
// inactive tabs are muted labels; tabs awaiting a human checkpoint carry a ● marker.
func (p *RightPane) tabSegments(focused bool) []string {
	key := tabSegmentsKey{
		width: p.Width, focused: focused, valid: true, tab: p.ActiveTab,
		alerts: [3]bool{p.tabHasAlert(TabQuestions), p.tabHasAlert(TabSpec), p.tabHasAlert(TabDiffPR)},
	}
	if key == p.tabsKey {
		return p.tabsCache
	}
	segs := p.computeTabSegments(focused)
	p.tabsKey, p.tabsCache = key, segs
	return segs
}

func (p *RightPane) computeTabSegments(focused bool) []string {
	segs := p.buildTabSegments(rightTabLabels, focused)
	total := len(segs) - 1 // "─" separators
	for _, sg := range segs {
		total += lipgloss.Width(sg)
	}
	if p.Width > 0 && total+3 > p.Width { // "╭─" + "╮"
		segs = p.buildTabSegments(rightTabShortLabels, focused)
	}
	return segs
}

func (p *RightPane) buildTabSegments(labels []string, focused bool) []string {
	activeBG := ColorSubtext
	if focused {
		activeBG = ColorAccent
	}
	segs := make([]string, len(labels))
	for i, lbl := range labels {
		alert := p.tabHasAlert(RightTab(i))
		if RightTab(i) == p.ActiveTab {
			t := " " + lbl + " "
			if alert {
				t = " " + lbl + " ● "
			}
			segs[i] = StyleOnBG(ColorDarkText, activeBG, true).Render(t)
			continue
		}
		seg := StyleOnBG(ColorMuted, ColorBG, false).Render(" " + lbl)
		if alert {
			seg += StyleOnBG(ColorWarn, ColorBG, true).Render(" ●")
		}
		segs[i] = seg + StyleOnBG(ColorBG, ColorBG, false).Render(" ")
	}
	return segs
}

// RefreshViewport rebuilds the content for scrollable tabs (Summary, Questions read-only, Spec, Logs, Diff&PR).
func (p *RightPane) RefreshViewport() {
	wrapW := maxInt(20, p.Viewport.Width)
	p.lastWrapWidth = p.Viewport.Width
	p.questionsKey = "" // the viewport content is being replaced: re-render the form next View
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
		p.logsDirty, p.logsStick = false, false
		p.Viewport.SetContent(p.renderLogsContent(wrapW))
	case TabDiffPR:
		p.Viewport.SetContent(p.renderDiffPRContent(wrapW))
	}
}

// statusSpec describes the contextual status/checkpoint row pinned to the bottom of the detail pane.
type statusSpec struct {
	text   string
	fg, bg lipgloss.Color
	hints  [][2]string
	input  string // optional inline input row (spec revision feedback)
}

func (p *RightPane) currentStatus() *statusSpec {
	warn := func(text string, hints ...[2]string) *statusSpec {
		return &statusSpec{text: text, fg: ColorWarn, bg: ColorWarnSoft, hints: hints}
	}
	switch {
	case p.ActivityBannerText != "":
		return &statusSpec{text: p.ActivityBannerText, fg: ColorInfo, bg: ColorInfoSoft, hints: [][2]string{{"Ctrl+C", "cancelar"}}}
	case p.ActiveTab == TabQuestions && p.QuestionsActive && (len(p.Drafts) > 0 || len(p.Assumptions) > 0):
		if p.InAssumptions {
			hints := [][2]string{{"↑/↓", "Premissa"}, {"Space", "Alternar Falsa/OK"}, {"←/→", "Perguntas"}, {"Ctrl+S", "Enviar"}}
			if p.pendingSubmitWarn != "" {
				return &statusSpec{text: "⚠ " + p.pendingSubmitWarn, fg: ColorErr, bg: ColorErrSoft, hints: hints}
			}
			return warn(fmt.Sprintf("▸ PREMISSAS EM LOTE (%d) — Space rejeita como premissa falsa", len(p.Assumptions)), hints...)
		}
		enterLabel := "Confirmar e Próxima"
		if p.QuestionIdx >= len(p.Drafts)-1 {
			enterLabel = "Confirmar"
		}
		hints := [][2]string{{"↑/↓", "Opção"}, {"Space", "Marcar"}, {"Enter", enterLabel}, {"←/→", "Navegar"}, {"e", "Nota"}, {"Ctrl+S", "Enviar Todas"}}
		switch {
		case p.pendingSubmitWarn != "":
			return &statusSpec{text: "⚠ " + p.pendingSubmitWarn, fg: ColorErr, bg: ColorErrSoft, hints: hints}
		case p.confirmedCount() == len(p.Drafts):
			return &statusSpec{text: fmt.Sprintf("✓ %d/%d PERGUNTAS CONFIRMADAS — Ctrl+S envia e gera a Spec", len(p.Drafts), len(p.Drafts)), fg: ColorOK, bg: ColorOKSoft, hints: hints}
		default:
			return warn(fmt.Sprintf("▸ PERGUNTA %d/%d — Enter confirma e avança", p.QuestionIdx+1, len(p.Drafts)), hints...)
		}
	case p.ActiveTab == TabSpec && p.SpecApprovalActive && p.RevisingSpec:
		st := warn("▸ REVISÃO DA SPEC — descreva os ajustes", [2]string{"Enter", "Enviar"}, [2]string{"Esc", "Cancelar"})
		st.input = PaintBG(p.RevisionInput.View(), ColorBG)
		return st
	case p.ActiveTab == TabSpec && p.SpecApprovalActive && p.LegacyOversize != "":
		if p.OversizeWarned {
			return &statusSpec{
				text:  "⚠ EXCEDENTE LEGADO (" + p.LegacyOversize + ") — confirme aprovação explícita",
				fg:    ColorErr,
				bg:    ColorErrSoft,
				hints: [][2]string{{"a/A", "Confirmar Excedente"}, {"r", "Dividir em etapas"}, {"x", "Cancelar"}},
			}
		}
		return warn("⚠ SPEC EXCEDE FATIA LEGADO ("+p.LegacyOversize+")", [2]string{"r", "Dividir em etapas"}, [2]string{"A", "Aprovar Excedente"}, [2]string{"x", "Cancelar"})
	case p.ActiveTab == TabSpec && p.SpecApprovalActive:
		return warn("▸ SPEC AGUARDANDO APROVAÇÃO", [2]string{"a", "Aprovar Spec"}, [2]string{"r", "Revisar com feedback"}, [2]string{"x", "Cancelar run"})
	case p.ActiveTab == TabDiffPR && p.DeliveryApprovalActive:
		return warn("▸ ENTREGA PRONTA — escolha a estratégia", [2]string{"↑/↓", "Estratégia"}, [2]string{"Enter", "Executar Delivery (0 tokens)"})
	case p.QuestionsActive:
		return warn("▸ AÇÃO NECESSÁRIA — perguntas pendentes na aba Perguntas ●")
	case p.SpecApprovalActive:
		return warn("▸ AÇÃO NECESSÁRIA — Spec pronta para aprovação na aba Spec ●")
	case p.DeliveryApprovalActive:
		return warn("▸ AÇÃO NECESSÁRIA — escolha a entrega na aba Diff & PR ●")
	case p.CanResume && p.ActiveTab == TabSummary && p.Artifacts.Meta != nil:
		return warn(fmt.Sprintf("↻ Demanda em %s", p.Artifacts.Meta.State), [2]string{"r", "Retomar Demanda"})
	}
	return nil
}

// renderStatusZone renders the bottom status rows (inner-width) for the current checkpoint/activity.
func (p *RightPane) renderStatusZone(theme Theme, innerW int) []string {
	st := p.currentStatus()
	if st == nil {
		return nil
	}
	gap := StyleOnBG(st.bg, st.bg, false).Render("  ")
	parts := make([]string, len(st.hints))
	for i, h := range st.hints {
		parts[i] = theme.FormatKeyHintOn(h[0], h[1], st.bg)
	}
	text := StyleOnBG(st.fg, st.bg, true).Render(Truncate(st.text, maxInt(8, innerW-2)))
	hints := strings.Join(parts, gap)

	var rows []string
	if hints != "" && lipgloss.Width(text)+lipgloss.Width(hints)+4 <= innerW {
		rows = append(rows, BoxRowLR(text, hints, innerW, st.bg))
	} else {
		rows = append(rows, BoxRow(text, innerW, st.bg))
		for len(parts) > 0 && lipgloss.Width(strings.Join(parts, gap)) > innerW-2 {
			parts = parts[:len(parts)-1]
		}
		if len(parts) > 0 {
			rows = append(rows, BoxRow(strings.Join(parts, gap), innerW, st.bg))
		}
	}
	if st.input != "" {
		label := StyleOnBG(ColorSubtext, ColorBG, false).Render("Feedback: ")
		rows = append(rows, BoxRow(label+st.input, innerW, ColorBG))
	}
	return rows
}

// View renders the detail pane (Painéis layout): a rounded box with tabs embedded in the top border,
// the FSM pipeline line, a scrollable viewport and a contextual status row pinned to the bottom.
func (p *RightPane) View(theme Theme, width, height int, focused bool) string {
	p.FlushLogs()
	p.Theme = theme
	p.lastFocused = focused
	p.Width = width
	innerW := maxInt(20, width-2)
	contentW := viewportContentWidth(width)
	border := paneBorder(focused)

	sep := lipgloss.NewStyle().Foreground(border).Background(ColorBG).Render("─")
	titleLeft := strings.Join(p.tabSegments(focused), sep)
	titleRight := ""
	for _, hint := range []string{"[ ] abas · b zoom", "[ ]"} {
		if lbl := BoxLabel(hint, false); lipgloss.Width(titleLeft)+lipgloss.Width(lbl)+5 <= width {
			titleRight = lbl
			break
		}
	}

	rows := []string{BoxRow(p.PipelineLine, innerW, ColorBG), BoxDividerRow, ""}
	bottom := p.renderStatusZone(theme, innerW)

	var deliveryRows []string
	if p.ActiveTab == TabDiffPR && p.DeliveryApprovalActive {
		for _, ln := range strings.Split(p.renderDeliverySelector(theme, contentW), "\n") {
			deliveryRows = append(deliveryRows, BoxRow(ln, innerW, ColorBG))
		}
		deliveryRows = append(deliveryRows, "")
	}

	vpH := maxInt(3, height-2-len(rows)-len(bottom)-len(deliveryRows))
	if p.Viewport.Width != contentW {
		// Normally set by SetSize; only re-wrap when View is called with another width.
		p.Viewport.Width = contentW
		p.RefreshViewport()
	}
	p.Viewport.Height = vpH
	if p.ActiveTab == TabQuestions && p.QuestionsActive {
		if key := p.questionsFingerprint(contentW); key != p.questionsKey {
			p.questionsKey = key
			p.questionsCache = p.renderInteractiveQuestions(theme, contentW)
			p.Viewport.SetContent(p.questionsCache)
		}
	}

	rows = append(rows, deliveryRows...)
	for _, ln := range strings.Split(p.Viewport.View(), "\n") {
		rows = append(rows, BoxRow(ln, innerW, ColorBG))
	}
	for len(rows) < height-2-len(bottom) {
		rows = append(rows, "")
	}
	rows = append(rows, bottom...)
	return RenderBox(width, height, border, titleLeft, titleRight, rows)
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
		return p.renderWelcomeDashboard(wrapW)
	}

	var blocks []string
	cardInnerW := maxInt(14, wrapW-2)

	// 1. Error / Escalation Alert Card
	if strings.TrimSpace(meta.Error) != "" {
		errBody := renderWrappedLinesOnBG("Erro: "+meta.Error, cardInnerW, ColorErr, ColorCardErr, true)
		blocks = append(blocks, t.RenderCard(
			wrapW,
			StyleOnBG(ColorErr, ColorCardErr, true).Render("! ALERTA DA EXECUÇÃO"),
			StyleOnBG(ColorErr, ColorCardErr, false).Render(string(meta.State)),
			errBody,
			true,
		))
	}

	// 2. Contexto da Demanda Card
	bg := ColorCard
	var ctxLines []string
	ctxLines = append(ctxLines, renderWrappedLinesOnBG(meta.Prompt, cardInnerW, ColorText, bg, true))
	ctxLines = append(ctxLines, StyleOnBG(ColorCard, bg, false).Width(cardInnerW).Render(""))

	profile := strings.TrimSpace(meta.Profile)
	if profile == "" {
		profile = store.ProfileStandard
	}
	metaRow1 := StyleOnBG(ColorMuted, bg, false).Render("Estado: ") + t.StateBadge(meta.State) +
		StyleOnBG(ColorMuted, bg, false).Render("   Perfil: ") + StyleOnBG(ColorSubtext, bg, true).Render(profile) +
		StyleOnBG(ColorMuted, bg, false).Render("   Repos: ") + StyleOnBG(ColorAccent, bg, true).Render(formatProjectTags(meta.Projects))
	ctxLines = append(ctxLines, alignOnBG(metaRow1, "", cardInnerW, bg))

	if meta.IsFollowup() {
		fuLine := fmt.Sprintf("Ajuste #%d de: %s", meta.FollowupSeq, meta.ParentRunID)
		ctxLines = append(ctxLines, renderWrappedLinesOnBG(fuLine, cardInnerW, ColorWarn, bg, false))
	}
	agentInfo := fmt.Sprintf("Agente: %s (%s → %s)", meta.Agent, meta.OrchestratorModel, meta.ExecutorModel)
	ctxLines = append(ctxLines, renderWrappedLinesOnBG(agentInfo, cardInnerW, ColorSubtext, bg, false))
	if usageLine := FormatUsageLine(meta.TotalUsage()); usageLine != "" {
		ctxLines = append(ctxLines, renderWrappedLinesOnBG(usageLine, cardInnerW, ColorSubtext, bg, false))
	}
	if imp := p.Artifacts.Impact; imp != nil {
		callers, co, _ := imp.Counts()
		var areas []string
		for _, pr := range imp.Projects {
			areas = append(areas, pr.Areas...)
		}
		impLine := fmt.Sprintf("Impacto: %d ref · %d co-change", callers, co)
		if len(areas) > 0 {
			impLine += " · áreas: " + strings.Join(areas, ", ")
		}
		ctxLines = append(ctxLines, renderWrappedLinesOnBG(impLine, cardInnerW, ColorSubtext, bg, false))
	}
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
	if wrapW >= 80 {
		leftW := (wrapW - 2) / 2
		rightW := wrapW - 2 - leftW
		gap := StyleOnBG(ColorBG, ColorBG, false).Render("  ")
		gateRows := 3
		if p.Artifacts.Gate1 != nil {
			gateRows++
		}
		if p.Artifacts.Review != nil {
			gateRows++
		}
		rows := maxInt(gateRows, 4) // artifacts grid: 4 rows (2 cols) or 8 rows on narrow cards
		if rightW-6 < 43 {
			rows = maxInt(gateRows, 8)
		}
		blocks = append(blocks, joinColumnsOnBG(p.summaryGateCard(leftW, rows), p.summaryArtifactsCard(rightW, rows), leftW, lipgloss.Width(gap)))
	} else {
		blocks = append(blocks, p.summaryGateCard(wrapW, 0), p.summaryArtifactsCard(wrapW, 0))
	}

	// 4. Delivery Card
	if p.Artifacts.Delivery != nil {
		blocks = append(blocks, p.summaryDeliveryCard(wrapW, cardInnerW))
	}

	// 5. Escalated Worktrees Card
	if meta.State == store.StateEscalated && len(p.Artifacts.Worktrees) > 0 {
		blocks = append(blocks, p.summaryWorktreesCard(wrapW, cardInnerW))
	}

	return strings.Join(blocks, "\n\n")
}

// padCardRows pads card body lines up to n rows (keeps side-by-side cards aligned).
func padCardRows(lines []string, n, iw int) []string {
	for len(lines) < n {
		lines = append(lines, StyleOnBG(ColorCard, ColorCard, false).Width(iw).Render(""))
	}
	return lines
}

// gate1Pill / verdictPill are the shared Gate 1 / Blind Critic status renderers used by the
// Summary scorecard and the Diff & PR detail cards.
func (t Theme) gate1Pill(g *contracts.Gate1Report) string {
	if g.Passed {
		return t.PillOK.Render("✓ PASS")
	}
	return t.PillErr.Render("✗ FAIL")
}

func (t Theme) verdictPill(r *contracts.ReviewReport) string {
	if r.Verdict == "approve" {
		return t.PillOK.Render("✓ APPROVE")
	}
	return t.PillErr.Render("✗ " + strings.ToUpper(r.Verdict))
}

func (t Theme) severityPill(severity string) string {
	label := strings.ToUpper(severity)
	switch severity {
	case "blocker", "major":
		return t.PillErr.Render(label)
	case "minor":
		return t.PillWarn.Render(label)
	default:
		return t.PillMuted.Render(label)
	}
}

// summaryGateCard is the compact Dual Gate scorecard of the Summary tab.
func (p *RightPane) summaryGateCard(w, minRows int) string {
	t := p.Theme
	bg := ColorCard
	iw := maxInt(12, w-2)
	var gLines []string

	if g := p.Artifacts.Gate1; g != nil {
		gLines = append(gLines, alignOnBG(
			StyleOnBG(ColorText, bg, false).Render(fmt.Sprintf("Gate 1 (pass %d)", g.Pass)),
			t.gate1Pill(g), iw, bg,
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

	gLines = append(gLines, StyleOnBG(ColorCard, bg, false).Width(iw).Render(""))

	if r := p.Artifacts.Review; r != nil {
		gLines = append(gLines, alignOnBG(
			StyleOnBG(ColorText, bg, false).Render(fmt.Sprintf("Blind Critic (pass %d)", r.Pass)),
			t.verdictPill(r), iw, bg,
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

	gLines = padCardRows(gLines, minRows, iw)
	return t.RenderCard(w, StyleOnBG(ColorAccent, bg, true).Render("DUAL GATE VERIFICATION"), "", strings.Join(gLines, "\n"), false)
}

// summaryArtifactsCard lists which run artifacts exist (2 columns when wide enough).
func (p *RightPane) summaryArtifactsCard(w, minRows int) string {
	bg := ColorCard
	iw := maxInt(12, w-2)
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
	fmtEntry := func(name string, ready bool) string {
		if ready {
			return StyleOnBG(ColorOK, bg, true).Render("✓ ") + StyleOnBG(ColorText, bg, false).Render(name)
		}
		return StyleOnBG(ColorDim, bg, false).Render("○ " + name)
	}
	const colW = 25 // fits "✓ 08-consolidation.json" + gutter
	var rows []string
	for i := 0; i < len(artEntries); i += 2 {
		a, b := artEntries[i], artEntries[i+1]
		if iw < colW+18 {
			rows = append(rows, alignOnBG(fmtEntry(a.name, a.ready), "", iw, bg), alignOnBG(fmtEntry(b.name, b.ready), "", iw, bg))
			continue
		}
		rows = append(rows, alignOnBG(alignOnBG(fmtEntry(a.name, a.ready), "", colW, bg)+fmtEntry(b.name, b.ready), "", iw, bg))
	}
	rows = padCardRows(rows, minRows, iw)
	return p.Theme.RenderCard(w, StyleOnBG(ColorAccent, bg, true).Render("ARTEFATOS VERSIONADOS"), "", strings.Join(rows, "\n"), false)
}

func (p *RightPane) summaryDeliveryCard(wrapW, cardInnerW int) string {
	bg := ColorCard
	var dLines []string
	for _, r := range p.Artifacts.Delivery.Repositories {
		line := fmt.Sprintf("@%s  branch=%s  commits=%d  pushed=%v", r.Project, r.Branch, len(r.Commits), r.Pushed)
		if r.PRURL != "" {
			line += "  pr=" + r.PRURL
		}
		dLines = append(dLines, renderWrappedLinesOnBG(line, cardInnerW, ColorText, bg, false))
	}
	return p.Theme.RenderCard(
		wrapW,
		StyleOnBG(ColorOK, bg, true).Render("✓ DELIVERY DETERMINÍSTICO"),
		StyleOnBG(ColorMuted, bg, false).Render(p.Artifacts.Delivery.Strategy),
		strings.Join(dLines, "\n"),
		false,
	)
}

// summaryWorktreesCard lists preserved worktrees of an escalated run (sorted by project).
func (p *RightPane) summaryWorktreesCard(wrapW, cardInnerW int) string {
	projects := make([]string, 0, len(p.Artifacts.Worktrees))
	for proj := range p.Artifacts.Worktrees {
		projects = append(projects, proj)
	}
	sort.Strings(projects)
	var wLines []string
	for _, proj := range projects {
		wLines = append(wLines, renderWrappedLinesOnBG(fmt.Sprintf("@%s: %s", proj, p.Artifacts.Worktrees[proj]), cardInnerW, ColorText, ColorCardErr, false))
	}
	return p.Theme.RenderCard(
		wrapW,
		StyleOnBG(ColorErr, ColorCardErr, true).Render("WORKTREES PRESERVADOS"),
		"",
		strings.Join(wLines, "\n"),
		true,
	)
}

func (p *RightPane) renderInteractiveQuestions(theme Theme, width int) string {
	if len(p.Drafts) == 0 && len(p.Assumptions) == 0 {
		return StyleOnBG(ColorMuted, ColorBG, false).Render("Nenhuma pergunta pendente.")
	}
	bg := ColorCard
	cardInnerW := maxInt(16, width-2)

	// Stepper pills across questions + optional batch assumptions pill
	steps := make([]string, 0, len(p.Drafts)+1)
	for i, dr := range p.Drafts {
		id := dr.Question.ID
		if id == "" {
			id = fmt.Sprintf("Q%d", i+1)
		}
		switch {
		case !p.InAssumptions && i == p.QuestionIdx:
			steps = append(steps, theme.StepperCurrent.Render("▸ "+id))
		case dr.Confirmed:
			steps = append(steps, theme.StepperDone.Render("✓ "+id))
		default:
			steps = append(steps, theme.StepperPending.Render("○ "+id))
		}
	}
	if len(p.Assumptions) > 0 {
		lbl := fmt.Sprintf("Premissas (%d)", len(p.Assumptions))
		if p.InAssumptions {
			steps = append(steps, theme.StepperCurrent.Render("▸ "+lbl))
		} else {
			steps = append(steps, theme.StepperDone.Render("✓ "+lbl))
		}
	}
	stepperBar := alignOnBG(
		strings.Join(steps, StyleOnBG(ColorBG, ColorBG, false).Render("  ")),
		StyleOnBG(ColorMuted, ColorBG, false).Render(fmt.Sprintf("%d/%d confirmadas · Contrato B", p.confirmedCount(), len(p.Drafts))),
		width, ColorBG,
	)

	var blocks []string
	blocks = append(blocks, stepperBar)

	if !p.InAssumptions && len(p.Drafts) > 0 {
		d := p.Drafts[p.QuestionIdx]
		var bodyLines []string
		bodyLines = append(bodyLines, renderWrappedLinesOnBG(d.Question.Question, cardInnerW, ColorText, bg, true))
		bodyLines = append(bodyLines, renderWrappedLinesOnBG("Por que importa: "+d.Question.WhyItMatters, cardInnerW, ColorMuted, bg, false))
		bodyLines = append(bodyLines, StyleOnBG(bg, bg, false).Width(cardInnerW).Render(""))

		if d.Question.Type == "free_text" {
			bodyLines = append(bodyLines, StyleOnBG(ColorSubtext, bg, true).Render("Resposta:"))
			bodyLines = append(bodyLines, PaintBG("  "+d.CustomInput.View(), ColorCard))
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
			bodyLines = append(bodyLines, PaintBG("  "+d.CustomInput.View(), ColorCard))
		}

		qHeaderLeft := theme.PillWarn.Render(d.Question.ID) +
			StyleOnBG(ColorAccent, bg, true).Render("  @"+d.Question.Project) +
			StyleOnBG(ColorMuted, bg, false).Render(" · "+d.Question.Type)
		qHeaderRight := StyleOnBG(ColorMuted, bg, false).Render(fmt.Sprintf("Pergunta %d/%d", p.QuestionIdx+1, len(p.Drafts)))
		blocks = append(blocks, theme.RenderCard(width, qHeaderLeft, qHeaderRight, strings.Join(bodyLines, "\n"), false))
	}

	if len(p.Assumptions) > 0 {
		blocks = append(blocks, p.renderBatchAssumptionsCard(theme, width, p.InAssumptions))
	}
	return strings.Join(blocks, "\n\n")
}

func (p *RightPane) renderBatchAssumptionsCard(theme Theme, width int, active bool) string {
	bg := ColorCard
	cardInnerW := maxInt(16, width-2)
	var rows []string
	if active {
		rows = append(rows, renderWrappedLinesOnBG("Space alterna: [✓] Confirmada vs [✗] Premissa falsa (enviada à Spec como premissa falsa).", cardInnerW, ColorMuted, bg, false))
		rows = append(rows, StyleOnBG(bg, bg, false).Width(cardInnerW).Render(""))
	} else {
		rows = append(rows, renderWrappedLinesOnBG("Pressione [p] ou [Tab] para revisar premissas em lote ([Space] marca premissa falsa).", cardInnerW, ColorMuted, bg, false))
	}

	rejected := 0
	for idx, ad := range p.Assumptions {
		if !ad.Confirmed {
			rejected++
		}
		isCursor := active && idx == p.AssumptionIdx
		rowBG := bg
		if isCursor {
			rowBG = ColorAccentSoft
		}
		bar := StyleOnBG(ColorDim, rowBG, false).Render(" ")
		if isCursor {
			bar = StyleOnBG(ColorAccent, rowBG, true).Render("▎")
		}
		mark := "[✓]"
		markFG := ColorOK
		suffix := ""
		if !ad.Confirmed {
			mark = "[✗]"
			markFG = ColorErr
			suffix = " (PREMISSA FALSA)"
		}
		label := fmt.Sprintf("[%s · %s] %s%s", ad.Assumption.ID, ad.Assumption.Confidence, ad.Assumption.Text, suffix)
		prefix := bar + StyleOnBG(markFG, rowBG, true).Render(" "+mark+" ")
		wrapped := WrapText(label, maxInt(12, cardInnerW-7))
		for li, ln := range strings.Split(wrapped, "\n") {
			if li == 0 {
				rows = append(rows, alignOnBG(prefix+StyleOnBG(ColorText, rowBG, isCursor || !ad.Confirmed).Render(ln), "", cardInnerW, rowBG))
			} else {
				rows = append(rows, alignOnBG(StyleOnBG(ColorText, rowBG, isCursor || !ad.Confirmed).Render("      "+ln), "", cardInnerW, rowBG))
			}
		}
		if active && strings.TrimSpace(ad.Assumption.Evidence) != "" {
			rows = append(rows, renderWrappedLinesOnBG("      evidência: "+ad.Assumption.Evidence, cardInnerW, ColorMuted, rowBG, false))
		}
	}
	rightLbl := fmt.Sprintf("%d confirmadas", len(p.Assumptions)-rejected)
	if rejected > 0 {
		rightLbl = fmt.Sprintf("%d falsas · %d confirmadas", rejected, len(p.Assumptions)-rejected)
	}
	return theme.RenderCard(
		width,
		StyleOnBG(ColorAccent, bg, true).Render("PREMISSAS EM LOTE"),
		StyleOnBG(ColorMuted, bg, false).Render(rightLbl),
		strings.Join(rows, "\n"),
		rejected > 0,
	)
}

func (p *RightPane) renderReadOnlyQuestions(wrapW int) string {
	t := p.Theme
	if p.Artifacts.Questions == nil {
		empty := renderWrappedLinesOnBG("Nenhuma pergunta gerada para esta demanda ainda.", maxInt(16, wrapW-2), ColorMuted, ColorCard, false)
		return t.RenderCard(wrapW, StyleOnBG(ColorAccent, ColorCard, true).Render("PERGUNTAS DE CLARIFICAÇÃO"), "", empty, false)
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

	bg := ColorCard
	cardInnerW := maxInt(16, wrapW-2)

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

	if len(qr.Assumptions) > 0 {
		decMap := make(map[string]bool)
		if p.Artifacts.Answers != nil {
			for _, d := range p.Artifacts.Answers.AssumptionDecisions {
				decMap[d.AssumptionID] = d.Confirmed
			}
		}
		var aLines []string
		for _, a := range qr.Assumptions {
			confirmed, ok := decMap[a.ID]
			if ok && !confirmed {
				aLines = append(aLines, renderWrappedLinesOnBG(fmt.Sprintf("✗ [%s · %s] %s (PREMISSA FALSA)", a.ID, a.Confidence, a.Text), cardInnerW, ColorErr, bg, true))
			} else {
				aLines = append(aLines, renderWrappedLinesOnBG(fmt.Sprintf("✓ [%s · %s] %s", a.ID, a.Confidence, a.Text), cardInnerW, ColorText, bg, false))
			}
		}
		blocks = append(blocks, t.RenderCard(wrapW, StyleOnBG(ColorAccent, bg, true).Render("PREMISSAS DA DISCOVERY"), "", strings.Join(aLines, "\n"), false))
	}

	return strings.Join(blocks, "\n\n")
}

func (p *RightPane) renderSpecContent(wrapW int) string {
	t := p.Theme
	md := strings.TrimSpace(p.Artifacts.SpecMD)
	if md == "" {
		empty := renderWrappedLinesOnBG("Spec (05-spec.md) ainda não gerada para esta demanda.", maxInt(16, wrapW-2), ColorMuted, ColorCard, false)
		return t.RenderCard(wrapW, StyleOnBG(ColorAccent, ColorCard, true).Render("ESPECIFICAÇÃO CANÔNICA"), "", empty, false)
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
		bg := ColorCard
		cardInnerW := maxInt(16, wrapW-2)
		hLeft := StyleOnBG(ColorAccent, bg, true).Render(sp.Title)
		hRight := t.PillRun.Render(sp.CommitType) + StyleOnBG(bg, bg, false).Render(" ") + t.PillMuted.Render(sp.BranchSlug)
		metaLine := fmt.Sprintf("Ordem de execução: %s", formatProjectTags(sp.ExecutionOrder))
		headerCard := t.RenderCard(wrapW, hLeft, hRight, renderWrappedLinesOnBG(metaLine, cardInnerW, ColorSubtext, bg, false), false)
		return headerCard + "\n" + p.cachedSpecRender
	}
	return p.cachedSpecRender
}

var (
	glamourMu        sync.Mutex
	glamourRenderers = map[int]*glamour.TermRenderer{}
)

// renderMarkdownGlamour renders md with one cached glamour renderer per wrap width.
func renderMarkdownGlamour(md string, width int) (string, error) {
	glamourMu.Lock()
	defer glamourMu.Unlock()
	r, ok := glamourRenderers[width]
	if !ok {
		var err error
		r, err = glamour.NewTermRenderer(
			glamour.WithStandardStyle("dark"),
			glamour.WithWordWrap(width),
		)
		if err != nil {
			return "", err
		}
		glamourRenderers[width] = r
	}
	return r.Render(md)
}

func (p *RightPane) renderLogsContent(wrapW int) string {
	live := p.live
	showLive := len(live.Entries) > 0 && (live.RunID == "" || (p.Artifacts.Meta != nil && p.Artifacts.Meta.RunID == live.RunID))
	runLog := ""
	if !showLive && strings.TrimSpace(p.Artifacts.RunLog) != "" {
		runLog = strings.TrimRight(p.Artifacts.RunLog, "\n")
	}
	execLog := ""
	if strings.TrimSpace(p.Artifacts.ExecutionLog) != "" {
		execLog = p.Artifacts.ExecutionLog
	}
	if !showLive && runLog == "" && execLog == "" {
		empty := renderWrappedLinesOnBG("Nenhum log -p disponível para esta demanda ainda.", maxInt(16, wrapW-2), ColorMuted, ColorCard, false)
		return p.Theme.RenderCard(wrapW, StyleOnBG(ColorAccent, ColorCard, true).Render("STREAM -p"), "", empty, false)
	}

	header := alignOnBG(
		StyleOnBG(ColorOK, ColorBG, true).Render("● ")+StyleOnBG(ColorMuted, ColorBG, false).Render("Stream -p · Process Group isolado"),
		StyleOnBG(ColorMuted, ColorBG, false).Render("[g] topo · [G] fim"),
		wrapW, ColorBG,
	)

	var b strings.Builder
	b.WriteString(header)
	b.WriteByte('\n')
	b.WriteString(StyleOnBG(ColorHairline, ColorBG, false).Render(strings.Repeat("─", wrapW)))

	hasBody := false
	if showLive {
		for _, block := range live.render.liveBlocks(p.Theme, live.Entries, wrapW) {
			b.WriteByte('\n')
			b.WriteString(block)
		}
		hasBody = true
	} else if runLog != "" {
		b.WriteByte('\n')
		b.WriteString(p.logs.static(&p.logs.runLog, p.Theme, runLog, wrapW))
		hasBody = true
	}
	if execLog != "" {
		if hasBody {
			// Same lines the former single-pass rendering produced for "\n\n--- 06-execution.log ---\n".
			b.WriteString("\n\n")
			b.WriteString(formatLogBlock(p.Theme, "--- 06-execution.log ---", wrapW))
		}
		b.WriteByte('\n')
		b.WriteString(p.logs.static(&p.logs.execLog, p.Theme, execLog, wrapW))
	}
	return b.String()
}

func (p *RightPane) renderDeliverySelector(theme Theme, width int) string {
	bg := ColorCard
	innerW := maxInt(16, width-2)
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
	var blocks []string

	if p.Artifacts.Gate1 != nil && p.Artifacts.Review != nil && wrapW >= 80 {
		leftW := (wrapW - 2) / 2
		rightW := wrapW - 2 - leftW
		gap := StyleOnBG(ColorBG, ColorBG, false).Render("  ")
		blocks = append(blocks, joinColumnsOnBG(p.gate1DetailCard(leftW), p.criticDetailCard(rightW), leftW, lipgloss.Width(gap)))
	} else {
		if p.Artifacts.Gate1 != nil {
			blocks = append(blocks, p.gate1DetailCard(wrapW))
		}
		if p.Artifacts.Review != nil {
			blocks = append(blocks, p.criticDetailCard(wrapW))
		}
	}
	if p.Artifacts.Consolidation != nil {
		blocks = append(blocks, p.consolidationCard(wrapW))
	}
	if p.Artifacts.Delivery != nil {
		blocks = append(blocks, p.deliveryDetailCard(wrapW))
	}

	if len(blocks) == 0 {
		empty := renderWrappedLinesOnBG("Aguardando resultados de Gate 1, Blind Critic e Delivery.", maxInt(16, wrapW-2), ColorMuted, ColorCard, false)
		return t.RenderCard(wrapW, StyleOnBG(ColorAccent, ColorCard, true).Render("DUAL GATE & DELIVERY"), "", empty, false)
	}
	return strings.Join(blocks, "\n\n")
}

// gate1DetailCard renders Gate 1 scope violations and every check of the Diff & PR tab.
func (p *RightPane) gate1DetailCard(w int) string {
	t := p.Theme
	bg := ColorCard
	g := p.Artifacts.Gate1
	iw := maxInt(14, w-2)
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
		mark, fg := "✓", ColorOK
		if c.ExitCode != 0 {
			mark, fg = "✗", ColorErr
		}
		lines = append(lines, renderWrappedLinesOnBG(
			fmt.Sprintf("%s @%s `%s` -> exit=%d (%dms)", mark, c.Project, c.Command, c.ExitCode, c.DurationMs),
			iw, fg, bg, false,
		))
	}
	if len(g.Characterization) > 0 {
		lines = append(lines, StyleOnBG(ColorSubtext, bg, true).Width(iw).Render("Characterization Tests:"))
		for _, ch := range g.Characterization {
			mark, fg := "✓", ColorOK
			if !ch.Passed {
				mark, fg = "✗", ColorErr
			}
			msg := fmt.Sprintf("%s @%s `%s` (base=%d, res=%d)", mark, ch.Project, ch.TestPath, ch.BaseExitCode, ch.ResultExitCode)
			if ch.Reason != "" {
				msg += " — " + ch.Reason
			}
			lines = append(lines, renderWrappedLinesOnBG(msg, iw, fg, bg, false))
		}
	}
	if !g.Passed {
		lines = append(lines, StyleOnBG(ColorSubtext, bg, false).Width(iw).Render("[c] copiar comando / saída · abrir arquivo"))
	}
	return t.RenderCard(w, StyleOnBG(ColorAccent, bg, true).Render(fmt.Sprintf("GATE 1 (Pass %d)", g.Pass)), t.gate1Pill(g), strings.Join(lines, "\n"), !g.Passed)
}

// criticDetailCard renders every Blind Critic defect of the Diff & PR tab.
func (p *RightPane) criticDetailCard(w int) string {
	t := p.Theme
	bg := ColorCard
	r := p.Artifacts.Review
	iw := maxInt(14, w-2)
	var lines []string
	if len(r.Defects) == 0 {
		lines = append(lines, StyleOnBG(ColorOK, bg, true).Width(iw).Render("✓ Sem defeitos apontados."))
	}
	for _, d := range r.Defects {
		head := t.severityPill(d.Severity) + StyleOnBG(ColorSubtext, bg, false).Render(fmt.Sprintf(" %s @%s %s", d.ID, d.Project, d.File))
		lines = append(lines, alignOnBG(head, "", iw, bg))
		lines = append(lines, renderWrappedLinesOnBG("  "+d.Issue, iw, ColorText, bg, false))
	}
	return t.RenderCard(w, StyleOnBG(ColorAccent, bg, true).Render(fmt.Sprintf("BLIND CRITIC (Pass %d)", r.Pass)), t.verdictPill(r), strings.Join(lines, "\n"), r.Verdict != "approve")
}

func (p *RightPane) consolidationCard(wrapW int) string {
	t := p.Theme
	c := p.Artifacts.Consolidation
	body := renderWrappedLinesOnBG(
		fmt.Sprintf("Specs As-Built: %d  ·  Atualizações de memória .bitrail/: %d", len(c.AsBuiltSpecs), len(c.MemoryUpdates)),
		maxInt(14, wrapW-2), ColorText, ColorCard, false,
	)
	return t.RenderCard(wrapW, StyleOnBG(ColorAccent, ColorCard, true).Render("CONSOLIDAÇÃO AS-BUILT & .bitrail/"), t.PillOK.Render("✓ OK"), body, false)
}

func (p *RightPane) deliveryDetailCard(wrapW int) string {
	bg := ColorCard
	d := p.Artifacts.Delivery
	iw := maxInt(14, wrapW-2)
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
	return p.Theme.RenderCard(wrapW, StyleOnBG(ColorOK, bg, true).Render("DELIVERY"), StyleOnBG(ColorMuted, bg, false).Render(d.Strategy), strings.Join(lines, "\n"), false)
}

// WelcomeInfo carries workspace data for the Atelier Noir empty-state dashboard.
type WelcomeInfo struct {
	Projects    []ProjectItem
	Agents      []AgentItem
	ActiveAgent string
}

// bitrailLogo is the block-letter wordmark shown on the empty state (1 cell per glyph).
var bitrailLogo = []string{
	"█▀▄ █ ▀█▀ █▀█ ▄▀█ █ █  ",
	"█▄█ █  █  █▀▄ █▀█ █ █▄▄",
}

// renderWelcomeDashboard renders the empty-state onboarding: wordmark, intro, quick-start checklist
// and a workspace summary line, centered on the pane background.
func (p *RightPane) renderWelcomeDashboard(wrapW int) string {
	p.welcomeKey = p.currentWelcomeKey()
	bg := ColorBG
	w := p.Welcome
	space := func(n int) string { return StyleOnBG(bg, bg, false).Render(strings.Repeat(" ", maxInt(0, n))) }
	line := func(s string) string { return alignOnBG(s, "", wrapW, bg) }
	center := func(s string) string { return line(space((wrapW-lipgloss.Width(s))/2) + s) }
	blank := line("")

	out := []string{blank}
	for _, ln := range bitrailLogo {
		out = append(out, center(StyleOnBG(ColorAccent, bg, true).Render(ln)))
	}
	out = append(out, center(StyleOnBG(ColorMuted, bg, false).Render("Blueprint · Implement · Test on Rails")), blank)
	intro := "Orquestra claude · agy · codex em modo headless com fluxo spec-driven e entrega Git/PR em 0 tokens."
	for _, ln := range strings.Split(WrapText(intro, minInt(wrapW-4, 64)), "\n") {
		out = append(out, center(StyleOnBG(ColorSubtext, bg, false).Render(ln)))
	}
	out = append(out, blank)

	var active *AgentItem
	for i := range w.Agents {
		if w.Agents[i].Name == w.ActiveAgent {
			active = &w.Agents[i]
		}
	}

	bw := minInt(wrapW-2, 58)
	indent := space((wrapW - bw) / 2)
	head := StyleOnBG(ColorMuted, bg, true).Render("PRIMEIROS PASSOS")
	head += space(1) + StyleOnBG(ColorHairlineLo, bg, false).Render(strings.Repeat("─", maxInt(0, bw-lipgloss.Width(head)-1)))
	out = append(out, line(indent+head))
	steps := []struct {
		done        bool
		title, keys string
	}{
		{len(w.Projects) > 0, "Registrar um projeto (@)", "2 → a"},
		{active != nil, "Definir o agente ativo", "3 → enter"},
		{false, "Abrir uma Nova Demanda", "n"},
		{false, "Aprovar Perguntas, Spec e Entrega", "[ ]"},
	}
	for i, st := range steps {
		num := StyleOnBG(ColorAccent, bg, true).Render(fmt.Sprintf(" %d ", i+1))
		titleFG := ColorText
		if st.done {
			num = StyleOnBG(ColorOK, bg, true).Render(" ✓ ")
			titleFG = ColorMuted
		}
		left := num + StyleOnBG(titleFG, bg, false).Render(" "+Truncate(st.title, maxInt(8, bw-16)))
		out = append(out, line(indent+alignOnBG(left, Keycap(st.keys), bw, bg)))
	}
	out = append(out, blank)

	summary := fmt.Sprintf("%d projetos · %d agentes", len(w.Projects), len(w.Agents))
	if active != nil {
		summary += fmt.Sprintf(" · ativo: %s (%s/%s)", active.Name, active.Config.Models.Orchestrator, active.Config.Models.Executor)
	}
	out = append(out, center(StyleOnBG(ColorDim, bg, false).Render(Truncate(summary, wrapW))))
	return strings.Join(out, "\n")
}

// joinColumnsOnBG places two blocks side by side, painting the gap and any missing rows on the card
// background (lipgloss.JoinHorizontal pads with unstyled spaces, which leaves background holes).
func joinColumnsOnBG(left, right string, leftW, gapW int) string {
	l, r := strings.Split(left, "\n"), strings.Split(right, "\n")
	n := maxInt(len(l), len(r))
	gap := StyleOnBG(ColorCard, ColorCard, false).Render(strings.Repeat(" ", gapW))
	out := make([]string, n)
	for i := 0; i < n; i++ {
		var a, b string
		if i < len(l) {
			a = l[i]
		}
		if i < len(r) {
			b = r[i]
		}
		out[i] = alignOnBG(a, "", leftW, ColorCard) + gap + b
	}
	return strings.Join(out, "\n")
}

// styleInputOnBG paints every textinput segment on the pane background so inputs leave no holes.
func styleInputOnBG(ti *textinput.Model) {
	ti.PromptStyle = StyleOnBG(ColorAccent, ColorBG, true)
	ti.TextStyle = StyleOnBG(ColorText, ColorBG, false)
	ti.PlaceholderStyle = StyleOnBG(ColorDim, ColorBG, false)
	ti.CompletionStyle = StyleOnBG(ColorMuted, ColorBG, false)
	ti.Cursor.Style = lipgloss.NewStyle().Foreground(ColorAccent).Background(ColorBG)
	ti.Cursor.TextStyle = StyleOnBG(ColorText, ColorBG, false)
}

type bgSeqKey struct {
	bg      lipgloss.Color
	profile int // termenv.Profile of the default renderer
}

var bgSeqCache sync.Map // bgSeqKey -> string

// bgSequence returns the SGR prefix that paints bg under the current color profile (cached).
func bgSequence(bg lipgloss.Color) string {
	k := bgSeqKey{bg: bg, profile: int(lipgloss.ColorProfile())}
	if v, ok := bgSeqCache.Load(k); ok {
		return v.(string)
	}
	probe := bgStyle(bg).Render("x")
	seq := ""
	if i := strings.Index(probe, "x"); i > 0 {
		seq = probe[:i]
	}
	bgSeqCache.Store(k, seq)
	return seq
}

// FormatUsageLine renders the run token/cost total for the summary card ("" when unknown),
// explicitly separating fresh tokens (input + output + cache creation) from cache reads.
func FormatUsageLine(u store.PhaseUsage) string {
	if u.Calls == 0 && u.TotalTokens() == 0 && u.CostUSD == 0 {
		return ""
	}
	var line string
	if cached := u.CacheReadInputTokens; cached > 0 {
		line = fmt.Sprintf("Custo:  %s novos + %s cache", formatTokenCount(u.FreshTokens()), formatTokenCount(cached))
	} else {
		line = fmt.Sprintf("Custo:  %s tokens", formatTokenCount(u.FreshTokens()))
	}
	if u.CostUSD > 0 {
		line += fmt.Sprintf(" · $%.4f", u.CostUSD)
	}
	if u.Calls > 0 {
		line += fmt.Sprintf(" · %d chamada(s)", u.Calls)
	}
	return line
}

func formatTokenCount(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

const (
	// maxLiveLogs is the single cap on buffered live log entries (ring of the newest lines).
	maxLiveLogs = 2000
	// maxStreamLineBytes caps an open stream line before it continues on a new line.
	maxStreamLineBytes = 4096
)

// logRenderCache keeps the wrapped + highlighted rendering of every live log entry so that
// appending a line formats only the new/changed entries; a full re-wrap happens only when
// the width changes. Static logs (run.log / 06-execution.log) are cached by identity.
type logRenderCache struct {
	width   int
	blocks  []string // formatted block per LiveLogs entry (may span several wrapped lines)
	valid   int      // blocks[:valid] are up to date
	runLog  staticLogCache
	execLog staticLogCache
	open    openLogEntry
}

// openLogEntry incrementally renders the last (still growing) live entry: wrapped lines before
// the remainder never change when text is appended, so only the remainder is re-wrapped.
type openLogEntry struct {
	idx       int
	text      string // entry text already rendered
	width     int
	stable    strings.Builder
	stableN   int
	tail      string
	hasTail   bool
	populated bool
}

type staticLogCache struct {
	src   string
	width int
	out   string
}

func (c *logRenderCache) reset() {
	c.blocks = c.blocks[:0]
	c.valid = 0
	c.open = openLogEntry{}
}

// invalidateFrom marks entry i (and later ones) for re-formatting.
func (c *logRenderCache) invalidateFrom(i int) {
	if i < c.valid {
		c.valid = i
	}
}

func (c *logRenderCache) dropFront(n int) {
	if n >= len(c.blocks) {
		c.blocks = c.blocks[:0]
		c.valid = 0
		return
	}
	k := copy(c.blocks, c.blocks[n:])
	clear(c.blocks[k:])
	c.blocks = c.blocks[:k]
	c.valid = maxInt(0, c.valid-n)
	c.open.idx -= n
}

// liveBlocks returns the formatted block for every entry, formatting only stale entries.
func (c *logRenderCache) liveBlocks(theme Theme, entries []string, width int) []string {
	if width != c.width {
		c.width = width
		c.valid = 0
	}
	if c.valid > len(entries) {
		c.valid = len(entries)
	}
	if cap(c.blocks) < len(entries) {
		grown := make([]string, len(c.blocks), len(entries)+len(entries)/4+16)
		copy(grown, c.blocks)
		c.blocks = grown
	}
	c.blocks = c.blocks[:len(entries)]
	for i := c.valid; i < len(entries); i++ {
		if i == len(entries)-1 {
			c.blocks[i] = c.open.render(theme, i, entries[i], width)
			continue
		}
		c.blocks[i] = formatLogBlock(theme, entries[i], width)
	}
	c.valid = len(entries)
	return c.blocks
}

func (c *logRenderCache) static(sc *staticLogCache, theme Theme, src string, width int) string {
	if sc.width == width && len(sc.src) == len(src) && (len(src) == 0 || unsafe.StringData(sc.src) == unsafe.StringData(src) || sc.src == src) {
		return sc.out
	}
	sc.src, sc.width, sc.out = src, width, formatLogBlock(theme, src, width)
	return sc.out
}

// formatLogBlock wraps text to width and highlights every resulting line.
func formatLogBlock(theme Theme, text string, width int) string {
	lines := strings.Split(WrapText(text, width), "\n")
	for i, ln := range lines {
		lines[i] = theme.FormatLogLine(ln)
	}
	return strings.Join(lines, "\n")
}

func (o *openLogEntry) render(theme Theme, idx int, entry string, width int) string {
	if strings.ContainsAny(entry, "\r\n") || width <= 0 {
		o.populated = false
		return formatLogBlock(theme, entry, width)
	}
	var lines []string
	var hasTail bool
	if o.populated && o.idx == idx && o.width == width && strings.HasPrefix(entry, o.text) {
		lines, hasTail = wrapSingleLineTail(o.tail+entry[len(o.text):], width)
		if !o.hasTail && o.tail == "" && entry == o.text {
			lines, hasTail = nil, false
		}
	} else {
		*o = openLogEntry{idx: idx, width: width, populated: true}
		lines, hasTail = wrapSingleLineTail(entry, width)
	}
	o.text = entry
	stableLines := lines
	o.tail, o.hasTail = "", false
	if hasTail && len(lines) > 0 {
		stableLines = lines[:len(lines)-1]
		o.tail, o.hasTail = lines[len(lines)-1], true
	}
	for _, ln := range stableLines {
		if o.stableN > 0 {
			o.stable.WriteByte('\n')
		}
		o.stable.WriteString(theme.FormatLogLine(ln))
		o.stableN++
	}
	if !o.hasTail {
		return o.stable.String()
	}
	if o.stableN == 0 {
		return theme.FormatLogLine(o.tail)
	}
	return o.stable.String() + "\n" + theme.FormatLogLine(o.tail)
}

// questionsFingerprint captures every input of renderInteractiveQuestions, so the form is
// re-rendered only when the user changed something (not on every frame).
func (p *RightPane) questionsFingerprint(width int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d|%d|%t|%d|%d|", width, p.QuestionIdx, len(p.Drafts), p.InAssumptions, p.AssumptionIdx, len(p.Assumptions))
	for i := range p.Drafts {
		d := &p.Drafts[i]
		fmt.Fprintf(&b, "%d,%t,%v,%q,%d,%t,%d;", d.OptionCursor, d.Confirmed, d.SelectedOptions,
			d.CustomInput.Value(), d.CustomInput.Position(), d.CustomInput.Focused(), d.CustomInput.Width)
	}
	for i := range p.Assumptions {
		fmt.Fprintf(&b, "%s:%t;", p.Assumptions[i].Assumption.ID, p.Assumptions[i].Confirmed)
	}
	return b.String()
}

func (p *RightPane) currentWelcomeKey() welcomeCacheKey {
	return welcomeCacheKey{
		projects: unsafe.SliceData(p.Welcome.Projects), projN: len(p.Welcome.Projects),
		agents: unsafe.SliceData(p.Welcome.Agents), agN: len(p.Welcome.Agents),
		active: p.Welcome.ActiveAgent, width: p.Viewport.Width,
	}
}

// WelcomeNeedsRefresh reports whether the empty-state dashboard inputs changed since it was
// last rendered (avoids rebuilding it on every frame).
func (p *RightPane) WelcomeNeedsRefresh() bool {
	return p.currentWelcomeKey() != p.welcomeKey
}
