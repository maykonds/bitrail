package modals

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestResumeModalQuickEnterAndCtrlS(t *testing.T) {
	m := NewResumeModal()
	m.Show("run1", "ESCALATED")
	if res, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); res == nil || res.RunID != "run1" || res.Instructions != "" || m.Open {
		t.Fatalf("Enter on empty box must resume without instructions: %+v", res)
	}

	m.Show("run1", "ESCALATED")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("fix path")})
	if res, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); res != nil {
		t.Fatal("Enter with text must insert a newline, not submit")
	}
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if res == nil || res.Instructions != "fix path" {
		t.Fatalf("Ctrl+S must submit trimmed instructions, got %+v", res)
	}

	m.Show("run1", "ERROR")
	if res, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc}); res != nil || m.Open {
		t.Fatal("Esc must cancel")
	}
}
