package modals

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"bitrail/internal/tui/panes"
)

// ResumeResult is emitted when the user confirms the [r] Retomar modal.
type ResumeResult struct {
	RunID        string
	Instructions string // "" = resume without operator instructions
	// Followup: the modal was opened with [f] on a DONE run; Instructions is the operator
	// feedback (never empty) that starts a post-delivery follow-up run (M23).
	Followup bool
}

// ResumeModal asks for optional operator instructions before resuming a run. The
// instructions are injected into every Executor prompt of the resumed session.
type ResumeModal struct {
	Open  bool
	RunID string
	State string
	Input textarea.Model
	width int
	// Retry is the post-escalation variant: it shows what still fails and asks whether to
	// try again now (one more operator-approved FIX_PASS). Esc dismisses.
	Retry   bool
	Summary []string
	// Followup is the [f] Ajuste variant: feedback about a delivered (DONE) run is required.
	Followup bool
}

// NewResumeModal creates an initialized ResumeModal.
func NewResumeModal() *ResumeModal {
	ta := textarea.New()
	ta.Placeholder = resumePlaceholder
	ta.ShowLineNumbers = false
	ta.CharLimit = 4000
	ta.SetWidth(64)
	ta.SetHeight(5)
	return &ResumeModal{Input: ta, width: 72}
}

// Show opens the modal for runID with an empty instructions box.
func (m *ResumeModal) Show(runID, state string) tea.Cmd {
	m.Open = true
	m.RunID = runID
	m.State = state
	m.Retry, m.Summary, m.Followup = false, nil, false
	m.Input.Placeholder = resumePlaceholder
	m.Input.Reset()
	return m.Input.Focus()
}

const (
	resumePlaceholder   = "Opcional: instruções ao Executor (ex.: altere o path do plugin no pubspec.yaml para absoluto)"
	followupPlaceholder = "Obrigatório: o que falhou ao testar / o que ajustar (cole erro, passos de reprodução, valor esperado)"
)

// ShowFollowup opens the [f] Ajuste variant for a DONE run: the text is the operator feedback
// that the follow-up triage turns into surgical items.
func (m *ResumeModal) ShowFollowup(runID, state string) tea.Cmd {
	cmd := m.Show(runID, state)
	m.Followup = true
	m.Input.Placeholder = followupPlaceholder
	return cmd
}

// ShowRetry opens the modal right after a run escalated, listing what still fails.
func (m *ResumeModal) ShowRetry(runID, state string, summary []string) tea.Cmd {
	cmd := m.Show(runID, state)
	m.Retry, m.Summary = true, summary
	return cmd
}

// Hide closes the modal.
func (m *ResumeModal) Hide() {
	m.Open = false
	m.Input.Blur()
}

// SetWidth adapts the modal to the terminal width.
func (m *ResumeModal) SetWidth(termWidth int) {
	w := termWidth - 8
	if w > 84 {
		w = 84
	}
	if w < 40 {
		w = 40
	}
	m.width = w
	m.Input.SetWidth(w - 6)
}

// Update handles keys: Ctrl+S confirms, Enter confirms when the box is empty (quick resume)
// and otherwise inserts a newline, Esc cancels.
func (m *ResumeModal) Update(msg tea.KeyMsg) (*ResumeResult, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.Hide()
		return nil, nil
	case "ctrl+s":
		if m.Followup && strings.TrimSpace(m.Input.Value()) == "" {
			return nil, nil // feedback is required for a follow-up
		}
		return m.confirm(), nil
	case "enter":
		if !m.Followup && strings.TrimSpace(m.Input.Value()) == "" {
			return m.confirm(), nil
		}
	}
	var cmd tea.Cmd
	m.Input, cmd = m.Input.Update(msg)
	return nil, cmd
}

func (m *ResumeModal) confirm() *ResumeResult {
	res := &ResumeResult{RunID: m.RunID, Instructions: strings.TrimSpace(m.Input.Value()), Followup: m.Followup}
	m.Hide()
	return res
}

// View renders the modal.
func (m *ResumeModal) View(theme panes.Theme) string {
	var b strings.Builder
	title := "Retomar Demanda"
	if m.Followup {
		title = "Ajuste pós-entrega (follow-up)"
	} else if m.Retry {
		title = "Escalada após max_fix_passes — tentar novamente agora?"
	}
	b.WriteString(theme.PaneTitleFocus.Render(title))
	b.WriteString("\n\n")
	b.WriteString(theme.ItemMuted.Render(panes.Truncate(m.RunID+" ("+m.State+")", m.width-6)))
	b.WriteString("\n\n")
	if m.Retry && len(m.Summary) > 0 {
		const maxLines = 6
		b.WriteString("Ainda falhando:\n")
		for i, l := range m.Summary {
			if i == maxLines {
				b.WriteString(theme.ItemMuted.Render(fmt.Sprintf("… +%d (tecla c na aba Diff & PR)", len(m.Summary)-maxLines)) + "\n")
				break
			}
			b.WriteString(panes.Truncate(l, m.width-6) + "\n")
		}
		b.WriteString("\n")
	}
	if m.Followup {
		b.WriteString("Relato do teste (só estes itens serão triados e corrigidos, na mesma branch/PR):\n")
		b.WriteString(m.Input.View())
		b.WriteString("\n\n")
		b.WriteString(lipgloss.JoinHorizontal(
			lipgloss.Left,
			theme.FormatKeyHint("Ctrl+S", "Iniciar ajuste"),
			"  ",
			theme.FormatKeyHint("Esc", "Cancelar"),
		))
		return theme.RenderModal(m.width, b.String())
	}
	b.WriteString("Instruções para o Executor (opcional — salvas em resume-notes.md):\n")
	b.WriteString(m.Input.View())
	b.WriteString("\n\n")
	b.WriteString(lipgloss.JoinHorizontal(
		lipgloss.Left,
		theme.FormatKeyHint("Ctrl+S", "Retomar"),
		"  ",
		theme.FormatKeyHint("Enter (vazio)", "Retomar sem instruções"),
		"  ",
		theme.FormatKeyHint("Esc", "Cancelar"),
	))
	return theme.RenderModal(m.width, b.String())
}
