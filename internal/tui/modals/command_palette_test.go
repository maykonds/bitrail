package modals

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/tui/panes"
)

func TestCommandPaletteFilterNavigateAndExecute(t *testing.T) {
	m := NewCommandPalette()
	m.SetWidth(100)
	m.Show()
	if !m.Open {
		t.Fatal("expected palette to open")
	}

	// Filter for "logs"
	for _, r := range "logs" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if len(m.Filtered) != 1 || m.Filtered[0].ID != "tab_logs" {
		t.Fatalf("expected single match tab_logs, got %+v", m.Filtered)
	}

	view := m.View(panes.DefaultTheme())
	if !strings.Contains(view, "Command Palette") || !strings.Contains(view, "Logs -p") {
		t.Fatalf("expected rendered palette to show title and filtered command, got:\n%s", view)
	}

	id, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if id != "tab_logs" {
		t.Fatalf("expected executed command ID tab_logs, got %q", id)
	}
	if m.Open {
		t.Fatal("expected palette to close after execution")
	}
}

func TestCommandPaletteEscapeClosesWithoutAction(t *testing.T) {
	m := NewCommandPalette()
	m.Show()
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.Selected != 1 {
		t.Fatalf("expected Selected=1 after Down, got %d", m.Selected)
	}
	id, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if id != "" || m.Open {
		t.Fatalf("expected Esc to close without action, got id=%q open=%v", id, m.Open)
	}
}
