package panes

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"koda/internal/store"
)

// Atelier Noir palette constants (TrueColor hex, inspired by Charm Crush / OpenCode / Linear).
const (
	ColorBG         = lipgloss.Color("#0D0F14")
	ColorSurface    = lipgloss.Color("#13161F")
	ColorSurfaceAlt = lipgloss.Color("#191D29")
	ColorHairline   = lipgloss.Color("#232838")
	ColorText       = lipgloss.Color("#E2E6F3")
	ColorSubtext    = lipgloss.Color("#A6B0CA")
	ColorMuted      = lipgloss.Color("#6C758F")
	ColorDim        = lipgloss.Color("#464E66")
	ColorAccent     = lipgloss.Color("#818CF8")
	ColorAccentSoft = lipgloss.Color("#1E2238")
	ColorOK         = lipgloss.Color("#34D399")
	ColorWarn       = lipgloss.Color("#FBBF24")
	ColorErr        = lipgloss.Color("#F87171")
	ColorInfo       = lipgloss.Color("#38BDF8")
	ColorDarkText   = lipgloss.Color("#0D0F14")
)

// Theme holds the lipgloss styles shared across all KODA TUI panes and modals (Atelier Noir).
type Theme struct {
	Header         lipgloss.Style
	HeaderBrand    lipgloss.Style
	HeaderMeta     lipgloss.Style
	HeaderPill     lipgloss.Style
	HeaderModeRO   lipgloss.Style
	HeaderModeWT   lipgloss.Style
	HeaderCmdHint  lipgloss.Style
	HeaderSep      lipgloss.Style

	PipelineBar         lipgloss.Style
	PipelineDone        lipgloss.Style
	PipelineCurrent     lipgloss.Style
	PipelineCurrentWarn lipgloss.Style
	PipelineCurrentErr  lipgloss.Style
	PipelinePending     lipgloss.Style
	PipelineSep         lipgloss.Style

	Footer     lipgloss.Style
	FooterKey  lipgloss.Style
	FooterDesc lipgloss.Style

	PaneActive     lipgloss.Style
	PaneInactive   lipgloss.Style
	SidebarSection lipgloss.Style
	SidebarLast    lipgloss.Style
	RightFrame     lipgloss.Style
	PaneTitle      lipgloss.Style
	PaneTitleFocus lipgloss.Style

	ItemSelected lipgloss.Style
	ItemNormal   lipgloss.Style
	ItemMuted    lipgloss.Style
	AccentBar    lipgloss.Style
	AccentBarDim lipgloss.Style

	TabActive   lipgloss.Style
	TabInactive lipgloss.Style
	TabDot      lipgloss.Style

	BadgeOK    lipgloss.Style
	BadgeWarn  lipgloss.Style
	BadgeErr   lipgloss.Style
	BadgeRun   lipgloss.Style
	BadgeMuted lipgloss.Style

	Card      lipgloss.Style
	CardErr   lipgloss.Style
	CardTitle lipgloss.Style
	Divider   lipgloss.Style

	ActionBar        lipgloss.Style
	ActivityBanner   lipgloss.Style
	CheckpointBanner lipgloss.Style
	WarnBanner       lipgloss.Style

	StepperDone    lipgloss.Style
	StepperCurrent lipgloss.Style
	StepperPending lipgloss.Style

	ProgressFilled lipgloss.Style
	ProgressEmpty  lipgloss.Style

	ModalBox    lipgloss.Style
	ErrorText   lipgloss.Style
	SuccessText lipgloss.Style

	LogTimestamp lipgloss.Style
	LogPhase     lipgloss.Style
	LogTool      lipgloss.Style
	LogOK        lipgloss.Style
	LogErr       lipgloss.Style
}

// DefaultTheme returns the Atelier Noir TrueColor palette for KODA TUI.
func DefaultTheme() Theme {
	return Theme{
		Header: lipgloss.NewStyle().
			Foreground(ColorText).
			Background(ColorSurface).
			Padding(0, 1),
		HeaderBrand: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorAccent),
		HeaderMeta: lipgloss.NewStyle().
			Foreground(ColorSubtext),
		HeaderPill: lipgloss.NewStyle().
			Foreground(ColorText).
			Background(ColorSurfaceAlt).
			Padding(0, 1),
		HeaderModeRO: lipgloss.NewStyle().
			Foreground(ColorSubtext).
			Background(ColorSurfaceAlt).
			Padding(0, 1),
		HeaderModeWT: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorInfo).
			Background(lipgloss.Color("#132638")).
			Padding(0, 1),
		HeaderCmdHint: lipgloss.NewStyle().
			Foreground(ColorAccent).
			Background(ColorSurfaceAlt).
			Padding(0, 1),
		HeaderSep: lipgloss.NewStyle().
			Foreground(ColorHairline),

		PipelineBar: lipgloss.NewStyle().
			Foreground(ColorMuted).
			Background(lipgloss.Color("#10131B")).
			Padding(0, 1),
		PipelineDone: lipgloss.NewStyle().
			Foreground(ColorOK),
		PipelineCurrent: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorDarkText).
			Background(ColorAccent).
			Padding(0, 1),
		PipelineCurrentWarn: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorDarkText).
			Background(ColorWarn).
			Padding(0, 1),
		PipelineCurrentErr: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorDarkText).
			Background(ColorErr).
			Padding(0, 1),
		PipelinePending: lipgloss.NewStyle().
			Foreground(ColorDim),
		PipelineSep: lipgloss.NewStyle().
			Foreground(ColorHairline),

		Footer: lipgloss.NewStyle().
			Foreground(ColorMuted).
			Background(lipgloss.Color("#0A0C10")).
			Padding(0, 1),
		FooterKey: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorAccent),
		FooterDesc: lipgloss.NewStyle().
			Foreground(ColorSubtext),

		PaneActive: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorAccent).
			Padding(0, 1),
		PaneInactive: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorHairline).
			Padding(0, 1),
		SidebarSection: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, true, true, false).
			BorderForeground(ColorHairline).
			Padding(0, 1),
		SidebarLast: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, true, false, false).
			BorderForeground(ColorHairline).
			Padding(0, 1),
		RightFrame: lipgloss.NewStyle().
			Padding(0, 2),
		PaneTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorMuted),
		PaneTitleFocus: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorAccent),

		ItemSelected: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorText).
			Background(ColorAccentSoft),
		ItemNormal: lipgloss.NewStyle().
			Foreground(ColorText),
		ItemMuted: lipgloss.NewStyle().
			Foreground(ColorMuted),
		AccentBar: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorAccent),
		AccentBarDim: lipgloss.NewStyle().
			Foreground(ColorDim),

		TabActive: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorText).
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(ColorAccent).
			Padding(0, 1),
		TabInactive: lipgloss.NewStyle().
			Foreground(ColorMuted).
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(ColorHairline).
			Padding(0, 1),
		TabDot: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorWarn),

		BadgeOK: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorOK),
		BadgeWarn: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorWarn),
		BadgeErr: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorErr),
		BadgeRun: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorInfo),
		BadgeMuted: lipgloss.NewStyle().
			Foreground(ColorMuted),

		Card: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorHairline).
			Padding(0, 1),
		CardErr: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorErr).
			Padding(0, 1),
		CardTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorAccent),
		Divider: lipgloss.NewStyle().
			Foreground(ColorHairline),

		ActionBar: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), true, false, false, false).
			BorderForeground(ColorHairline).
			Foreground(ColorText).
			PaddingTop(0),
		ActivityBanner: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorText).
			Background(ColorAccentSoft).
			Padding(0, 1),
		CheckpointBanner: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorDarkText).
			Background(ColorWarn).
			Padding(0, 1),
		WarnBanner: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorDarkText).
			Background(lipgloss.Color("#F59E0B")).
			Padding(0, 1),

		StepperDone: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorOK),
		StepperCurrent: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorDarkText).
			Background(ColorAccent).
			Padding(0, 1),
		StepperPending: lipgloss.NewStyle().
			Foreground(ColorMuted),

		ProgressFilled: lipgloss.NewStyle().
			Foreground(ColorAccent),
		ProgressEmpty: lipgloss.NewStyle().
			Foreground(ColorHairline),

		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorAccent).
			Background(ColorSurface).
			Padding(1, 2),
		ErrorText: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorErr),
		SuccessText: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorOK),

		LogTimestamp: lipgloss.NewStyle().
			Foreground(ColorDim),
		LogPhase: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorAccent),
		LogTool: lipgloss.NewStyle().
			Foreground(ColorWarn),
		LogOK: lipgloss.NewStyle().
			Foreground(ColorOK),
		LogErr: lipgloss.NewStyle().
			Foreground(ColorErr),
	}
}

// StateBadge formats a RunState with semantic color and icon.
func (t Theme) StateBadge(st store.RunState) string {
	switch st {
	case store.StateDone:
		return t.BadgeOK.Render("✓ DONE")
	case store.StateAwaitingAnswers:
		return t.BadgeWarn.Render("? ANSWERS")
	case store.StateAwaitingSpecApproval:
		return t.BadgeWarn.Render("? SPEC")
	case store.StateAwaitingDeliveryApproval:
		return t.BadgeWarn.Render("? DELIVERY")
	case store.StateEscalated:
		return t.BadgeErr.Render("! ESCALATED")
	case store.StateError:
		return t.BadgeErr.Render("✗ ERROR")
	case store.StateCancelled:
		return t.BadgeMuted.Render("⊘ CANCELLED")
	case "":
		return t.BadgeMuted.Render("· IDLE")
	default:
		return t.BadgeRun.Render("● " + string(st))
	}
}

// StateGlyphStyled returns a compact colored glyph for sidebar demand lists.
func (t Theme) StateGlyphStyled(st store.RunState) string {
	switch st {
	case store.StateDone:
		return t.BadgeOK.Render("✓")
	case store.StateAwaitingAnswers, store.StateAwaitingSpecApproval, store.StateAwaitingDeliveryApproval:
		return t.BadgeWarn.Render("?")
	case store.StateEscalated, store.StateError:
		return t.BadgeErr.Render("!")
	case store.StateCancelled:
		return t.BadgeMuted.Render("⊘")
	default:
		return t.BadgeRun.Render("●")
	}
}

// PipelineStage represents one step in the Atelier Noir horizontal pipeline strip.
type PipelineStage struct {
	State store.RunState
	Short string
}

// PipelineStages defines the ordered 8-stage visual track for KODA's deterministic FSM.
var PipelineStages = []PipelineStage{
	{State: store.StatePreflight, Short: "Pre"},
	{State: store.StateDiscovery, Short: "Disc"},
	{State: store.StateAwaitingAnswers, Short: "Q&A"},
	{State: store.StateSpec, Short: "Spec"},
	{State: store.StateExecute, Short: "Exec"},
	{State: store.StateGate1, Short: "Gates"},
	{State: store.StateConsolidate, Short: "Mem"},
	{State: store.StateDelivery, Short: "Ship"},
}

// PipelineStageIndex maps a RunState to its 0-based index in PipelineStages (or len for DONE).
func PipelineStageIndex(st store.RunState) int {
	switch st {
	case store.StatePreflight:
		return 0
	case store.StateDiscovery:
		return 1
	case store.StateAwaitingAnswers:
		return 2
	case store.StateSpec, store.StateAwaitingSpecApproval:
		return 3
	case store.StateExecute:
		return 4
	case store.StateGate1, store.StateCritic, store.StateEscalated:
		return 5
	case store.StateConsolidate:
		return 6
	case store.StateAwaitingDeliveryApproval, store.StateDelivery:
		return 7
	case store.StateDone:
		return len(PipelineStages)
	default:
		return -1
	}
}

// IsWorktreePhase reports whether a RunState operates on an isolated git worktree rather than read-only.
func IsWorktreePhase(st store.RunState) bool {
	switch st {
	case store.StateExecute, store.StateGate1, store.StateConsolidate, store.StateAwaitingDeliveryApproval, store.StateDelivery, store.StateEscalated:
		return true
	default:
		return false
	}
}

// MiniProgressBar renders a compact 6-cell progress track for sidebar demand cards.
func (t Theme) MiniProgressBar(st store.RunState) string {
	const cells = 6
	idx := PipelineStageIndex(st)
	filled := 0
	switch {
	case st == store.StateDone:
		filled = cells
	case idx >= 0:
		filled = Clamp(((idx+1)*cells)/len(PipelineStages), 1, cells)
	}
	fillStyle := t.ProgressFilled
	if st == store.StateDone {
		fillStyle = t.BadgeOK
	} else if st == store.StateEscalated || st == store.StateError {
		fillStyle = t.BadgeErr
	} else if st == store.StateAwaitingAnswers || st == store.StateAwaitingSpecApproval || st == store.StateAwaitingDeliveryApproval {
		fillStyle = t.BadgeWarn
	}
	return fillStyle.Render(strings.Repeat("█", filled)) + t.ProgressEmpty.Render(strings.Repeat("░", cells-filled))
}

// RenderPipelineStrip renders the horizontal Atelier Noir FSM progress bar across the top of the workspace.
func (t Theme) RenderPipelineStrip(width int, meta *store.RunMeta, activePhase store.RunState, activeRunID string) string {
	var st store.RunState
	var projects []string
	if meta != nil {
		st = meta.State
		projects = meta.Projects
		if activeRunID != "" && meta.RunID == activeRunID && activePhase != "" {
			st = activePhase
		}
	} else if activePhase != "" {
		st = activePhase
	}

	curIdx := PipelineStageIndex(st)
	isErr := st == store.StateEscalated || st == store.StateError
	isWarn := st == store.StateAwaitingAnswers || st == store.StateAwaitingSpecApproval || st == store.StateAwaitingDeliveryApproval

	sep := t.PipelineSep.Render(" ─ ")
	if width < 96 {
		sep = t.PipelineSep.Render("─")
	}

	parts := make([]string, 0, len(PipelineStages))
	for i, stage := range PipelineStages {
		switch {
		case st == store.StateDone || (curIdx >= 0 && i < curIdx):
			parts = append(parts, t.PipelineDone.Render("● "+stage.Short))
		case i == curIdx:
			label := "◉ " + stage.Short
			switch {
			case isErr:
				parts = append(parts, t.PipelineCurrentErr.Render(label))
			case isWarn:
				parts = append(parts, t.PipelineCurrentWarn.Render(label))
			default:
				parts = append(parts, t.PipelineCurrent.Render(label))
			}
		default:
			parts = append(parts, t.PipelinePending.Render("○ "+stage.Short))
		}
	}

	left := strings.Join(parts, sep)
	right := ""
	if len(projects) > 0 {
		tags := make([]string, len(projects))
		for i, p := range projects {
			tags[i] = "@" + p
		}
		right = t.ItemMuted.Render(strings.Join(tags, " "))
	} else {
		right = t.ItemMuted.Render("Pronto · [n] nova demanda")
	}

	avail := width - 2
	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(right)
	line := left
	if right != "" && leftW+rightW+2 <= avail {
		line = left + strings.Repeat(" ", avail-leftW-rightW) + right
	}
	return t.PipelineBar.Width(width).Render(line)
}

// FormatLogLine applies semantic Atelier Noir highlighting to a log line.
func (t Theme) FormatLogLine(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return line
	}
	switch {
	case strings.Contains(line, "ERROR:") || strings.Contains(line, "[stderr]") || strings.Contains(line, "verdict=reject") || strings.Contains(line, "passed=false"):
		return t.LogErr.Render(line)
	case strings.Contains(line, "⚙"):
		return t.LogTool.Render(line)
	case strings.Contains(line, "CHECKPOINT") || strings.Contains(line, "ESCALATED"):
		return t.BadgeWarn.Render(line)
	case strings.Contains(line, "STATE ") || strings.Contains(line, "[KODA]"):
		return t.LogPhase.Render(line)
	case strings.Contains(line, "ARTIFACT ") || strings.Contains(line, "concluído") || strings.Contains(line, "passed=true") || strings.Contains(line, "verdict=approve"):
		return t.LogOK.Render(line)
	default:
		if strings.HasPrefix(line, "[") {
			if closeIdx := strings.Index(line, "] "); closeIdx > 1 && closeIdx <= 12 {
				return t.LogTimestamp.Render(line[:closeIdx+1]) + " " + t.ItemNormal.Render(line[closeIdx+2:])
			}
		}
		return t.ItemNormal.Render(line)
	}
}

// Truncate shortens s to maxRunes with an ellipsis when needed.
func Truncate(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

// Clamp ensures val is within [minVal, maxVal].
func Clamp(val, minVal, maxVal int) int {
	if val < minVal {
		return minVal
	}
	if val > maxVal {
		return maxVal
	}
	return val
}

// WrapText wraps plain text to fit within maxWidth columns, breaking at whitespace
// when possible and hard-wrapping long unbroken tokens (paths, URLs, JSON lines).
func WrapText(s string, maxWidth int) string {
	if maxWidth <= 0 || s == "" {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, wrapSingleLine(line, maxWidth)...)
	}
	return strings.Join(out, "\n")
}

func wrapSingleLine(line string, maxWidth int) []string {
	runes := []rune(line)
	if len(runes) <= maxWidth {
		return []string{line}
	}

	var result []string
	for len(runes) > maxWidth {
		// Look backwards from maxWidth for a whitespace break point.
		splitAt := -1
		for i := maxWidth; i > 0; i-- {
			if runes[i] == ' ' || runes[i] == '\t' {
				splitAt = i
				break
			}
		}
		if splitAt > 0 {
			result = append(result, strings.TrimRight(string(runes[:splitAt]), " \t"))
			runes = runes[splitAt+1:]
		} else {
			// Hard-wrap unbroken token (e.g. file path, URL, minified JSON).
			result = append(result, string(runes[:maxWidth]))
			runes = runes[maxWidth:]
		}
	}
	if len(runes) > 0 {
		result = append(result, string(runes))
	}
	return result
}

// FormatKeyHint renders a [key] description pair for footer/action bars.
func (t Theme) FormatKeyHint(key, desc string) string {
	return fmt.Sprintf("%s %s", t.FooterKey.Render("["+key+"]"), t.FooterDesc.Render(desc))
}
