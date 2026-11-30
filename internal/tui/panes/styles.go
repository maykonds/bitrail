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
	ColorSidebarBG  = lipgloss.Color("#0F1219")
	ColorPipelineBG = lipgloss.Color("#10131B")
	ColorSurface    = lipgloss.Color("#151924")
	ColorSurfaceAlt = lipgloss.Color("#1C2130")
	ColorFooterBG   = lipgloss.Color("#0A0C10")
	ColorHairline   = lipgloss.Color("#2C3347")
	ColorHairlineLo = lipgloss.Color("#202535")
	ColorText       = lipgloss.Color("#E5E9F5")
	ColorSubtext    = lipgloss.Color("#A6B0CA")
	ColorMuted      = lipgloss.Color("#727B96")
	ColorDim        = lipgloss.Color("#4B536B")
	ColorAccent     = lipgloss.Color("#818CF8")
	ColorAccentSoft = lipgloss.Color("#1E2440")
	ColorOK         = lipgloss.Color("#34D399")
	ColorOKSoft     = lipgloss.Color("#102A22")
	ColorWarn       = lipgloss.Color("#FBBF24")
	ColorWarnSoft   = lipgloss.Color("#2D230E")
	ColorErr        = lipgloss.Color("#F87171")
	ColorErrSoft    = lipgloss.Color("#2E1519")
	ColorInfo       = lipgloss.Color("#38BDF8")
	ColorInfoSoft   = lipgloss.Color("#112638")
	ColorDarkText   = lipgloss.Color("#0D0F14")
)

// Theme holds the lipgloss styles shared across all KODA TUI panes and modals (Atelier Noir).
type Theme struct {
	Header        lipgloss.Style
	HeaderBrand   lipgloss.Style
	HeaderMeta    lipgloss.Style
	HeaderPill    lipgloss.Style
	HeaderModeRO  lipgloss.Style
	HeaderModeWT  lipgloss.Style
	HeaderCmdHint lipgloss.Style
	HeaderSep     lipgloss.Style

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

	PillOK    lipgloss.Style
	PillWarn  lipgloss.Style
	PillErr   lipgloss.Style
	PillRun   lipgloss.Style
	PillMuted lipgloss.Style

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
			Background(ColorSurface),
		HeaderBrand: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorAccent).
			Background(ColorSurface),
		HeaderMeta: lipgloss.NewStyle().
			Foreground(ColorSubtext).
			Background(ColorSurface),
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
			Background(ColorInfoSoft).
			Padding(0, 1),
		HeaderCmdHint: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorAccent).
			Background(ColorSurfaceAlt).
			Padding(0, 1),
		HeaderSep: lipgloss.NewStyle().
			Foreground(ColorHairline).
			Background(ColorSurface),

		PipelineBar: lipgloss.NewStyle().
			Foreground(ColorMuted).
			Background(ColorPipelineBG).
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(ColorHairline),
		PipelineDone: lipgloss.NewStyle().
			Foreground(ColorOK).
			Background(ColorPipelineBG),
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
			Foreground(ColorDim).
			Background(ColorPipelineBG),
		PipelineSep: lipgloss.NewStyle().
			Foreground(ColorHairline).
			Background(ColorPipelineBG),

		Footer: lipgloss.NewStyle().
			Foreground(ColorMuted).
			Background(ColorFooterBG),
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
			Background(ColorSidebarBG).
			Border(lipgloss.NormalBorder(), false, true, true, false).
			BorderForeground(ColorHairline).
			BorderBackground(ColorSidebarBG).
			Padding(1, 1, 0, 1),
		SidebarLast: lipgloss.NewStyle().
			Background(ColorSidebarBG).
			Border(lipgloss.NormalBorder(), false, true, false, false).
			BorderForeground(ColorHairline).
			BorderBackground(ColorSidebarBG).
			Padding(1, 1, 0, 1),
		RightFrame: lipgloss.NewStyle().
			Background(ColorBG).
			Padding(0, 2),
		PaneTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorMuted).
			Background(ColorSidebarBG),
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
			Background(ColorBG).
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(ColorAccent).
			BorderBackground(ColorBG).
			Padding(0, 1),
		TabInactive: lipgloss.NewStyle().
			Foreground(ColorMuted).
			Background(ColorBG).
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(ColorHairline).
			BorderBackground(ColorBG).
			Padding(0, 1),
		TabDot: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorWarn).
			Background(ColorBG),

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

		PillOK: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorOK).
			Background(ColorOKSoft).
			Padding(0, 1),
		PillWarn: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorWarn).
			Background(ColorWarnSoft).
			Padding(0, 1),
		PillErr: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorErr).
			Background(ColorErrSoft).
			Padding(0, 1),
		PillRun: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorInfo).
			Background(ColorInfoSoft).
			Padding(0, 1),
		PillMuted: lipgloss.NewStyle().
			Foreground(ColorSubtext).
			Background(ColorSurfaceAlt).
			Padding(0, 1),

		Card: lipgloss.NewStyle().
			Background(ColorSurface).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorHairline).
			BorderBackground(ColorBG).
			Padding(0, 2),
		CardErr: lipgloss.NewStyle().
			Background(ColorErrSoft).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorErr).
			BorderBackground(ColorBG).
			Padding(0, 2),
		CardTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorAccent),
		Divider: lipgloss.NewStyle().
			Foreground(ColorHairline),

		ActionBar: lipgloss.NewStyle().
			Background(ColorSurface).
			Border(lipgloss.NormalBorder(), true, false, false, false).
			BorderForeground(ColorHairline).
			BorderBackground(ColorBG).
			Foreground(ColorText).
			Padding(0, 1),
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
			Foreground(ColorOK).
			Background(ColorOKSoft).
			Padding(0, 1),
		StepperCurrent: lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorDarkText).
			Background(ColorAccent).
			Padding(0, 1),
		StepperPending: lipgloss.NewStyle().
			Foreground(ColorMuted).
			Background(ColorSurfaceAlt).
			Padding(0, 1),

		ProgressFilled: lipgloss.NewStyle().
			Foreground(ColorAccent),
		ProgressEmpty: lipgloss.NewStyle().
			Foreground(ColorDim),

		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorAccent).
			Background(ColorSurface).
			BorderBackground(ColorBG).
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

// FillLine paints a single full-width bar with a continuous background color,
// avoiding ANSI reset gaps between left and right styled segments.
func FillLine(width int, bg lipgloss.Color, left, right string) string {
	bgSpace := lipgloss.NewStyle().Background(bg)
	padSide := bgSpace.Render(" ")
	avail := width - 2
	if avail < 1 {
		avail = 1
	}
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	if right == "" || lw+rw+1 > avail {
		rem := avail - lw
		if rem < 0 {
			rem = 0
		}
		return padSide + left + bgSpace.Render(strings.Repeat(" ", rem)) + padSide
	}
	gap := avail - lw - rw
	return padSide + left + bgSpace.Render(strings.Repeat(" ", gap)) + right + padSide
}

// StateBadge formats a RunState as a crisp Atelier Noir tinted pill.
func (t Theme) StateBadge(st store.RunState) string {
	switch st {
	case store.StateDone:
		return t.PillOK.Render("✓ DONE")
	case store.StateAwaitingAnswers:
		return t.PillWarn.Render("? ANSWERS")
	case store.StateAwaitingSpecApproval:
		return t.PillWarn.Render("? SPEC")
	case store.StateAwaitingDeliveryApproval:
		return t.PillWarn.Render("? DELIVERY")
	case store.StateEscalated:
		return t.PillErr.Render("! ESCALATED")
	case store.StateError:
		return t.PillErr.Render("✗ ERROR")
	case store.StateCancelled:
		return t.PillMuted.Render("⊘ CANCELLED")
	case "":
		return t.PillMuted.Render("· IDLE")
	default:
		return t.PillRun.Render("● " + string(st))
	}
}

// StateGlyphOn returns a compact colored glyph painted on the given background color.
func (t Theme) StateGlyphOn(st store.RunState, bg lipgloss.Color) string {
	var fg lipgloss.Color
	glyph := shortStateGlyph(st)
	switch st {
	case store.StateDone:
		fg = ColorOK
	case store.StateAwaitingAnswers, store.StateAwaitingSpecApproval, store.StateAwaitingDeliveryApproval:
		fg = ColorWarn
	case store.StateEscalated, store.StateError:
		fg = ColorErr
	case store.StateCancelled:
		fg = ColorMuted
	default:
		fg = ColorInfo
	}
	return lipgloss.NewStyle().Bold(true).Foreground(fg).Background(bg).Render(glyph)
}

// PipelineStage represents one step in the Atelier Noir horizontal pipeline strip.
type PipelineStage struct {
	State store.RunState
	Short string
}

// PipelineStages defines the ordered visual track for KODA's deterministic FSM.
var PipelineStages = []PipelineStage{
	{State: store.StatePreflight, Short: "Pre"},
	{State: store.StateDiscovery, Short: "Disc"},
	{State: store.StateAwaitingAnswers, Short: "Q&A"},
	{State: store.StateSpec, Short: "Spec"},
	{State: store.StateExecute, Short: "Exec"},
	{State: store.StateGate1, Short: "Gates"},
	{State: store.StateConsolidate, Short: "Mem"},
	{State: store.StateDelivery, Short: "Ship"},
	{State: store.StateDone, Short: "Done"},
}

// PipelineStageIndex maps a RunState to its 0-based index in PipelineStages.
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
		return 8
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

// MiniProgressBarOn renders a sleek horizontal progress track (━━━───) painted on bg.
func (t Theme) MiniProgressBarOn(st store.RunState, bg lipgloss.Color) string {
	const cells = 6
	idx := PipelineStageIndex(st)
	filled := 0
	switch {
	case st == store.StateDone:
		filled = cells
	case idx >= 0:
		filled = Clamp(((idx+1)*cells)/len(PipelineStages), 1, cells)
	case st == store.StateError:
		filled = 2
	}

	fillFG := ColorAccent
	switch {
	case st == store.StateDone:
		fillFG = ColorOK
	case st == store.StateEscalated || st == store.StateError:
		fillFG = ColorErr
	case st == store.StateAwaitingAnswers || st == store.StateAwaitingSpecApproval || st == store.StateAwaitingDeliveryApproval:
		fillFG = ColorWarn
	}

	filledPart := lipgloss.NewStyle().Foreground(fillFG).Background(bg).Render(strings.Repeat("━", filled))
	emptyPart := lipgloss.NewStyle().Foreground(ColorDim).Background(bg).Render(strings.Repeat("─", cells-filled))
	return filledPart + emptyPart
}

// RenderPipelineStrip renders the horizontal Atelier Noir FSM progress bar with a crisp bottom hairline.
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
	if width < 104 {
		sep = t.PipelineSep.Render("─")
	}

	parts := make([]string, 0, len(PipelineStages))
	for i, stage := range PipelineStages {
		switch {
		case st == store.StateDone:
			if i == len(PipelineStages)-1 {
				parts = append(parts, lipgloss.NewStyle().Bold(true).Foreground(ColorDarkText).Background(ColorOK).Padding(0, 1).Render("✓ "+stage.Short))
			} else {
				parts = append(parts, t.PipelineDone.Render("● "+stage.Short))
			}
		case curIdx >= 0 && i < curIdx:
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
		right = lipgloss.NewStyle().Foreground(ColorAccent).Background(ColorPipelineBG).Render(strings.Join(tags, " "))
	} else {
		right = lipgloss.NewStyle().Foreground(ColorMuted).Background(ColorPipelineBG).Render("Pronto · [n] nova demanda")
	}

	barLine := FillLine(width, ColorPipelineBG, left, right)
	hairline := lipgloss.NewStyle().Foreground(ColorHairline).Background(ColorBG).Render(strings.Repeat("─", maxInt(1, width)))
	return barLine + "\n" + hairline
}

// RenderCard draws an Atelier Noir elevated rounded surface card that works cleanly inside Viewports.
func (t Theme) RenderCard(width int, headerLeft, headerRight, body string, isErr bool) string {
	cardW := maxInt(20, width)
	innerW := maxInt(12, cardW-6) // border (2) + horizontal padding (4)
	bg := ColorSurface
	borderFG := ColorHairline
	if isErr {
		bg = ColorErrSoft
		borderFG = ColorErr
	}

	var sections []string
	if headerLeft != "" || headerRight != "" {
		head := alignOnBG(headerLeft, headerRight, innerW, bg)
		div := lipgloss.NewStyle().Foreground(ColorHairline).Background(bg).Render(strings.Repeat("─", innerW))
		sections = append(sections, head, div)
	}
	if body != "" {
		sections = append(sections, body)
	}

	cardStyle := lipgloss.NewStyle().
		Background(bg).
		Foreground(ColorText).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderFG).
		BorderBackground(ColorBG).
		Padding(0, 2).
		Width(cardW - 2) // lipgloss Width excludes border (2)

	return cardStyle.Render(strings.Join(sections, "\n"))
}

// StyleOnBG applies foreground and background cleanly to text (used inside cards/bars).
func StyleOnBG(fg, bg lipgloss.Color, bold bool) lipgloss.Style {
	st := lipgloss.NewStyle().Foreground(fg).Background(bg)
	if bold {
		st = st.Bold(true)
	}
	return st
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
			// Prefer breaking after a path separator ('/' or '\') before hard-splitting a filename/token.
			sepSplit := -1
			for i := maxWidth - 1; i > maxWidth/3; i-- {
				if runes[i] == '/' || runes[i] == '\\' {
					sepSplit = i + 1
					break
				}
			}
			if sepSplit > 0 {
				result = append(result, string(runes[:sepSplit]))
				runes = runes[sepSplit:]
			} else {
				// Hard-wrap unbroken token (e.g. long identifier, hash, minified JSON).
				result = append(result, string(runes[:maxWidth]))
				runes = runes[maxWidth:]
			}
		}
	}
	if len(runes) > 0 {
		result = append(result, string(runes))
	}
	return result
}

// FormatKeyHint renders a [key] description pair for modals/action bars.
func (t Theme) FormatKeyHint(key, desc string) string {
	return fmt.Sprintf("%s %s", t.FooterKey.Render("["+key+"]"), t.FooterDesc.Render(desc))
}

// FormatKeyHintOn renders a [key] description pair painted seamlessly on bg (for footer & action bars).
func (t Theme) FormatKeyHintOn(key, desc string, bg lipgloss.Color) string {
	k := lipgloss.NewStyle().Bold(true).Foreground(ColorAccent).Background(bg).Render("[" + key + "]")
	sp := lipgloss.NewStyle().Background(bg).Render(" ")
	d := lipgloss.NewStyle().Foreground(ColorSubtext).Background(bg).Render(desc)
	return k + sp + d
}

func alignOnBG(left, right string, width int, bg lipgloss.Color) string {
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	bgSt := lipgloss.NewStyle().Background(bg)
	if right == "" || lw+rw+1 > width {
		rem := width - lw
		if rem < 0 {
			rem = 0
		}
		return left + bgSt.Render(strings.Repeat(" ", rem))
	}
	return left + bgSt.Render(strings.Repeat(" ", width-lw-rw)) + right
}
