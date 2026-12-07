package modals

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"bitrail/internal/tui/panes"
)

// FailureItem is one Gate 1 check, scope violation or Blind Critic defect of a run.
type FailureItem struct {
	Label  string // one-line description shown in the list
	Copy   string // primary text copied by [c]/Enter (e.g. `cd <worktree> && <cmd>`)
	Output string // secondary text copied by [y] (check output tail / defect issue); "" = none
	File   string // absolute path opened by [o]; "" = none
	Line   int    // 1-based line for [o]; 0 = unknown
	Failed bool
}

// FailureAction is what the user picked in the modal.
type FailureAction struct {
	Kind string // "copy", "copy_output", "open"
	Item FailureItem
}

// FailureActionsModal lists the failures of the Diff & PR tab so their reproduction
// command / output can be copied or the referenced file opened in $EDITOR.
type FailureActionsModal struct {
	Open     bool
	Items    []FailureItem
	Selected int
	width    int
}

// NewFailureActionsModal creates an empty modal.
func NewFailureActionsModal() *FailureActionsModal { return &FailureActionsModal{width: 84} }

// Show opens the modal on items, preselecting the first failed one.
func (m *FailureActionsModal) Show(items []FailureItem) {
	m.Open = true
	m.Items = items
	m.Selected = 0
	for i, it := range items {
		if it.Failed {
			m.Selected = i
			break
		}
	}
}

// Hide closes the modal.
func (m *FailureActionsModal) Hide() { m.Open = false }

// SetWidth adapts the modal to the terminal width.
func (m *FailureActionsModal) SetWidth(termWidth int) {
	w := termWidth - 8
	if w > 110 {
		w = 110
	}
	if w < 44 {
		w = 44
	}
	m.width = w
}

// Update handles navigation and returns the chosen action (the modal stays open so several
// items can be copied in a row; Esc closes it).
func (m *FailureActionsModal) Update(msg tea.KeyMsg) *FailureAction {
	switch msg.String() {
	case "esc", "q":
		m.Hide()
	case "j", "down":
		if m.Selected < len(m.Items)-1 {
			m.Selected++
		}
	case "k", "up":
		if m.Selected > 0 {
			m.Selected--
		}
	case "enter", "c":
		return m.action("copy")
	case "y":
		return m.action("copy_output")
	case "o":
		return m.action("open")
	}
	return nil
}

func (m *FailureActionsModal) action(kind string) *FailureAction {
	if m.Selected < 0 || m.Selected >= len(m.Items) {
		return nil
	}
	return &FailureAction{Kind: kind, Item: m.Items[m.Selected]}
}

// View renders the modal.
func (m *FailureActionsModal) View(theme panes.Theme) string {
	inner := m.width - 6
	var b strings.Builder
	b.WriteString(theme.PaneTitleFocus.Render("Falhas — Copiar / Abrir"))
	b.WriteString("\n\n")
	if len(m.Items) == 0 {
		b.WriteString(theme.ItemMuted.Render("Nenhum check, violação ou defeito registrado nesta demanda.") + "\n")
	}
	for i, it := range m.Items {
		line := "  " + it.Label
		if i == m.Selected {
			line = "▸ " + it.Label
			b.WriteString(theme.ItemSelected.Width(inner).Render(panes.Truncate(line, inner)) + "\n")
			continue
		}
		style := theme.ItemNormal
		if it.Failed {
			style = theme.ErrorText
		}
		b.WriteString(style.Render(panes.Truncate(line, inner)) + "\n")
	}
	if m.Selected >= 0 && m.Selected < len(m.Items) {
		it := m.Items[m.Selected]
		b.WriteByte('\n')
		b.WriteString(theme.ItemMuted.Render(panes.Truncate("Copiar: "+it.Copy, inner)) + "\n")
		if it.File != "" {
			loc := it.File
			if it.Line > 0 {
				loc += ":" + strconv.Itoa(it.Line)
			}
			b.WriteString(theme.ItemMuted.Render(panes.Truncate("Abrir:  "+loc, inner)) + "\n")
		}
	}
	b.WriteByte('\n')
	b.WriteString(lipgloss.JoinHorizontal(
		lipgloss.Left,
		theme.FormatKeyHint("c/Enter", "Copiar comando"),
		"  ",
		theme.FormatKeyHint("y", "Copiar saída"),
		"  ",
		theme.FormatKeyHint("o", "Abrir no $EDITOR"),
		"  ",
		theme.FormatKeyHint("Esc", "Fechar"),
	))
	return theme.RenderModal(m.width, b.String())
}
