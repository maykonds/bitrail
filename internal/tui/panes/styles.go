package panes

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"koda/internal/store"
)

// Theme holds the lipgloss styles shared across all KODA TUI panes and modals.
type Theme struct {
	Header         lipgloss.Style
	HeaderBrand    lipgloss.Style
	HeaderMeta     lipgloss.Style
	Footer         lipgloss.Style
	FooterKey      lipgloss.Style
	FooterDesc     lipgloss.Style
	PaneActive     lipgloss.Style
	PaneInactive   lipgloss.Style
	PaneTitle      lipgloss.Style
	PaneTitleFocus lipgloss.Style
	ItemSelected   lipgloss.Style
	ItemNormal     lipgloss.Style
	ItemMuted      lipgloss.Style
	TabActive      lipgloss.Style
	TabInactive    lipgloss.Style
	BadgeOK        lipgloss.Style
	BadgeWarn      lipgloss.Style
	BadgeErr       lipgloss.Style
	BadgeRun       lipgloss.Style
	BadgeMuted     lipgloss.Style
	ActionBar      lipgloss.Style
	ModalBox       lipgloss.Style
	ErrorText      lipgloss.Style
	SuccessText    lipgloss.Style
}

// DefaultTheme returns the standard dark-terminal friendly palette inspired by lazygit/lazydocker.
func DefaultTheme() Theme {
	cyan := lipgloss.Color("86")
	blue := lipgloss.Color("39")
	green := lipgloss.Color("42")
	yellow := lipgloss.Color("220")
	red := lipgloss.Color("196")
	gray := lipgloss.Color("242")
	darkGray := lipgloss.Color("238")
	white := lipgloss.Color("255")

	return Theme{
		Header: lipgloss.NewStyle().
			Foreground(white).
			Background(lipgloss.Color("236")).
			Padding(0, 1),
		HeaderBrand: lipgloss.NewStyle().
			Bold(true).
			Foreground(cyan),
		HeaderMeta: lipgloss.NewStyle().
			Foreground(lipgloss.Color("250")),
		Footer: lipgloss.NewStyle().
			Foreground(lipgloss.Color("248")).
			Background(lipgloss.Color("235")).
			Padding(0, 1),
		FooterKey: lipgloss.NewStyle().
			Bold(true).
			Foreground(cyan),
		FooterDesc: lipgloss.NewStyle().
			Foreground(lipgloss.Color("248")),
		PaneActive: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(cyan).
			Padding(0, 1),
		PaneInactive: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(darkGray).
			Padding(0, 1),
		PaneTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("250")),
		PaneTitleFocus: lipgloss.NewStyle().
			Bold(true).
			Foreground(cyan),
		ItemSelected: lipgloss.NewStyle().
			Bold(true).
			Foreground(white).
			Background(lipgloss.Color("24")),
		ItemNormal: lipgloss.NewStyle().
			Foreground(lipgloss.Color("252")),
		ItemMuted: lipgloss.NewStyle().
			Foreground(gray),
		TabActive: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("16")).
			Background(cyan).
			Padding(0, 1),
		TabInactive: lipgloss.NewStyle().
			Foreground(lipgloss.Color("250")).
			Background(lipgloss.Color("237")).
			Padding(0, 1),
		BadgeOK: lipgloss.NewStyle().
			Bold(true).
			Foreground(green),
		BadgeWarn: lipgloss.NewStyle().
			Bold(true).
			Foreground(yellow),
		BadgeErr: lipgloss.NewStyle().
			Bold(true).
			Foreground(red),
		BadgeRun: lipgloss.NewStyle().
			Bold(true).
			Foreground(blue),
		BadgeMuted: lipgloss.NewStyle().
			Foreground(gray),
		ActionBar: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), true, false, false, false).
			BorderForeground(darkGray).
			Foreground(lipgloss.Color("252")).
			PaddingTop(0),
		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(cyan).
			Padding(1, 2),
		ErrorText: lipgloss.NewStyle().
			Bold(true).
			Foreground(red),
		SuccessText: lipgloss.NewStyle().
			Bold(true).
			Foreground(green),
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

// FormatKeyHint renders a [key] description pair for footer/action bars.
func (t Theme) FormatKeyHint(key, desc string) string {
	return fmt.Sprintf("%s %s", t.FooterKey.Render("["+key+"]"), t.FooterDesc.Render(desc))
}
