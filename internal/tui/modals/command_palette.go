package modals

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"bitrail/internal/tui/panes"
)

// PaletteCommand represents a single executable action in the Ctrl+K Command Palette.
type PaletteCommand struct {
	ID       string
	Category string
	Title    string
	Shortcut string
}

// CommandPaletteModal implements the Atelier Noir Ctrl+K Command Palette.
type CommandPaletteModal struct {
	Open bool

	Input    textinput.Model
	All      []PaletteCommand
	Filtered []PaletteCommand
	Selected int

	width int
}

// DefaultPaletteCommands returns the standard BitRail TUI actions exposed via Ctrl+K.
func DefaultPaletteCommands() []PaletteCommand {
	return []PaletteCommand{
		{ID: "new_demand", Category: "FSM", Title: "Nova Demanda (@projeto ...)", Shortcut: "n"},
		{ID: "resume_demand", Category: "FSM", Title: "Retomar Demanda Selecionada", Shortcut: "r"},
		{ID: "followup_demand", Category: "FSM", Title: "Ajuste Pós-Entrega (follow-up) da Demanda DONE", Shortcut: "f"},
		{ID: "cancel_run", Category: "FSM", Title: "Cancelar Run Selecionada", Shortcut: "^C"},
		{ID: "new_project", Category: "Repos", Title: "Adicionar Projeto em projects.yaml", Shortcut: "a"},
		{ID: "toggle_sidebar", Category: "View", Title: "Alternar Sidebar (Zoom / Foco)", Shortcut: "b"},
		{ID: "failure_actions", Category: "FSM", Title: "Falhas: Copiar Comando / Abrir Arquivo (Diff & PR)", Shortcut: "c"},
		{ID: "tab_summary", Category: "Abas", Title: "Ir para Aba: Resumo", Shortcut: "[ / ]"},
		{ID: "tab_questions", Category: "Abas", Title: "Ir para Aba: Perguntas", Shortcut: "[ / ]"},
		{ID: "tab_spec", Category: "Abas", Title: "Ir para Aba: Spec", Shortcut: "[ / ]"},
		{ID: "tab_logs", Category: "Abas", Title: "Ir para Aba: Logs -p", Shortcut: "[ / ]"},
		{ID: "tab_diff", Category: "Abas", Title: "Ir para Aba: Diff & PR", Shortcut: "[ / ]"},
		{ID: "focus_demands", Category: "Painel", Title: "Focar [1] Demandas", Shortcut: "1"},
		{ID: "focus_projects", Category: "Painel", Title: "Focar [2] Projetos (@)", Shortcut: "2"},
		{ID: "focus_agents", Category: "Painel", Title: "Focar [3] Agentes & Modelos", Shortcut: "3"},
		{ID: "reload", Category: "System", Title: "Recarregar ~/.bitrail/ do disco", Shortcut: "R"},
		{ID: "help", Category: "System", Title: "Abrir Ajuda & Atalhos", Shortcut: "?"},
	}
}

// NewCommandPalette creates an initialized CommandPaletteModal.
func NewCommandPalette() *CommandPaletteModal {
	ti := textinput.New()
	ti.Placeholder = "Digite um comando ou ação do BitRail..."
	ti.CharLimit = 120
	ti.Width = 58

	all := DefaultPaletteCommands()
	return &CommandPaletteModal{
		Input:    ti,
		All:      all,
		Filtered: append([]PaletteCommand(nil), all...),
		width:    68,
	}
}

// Show opens the palette, resets the query, and focuses the search input.
func (m *CommandPaletteModal) Show() tea.Cmd {
	m.Open = true
	m.Input.SetValue("")
	m.Selected = 0
	m.applyFilter()
	return m.Input.Focus()
}

// Hide closes the palette and blurs the input.
func (m *CommandPaletteModal) Hide() {
	m.Open = false
	m.Input.Blur()
}

// SetWidth updates modal width based on terminal dimensions.
func (m *CommandPaletteModal) SetWidth(termWidth int) {
	w := termWidth - 14
	if w > 76 {
		w = 76
	}
	if w < 44 {
		w = 44
	}
	m.width = w
	m.Input.Width = max(20, w-8)
}

// Update handles keyboard input while the palette is open.
// Returns the chosen command ID (if confirmed) and an optional tea.Cmd.
func (m *CommandPaletteModal) Update(msg tea.KeyMsg) (string, tea.Cmd) {
	if !m.Open {
		return "", nil
	}

	switch msg.String() {
	case "esc", "ctrl+k":
		m.Hide()
		return "", nil
	case "up", "ctrl+p":
		if len(m.Filtered) > 0 {
			m.Selected = (m.Selected - 1 + len(m.Filtered)) % len(m.Filtered)
		}
		return "", nil
	case "down", "ctrl+n":
		if len(m.Filtered) > 0 {
			m.Selected = (m.Selected + 1) % len(m.Filtered)
		}
		return "", nil
	case "enter":
		if len(m.Filtered) > 0 && m.Selected >= 0 && m.Selected < len(m.Filtered) {
			id := m.Filtered[m.Selected].ID
			m.Hide()
			return id, nil
		}
		return "", nil
	}

	var cmd tea.Cmd
	m.Input, cmd = m.Input.Update(msg)
	m.applyFilter()
	return "", cmd
}

func (m *CommandPaletteModal) applyFilter() {
	q := strings.ToLower(strings.TrimSpace(m.Input.Value()))
	if q == "" {
		m.Filtered = append(m.Filtered[:0], m.All...)
		if m.Selected >= len(m.Filtered) {
			m.Selected = 0
		}
		return
	}

	tokens := strings.Fields(q)
	out := make([]PaletteCommand, 0, len(m.All))
	for _, c := range m.All {
		haystack := strings.ToLower(c.Category + " " + c.Title + " " + c.Shortcut + " " + c.ID)
		matched := true
		for _, tok := range tokens {
			if !strings.Contains(haystack, tok) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, c)
		}
	}
	m.Filtered = out
	if m.Selected >= len(m.Filtered) {
		m.Selected = 0
	}
}

// View renders the centered Atelier Noir Command Palette.
func (m *CommandPaletteModal) View(theme panes.Theme) string {
	innerW := max(24, m.width-6)
	var b strings.Builder

	header := theme.PaneTitleFocus.Render("⌘ Command Palette") + "  " + theme.ItemMuted.Render("BitRail")
	b.WriteString(header + "\n\n")
	b.WriteString(m.Input.View() + "\n")
	b.WriteString(theme.Divider.Render(strings.Repeat("─", innerW)) + "\n")

	if len(m.Filtered) == 0 {
		b.WriteString(theme.ItemMuted.Render("  Nenhum comando encontrado.") + "\n")
	} else {
		const maxShow = 9
		start := 0
		if len(m.Filtered) > maxShow && m.Selected >= maxShow {
			start = m.Selected - maxShow + 1
		}
		end := start + maxShow
		if end > len(m.Filtered) {
			end = len(m.Filtered)
		}

		for i := start; i < end; i++ {
			c := m.Filtered[i]
			cat := fmt.Sprintf("%-6s", c.Category)
			shortcut := "[" + c.Shortcut + "]"
			titleMax := max(10, innerW-len(cat)-len(shortcut)-7)
			title := panes.Truncate(c.Title, titleMax)

			if i == m.Selected {
				bar := theme.AccentBar.Render("▎")
				row := fmt.Sprintf(" %s  %-*s  %s", cat, titleMax, title, shortcut)
				b.WriteString(bar + theme.ItemSelected.Width(max(10, innerW-1)).Render(panes.Truncate(row, max(10, innerW-1))) + "\n")
			} else {
				left := "  " + theme.ItemMuted.Render(cat) + "  " + theme.ItemNormal.Render(title)
				right := theme.FooterKey.Render(shortcut)
				gap := max(1, innerW-lipgloss.Width(left)-lipgloss.Width(right))
				b.WriteString(left + strings.Repeat(" ", gap) + right + "\n")
			}
		}
	}

	b.WriteByte('\n')
	b.WriteString(lipgloss.JoinHorizontal(
		lipgloss.Left,
		theme.FormatKeyHint("↑/↓", "Navegar"),
		"  ",
		theme.FormatKeyHint("Enter", "Executar"),
		"  ",
		theme.FormatKeyHint("Esc", "Fechar"),
	))

	return theme.RenderModal(m.width, b.String())
}
