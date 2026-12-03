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

func TestResumeModalFollowupRequiresFeedback(t *testing.T) {
	m := NewResumeModal()
	m.ShowFollowup("run1", "DONE")
	if res, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); res != nil || !m.Open {
		t.Fatal("Enter on empty follow-up box must not submit")
	}
	if res, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS}); res != nil || !m.Open {
		t.Fatal("Ctrl+S without feedback must not start a follow-up")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("login retorna 500")})
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if res == nil || !res.Followup || res.Instructions != "login retorna 500" || m.Open {
		t.Fatalf("Ctrl+S must submit the follow-up feedback, got %+v", res)
	}
	m.Show("run1", "ERROR")
	if m.Followup {
		t.Fatal("Show must reset the follow-up variant")
	}
}
