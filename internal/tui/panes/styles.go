package panes

import (
	"strings"
	"sync"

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
	ColorHairline   = lipgloss.Color("#3A4259")
	ColorHairlineLo = lipgloss.Color("#272E42")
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
	ColorKeycap     = lipgloss.Color("#252B3C")
	ColorKeycapFG   = lipgloss.Color("#F1F4FB")
	ColorPillBorder = lipgloss.Color("#293048")
	ColorChipFG     = lipgloss.Color("#C7D2FE")

	// Content sections inside bordered panes are painted on the pane background (Painéis layout).
	ColorCard    = ColorBG
	ColorCardErr = ColorBG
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
	bgSpace := bgStyle(bg)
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
	return StyleOnBG(fg, bg, true).Render(glyph)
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

	filledPart := StyleOnBG(fillFG, bg, false).Render(strings.Repeat("━", filled))
	emptyPart := StyleOnBG(ColorDim, bg, false).Render(strings.Repeat("─", cells-filled))
	return filledPart + emptyPart
}

// RenderPipelineInline renders the one-line FSM track (✓ Pre ─ ✓ Disc ─ ◉ Spec ─ ○ Exec …) on ColorBG,
// compacting separators to fit width.
func (t Theme) RenderPipelineInline(width int, st store.RunState) string {
	bg := ColorBG
	curIdx := PipelineStageIndex(st)
	curBG := ColorInfo
	switch st {
	case store.StateEscalated, store.StateError:
		curBG = ColorErr
	case store.StateAwaitingAnswers, store.StateAwaitingSpecApproval, store.StateAwaitingDeliveryApproval:
		curBG = ColorWarn
	}

	build := func(glyphs bool) ([]string, int) {
		g := func(glyph string) string {
			if glyphs {
				return glyph + " "
			}
			return ""
		}
		parts := make([]string, len(PipelineStages))
		total := 0
		for i, stage := range PipelineStages {
			switch {
			case st == store.StateDone && i == len(PipelineStages)-1:
				parts[i] = StyleOnBG(ColorDarkText, ColorOK, true).Render(" ✓ " + stage.Short + " ")
			case st == store.StateDone || (curIdx >= 0 && i < curIdx):
				parts[i] = StyleOnBG(ColorOK, bg, false).Render(g("✓") + stage.Short)
			case i == curIdx:
				parts[i] = StyleOnBG(ColorDarkText, curBG, true).Render(" ◉ " + stage.Short + " ")
			default:
				parts[i] = StyleOnBG(ColorDim, bg, false).Render(g("○") + stage.Short)
			}
			total += lipgloss.Width(parts[i])
		}
		return parts, total
	}

	parts, total := build(true)
	gaps := len(parts) - 1
	sepText := " "
	switch {
	case total+gaps*3 <= width:
		sepText = " ─ "
	case total+gaps <= width:
		sepText = "─"
	case total+gaps > width:
		parts, _ = build(false) // ultra-compact: colors carry the state
	}
	return strings.Join(parts, StyleOnBG(ColorHairline, bg, false).Render(sepText))
}

// BoxDividerRow is a sentinel row for RenderBox that draws a ├────┤ divider joined to the border.
const BoxDividerRow = "\x00divider"

// RenderBox draws a lazygit-style rounded pane of exactly width x height cells on ColorBG with
// titleLeft/titleRight embedded in the top border (╭─[1] Demandas ──── 3 ─╮). Rows are inner-width
// lines (width-2) and are padded/truncated to fit; BoxDividerRow renders a joined divider.
func RenderBox(width, height int, borderFG lipgloss.Color, titleLeft, titleRight string, rows []string) string {
	width = maxInt(4, width)
	height = maxInt(2, height)
	innerW := width - 2
	b := StyleOnBG(borderFG, ColorBG, false)

	lw := lipgloss.Width(titleLeft)
	rw := lipgloss.Width(titleRight)
	var top string
	switch {
	case titleRight != "" && 2+lw+rw+2 <= width:
		top = b.Render("╭─") + titleLeft + b.Render(strings.Repeat("─", width-4-lw-rw)) + titleRight + b.Render("─╮")
	case 2+lw+1 <= width:
		top = b.Render("╭─") + titleLeft + b.Render(strings.Repeat("─", width-3-lw)+"╮")
	default:
		top = b.Render("╭" + strings.Repeat("─", innerW) + "╮")
	}

	out := make([]string, 0, height)
	out = append(out, top)
	side := b.Render("│")
	clip := lipgloss.NewStyle().MaxWidth(innerW)
	for i := 0; i < height-2; i++ {
		row := ""
		if i < len(rows) {
			row = rows[i]
		}
		if row == BoxDividerRow {
			out = append(out, b.Render("├")+StyleOnBG(ColorHairlineLo, ColorBG, false).Render(strings.Repeat("─", innerW))+b.Render("┤"))
			continue
		}
		if lipgloss.Width(row) > innerW {
			row = clip.Render(row)
		}
		out = append(out, side+alignOnBG(row, "", innerW, ColorBG)+side)
	}
	out = append(out, b.Render("╰"+strings.Repeat("─", innerW)+"╯"))
	return strings.Join(out, "\n")
}

// BoxRow pads content into a full inner-width row with 1 column of padding on each side, painted on bg.
func BoxRow(content string, innerW int, bg lipgloss.Color) string {
	return BoxRowLR(content, "", innerW, bg)
}

// BoxRowLR renders left/right aligned content in a full inner-width row (1 col padding each side) on bg.
func BoxRowLR(left, right string, innerW int, bg lipgloss.Color) string {
	pad := bgStyle(bg).Render(" ")
	w := maxInt(1, innerW-2)
	if lipgloss.Width(left) > w {
		left = lipgloss.NewStyle().MaxWidth(w).Render(left)
	}
	return pad + alignOnBG(left, right, w, bg) + pad
}

// BoxTitle renders the "[n] Title" label embedded in a pane's top border.
func BoxTitle(num, title string, focused bool) string {
	numFG, titleFG := ColorMuted, ColorSubtext
	if focused {
		numFG, titleFG = ColorAccent, ColorText
	}
	return StyleOnBG(numFG, ColorBG, true).Render("["+num+"]") + StyleOnBG(titleFG, ColorBG, focused).Render(" "+title+" ")
}

// BoxLabel renders a right-side label embedded in a pane's top border.
func BoxLabel(text string, focused bool) string {
	fg := ColorDim
	if focused {
		fg = ColorMuted
	}
	return StyleOnBG(fg, ColorBG, false).Render(" " + text + " ")
}

// RenderCard renders a content section in the Painéis layout: a heading followed by a hairline rule
// (CONTEXTO ───────── right) and the body indented by 2 columns, all painted on the pane background.
func (t Theme) RenderCard(width int, headerLeft, headerRight, body string, isErr bool) string {
	w := maxInt(20, width)
	bg := ColorCard
	ruleFG := ColorHairlineLo
	if isErr {
		ruleFG = ColorErr
	}
	sp := StyleOnBG(bg, bg, false).Render(" ")
	var lines []string
	if headerLeft != "" || headerRight != "" {
		lw, rw := lipgloss.Width(headerLeft), lipgloss.Width(headerRight)
		if headerRight != "" && lw+rw+4 <= w {
			lines = append(lines, headerLeft+sp+StyleOnBG(ruleFG, bg, false).Render(strings.Repeat("─", w-lw-rw-2))+sp+headerRight)
		} else {
			lines = append(lines, alignOnBG(headerLeft+sp+StyleOnBG(ruleFG, bg, false).Render(strings.Repeat("─", maxInt(0, w-lw-1))), "", w, bg))
		}
	}
	if body != "" {
		indent := StyleOnBG(bg, bg, false).Render("  ")
		clip := lipgloss.NewStyle().MaxWidth(w - 2)
		for _, ln := range strings.Split(body, "\n") {
			if lipgloss.Width(ln) > w-2 {
				ln = clip.Render(ln)
			}
			lines = append(lines, alignOnBG(indent+ln, "", w, bg))
		}
	}
	return strings.Join(lines, "\n")
}

// StyleOnBG applies foreground and background cleanly to text (used inside cards/bars).
// Styles are immutable values in lipgloss v1, so one instance per (fg, bg, bold) is cached.
func StyleOnBG(fg, bg lipgloss.Color, bold bool) lipgloss.Style {
	k := styleKey{fg: fg, bg: bg, bold: bold, hasFG: true}
	if v, ok := styleCache.Load(k); ok {
		return v.(lipgloss.Style)
	}
	st := lipgloss.NewStyle().Foreground(fg).Background(bg)
	if bold {
		st = st.Bold(true)
	}
	styleCache.Store(k, st)
	return st
}

// bgStyle returns the cached background-only style for bg.
func bgStyle(bg lipgloss.Color) lipgloss.Style {
	k := styleKey{bg: bg}
	if v, ok := styleCache.Load(k); ok {
		return v.(lipgloss.Style)
	}
	st := lipgloss.NewStyle().Background(bg)
	styleCache.Store(k, st)
	return st
}

type styleKey struct {
	fg, bg      lipgloss.Color
	bold, hasFG bool
}

var (
	styleCache  sync.Map // styleKey -> lipgloss.Style
	keycapStyle = lipgloss.NewStyle().Bold(true).Foreground(ColorKeycapFG).Background(ColorKeycap).Padding(0, 1)
)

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
	lines, _ := wrapSingleLineTail(line, maxWidth)
	return lines
}

// wrapSingleLineTail is wrapSingleLine that also reports whether the last returned line is the
// unsplit remainder (hasTail). Greedy wrapping is prefix-stable: appending text to line can only
// change that remainder, which lets callers re-wrap a growing line incrementally.
func wrapSingleLineTail(line string, maxWidth int) ([]string, bool) {
	runes := []rune(line)
	if len(runes) <= maxWidth {
		return []string{line}, true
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
		return result, true
	}
	return result, false
}

// FormatKeyHint renders a keycap + description pair for modals (painted on ColorSurface).
func (t Theme) FormatKeyHint(key, desc string) string {
	return t.FormatKeyHintOn(key, desc, ColorSurface)
}

// Keycap renders a compact Atelier Noir keycap chip (e.g. " Ctrl+K ").
func Keycap(key string) string {
	return keycapStyle.Render(key)
}

// FormatKeyHintOn renders a keycap + description pair painted seamlessly on bg (for footer & action bars).
func (t Theme) FormatKeyHintOn(key, desc string, bg lipgloss.Color) string {
	sp := bgStyle(bg).Render(" ")
	d := StyleOnBG(ColorSubtext, bg, false).Render(desc)
	return Keycap(key) + sp + d
}

func alignOnBG(left, right string, width int, bg lipgloss.Color) string {
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	bgSt := bgStyle(bg)
	if right == "" || lw+rw+1 > width {
		rem := width - lw
		if rem < 0 {
			rem = 0
		}
		return left + bgSt.Render(strings.Repeat(" ", rem))
	}
	return left + bgSt.Render(strings.Repeat(" ", width-lw-rw)) + right
}
