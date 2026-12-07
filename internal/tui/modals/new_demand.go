package modals

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"bitrail/internal/config"
	"bitrail/internal/preflight"
	"bitrail/internal/tui/panes"
)

// NewDemandResult is emitted when the user submits the New Demand modal.
type NewDemandResult struct {
	Prompt        string
	AgentOverride string
	Profile       string
}

// ProjectChoice represents a registered project available for @ autocomplete.
type ProjectChoice struct {
	ID          string
	DisplayName string
	Stack       string
}

// NewDemandModal implements the [n] Nova Demanda modal with real-time @project
// autocomplete and optional agent override.
type NewDemandModal struct {
	Open bool

	Input      textinput.Model
	Projects   []ProjectChoice
	Agents     []string // "" means default active_agent
	AgentIdx   int
	Profiles   []string
	ProfileIdx int

	DefaultAgent string
	Suggestions  []ProjectChoice
	SuggestIdx   int
	ErrorMsg     string

	width int
}

// NewDemand creates an initialized NewDemandModal.
func NewDemand(pf *config.ProjectsFile, cfg *config.Config) *NewDemandModal {
	ti := textinput.New()
	ti.Placeholder = "@projeto descreva a demanda (Tab completa @projeto)"
	ti.CharLimit = 1000
	ti.Width = 64

	m := &NewDemandModal{
		Input:    ti,
		Profiles: []string{"standard", "fast", "inspect", "strict"},
		width:    72,
	}
	m.RefreshOptions(pf, cfg)
	return m
}

// RefreshOptions reloads registered projects and available agents from config.
func (m *NewDemandModal) RefreshOptions(pf *config.ProjectsFile, cfg *config.Config) {
	m.Projects = nil
	if pf != nil {
		ids := make([]string, 0, len(pf.Projects))
		for id := range pf.Projects {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			p := pf.Projects[id]
			m.Projects = append(m.Projects, ProjectChoice{
				ID:          id,
				DisplayName: p.DisplayName,
				Stack:       p.Stack,
			})
		}
	}

	m.Agents = []string{""}
	if cfg != nil {
		m.DefaultAgent = cfg.ActiveAgent
		names := make([]string, 0, len(cfg.Agents))
		for name := range cfg.Agents {
			names = append(names, name)
		}
		sort.Strings(names)
		m.Agents = append(m.Agents, names...)
	}
	if m.AgentIdx >= len(m.Agents) {
		m.AgentIdx = 0
	}
}

// Show opens the modal, resets its input, and focuses the prompt field.
func (m *NewDemandModal) Show(prefill string) tea.Cmd {
	m.Open = true
	m.ErrorMsg = ""
	m.AgentIdx = 0
	m.ProfileIdx = 0
	m.Input.SetValue(prefill)
	m.Input.CursorEnd()
	m.updateSuggestions()
	return m.Input.Focus()
}

// Hide closes the modal and blurs the input.
func (m *NewDemandModal) Hide() {
	m.Open = false
	m.ErrorMsg = ""
	m.Suggestions = nil
	m.SuggestIdx = 0
	m.Input.Blur()
}

// SetWidth updates modal width based on terminal dimensions.
func (m *NewDemandModal) SetWidth(termWidth int) {
	w := termWidth - 10
	if w > 84 {
		w = 84
	}
	if w < 44 {
		w = 44
	}
	m.width = w
	m.Input.Width = w - 8
}

// SelectedAgentOverride returns "" for default or the chosen agent override name.
func (m *NewDemandModal) SelectedAgentOverride() string {
	if m.AgentIdx <= 0 || m.AgentIdx >= len(m.Agents) {
		return ""
	}
	return m.Agents[m.AgentIdx]
}

// SelectedProfile returns the chosen execution profile ("standard" by default).
func (m *NewDemandModal) SelectedProfile() string {
	if len(m.Profiles) == 0 || m.ProfileIdx < 0 || m.ProfileIdx >= len(m.Profiles) {
		return "standard"
	}
	return m.Profiles[m.ProfileIdx]
}

// Update processes keyboard events while the modal is open.
// Returns (submittedResult, cmd).
func (m *NewDemandModal) Update(msg tea.KeyMsg) (*NewDemandResult, tea.Cmd) {
	if !m.Open {
		return nil, nil
	}

	switch msg.String() {
	case "esc":
		m.Hide()
		return nil, nil

	case "ctrl+a", "f2":
		if len(m.Agents) > 0 {
			m.AgentIdx = (m.AgentIdx + 1) % len(m.Agents)
		}
		return nil, nil

	case "ctrl+p", "f3":
		if len(m.Profiles) > 0 {
			m.ProfileIdx = (m.ProfileIdx + 1) % len(m.Profiles)
		}
		return nil, nil

	case "up":
		if len(m.Suggestions) > 0 {
			m.SuggestIdx = (m.SuggestIdx - 1 + len(m.Suggestions)) % len(m.Suggestions)
			return nil, nil
		}

	case "down":
		if len(m.Suggestions) > 0 {
			m.SuggestIdx = (m.SuggestIdx + 1) % len(m.Suggestions)
			return nil, nil
		}

	case "tab":
		if len(m.Suggestions) > 0 {
			m.applySuggestion(m.Suggestions[m.SuggestIdx].ID)
			return nil, nil
		}
		return nil, nil

	case "enter":
		prompt := strings.TrimSpace(m.Input.Value())
		if prompt == "" {
			m.ErrorMsg = "Informe o prompt da demanda (ex: @projeto ajustar endpoint)."
			return nil, nil
		}
		mentions := preflight.ParseProjectMentions(prompt)
		if len(mentions) == 0 {
			m.ErrorMsg = "Mencione pelo menos um @projeto registrado."
			return nil, nil
		}
		known := make(map[string]struct{}, len(m.Projects))
		for _, p := range m.Projects {
			known[p.ID] = struct{}{}
		}
		for _, id := range mentions {
			if _, ok := known[id]; !ok {
				m.ErrorMsg = fmt.Sprintf("Projeto @%s não encontrado em projects.yaml.", id)
				return nil, nil
			}
		}
		res := &NewDemandResult{
			Prompt:        prompt,
			AgentOverride: m.SelectedAgentOverride(),
			Profile:       m.SelectedProfile(),
		}
		m.Hide()
		return res, nil
	}

	var cmd tea.Cmd
	m.Input, cmd = m.Input.Update(msg)
	m.ErrorMsg = ""
	m.updateSuggestions()
	return nil, cmd
}

// activeAtToken returns the start rune index of the active @mention token and its lowercase prefix.
// ok is false when the cursor is not currently inside an @mention token.
func activeAtToken(value string, cursor int) (startIdx int, prefix string, ok bool) {
	runes := []rune(value)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}
	// Walk backwards from cursor until whitespace or start of string.
	i := cursor
	for i > 0 && runes[i-1] != ' ' && runes[i-1] != '\t' && runes[i-1] != '\n' {
		i--
	}
	if i >= cursor || runes[i] != '@' {
		return 0, "", false
	}
	return i, strings.ToLower(string(runes[i+1 : cursor])), true
}

func (m *NewDemandModal) updateSuggestions() {
	_, prefix, ok := activeAtToken(m.Input.Value(), m.Input.Position())
	if !ok {
		m.Suggestions = nil
		m.SuggestIdx = 0
		return
	}
	matches := make([]ProjectChoice, 0, len(m.Projects))
	for _, p := range m.Projects {
		if strings.HasPrefix(strings.ToLower(p.ID), prefix) {
			matches = append(matches, p)
		}
	}
	m.Suggestions = matches
	if m.SuggestIdx >= len(m.Suggestions) {
		m.SuggestIdx = 0
	}
}

func (m *NewDemandModal) applySuggestion(projectID string) {
	val := m.Input.Value()
	cursor := m.Input.Position()
	startIdx, _, ok := activeAtToken(val, cursor)
	if !ok {
		return
	}
	runes := []rune(val)
	replacement := "@" + projectID + " "
	next := string(runes[:startIdx]) + replacement + string(runes[cursor:])
	m.Input.SetValue(next)
	m.Input.SetCursor(startIdx + len([]rune(replacement)))
	m.updateSuggestions()
}

// View renders the centered modal dialog.
func (m *NewDemandModal) View(theme panes.Theme) string {
	var b strings.Builder
	b.WriteString(theme.PaneTitleFocus.Render("Nova Demanda"))
	b.WriteString("\n\n")
	b.WriteString("Prompt (mencione @projeto):\n")
	b.WriteString(m.Input.View() + "\n")

	if len(m.Suggestions) > 0 {
		b.WriteString("\n")
		b.WriteString(theme.ItemMuted.Render("Autocomplete @projeto (↑/↓ navegar, Tab completar):"))
		b.WriteByte('\n')
		maxShow := 6
		if len(m.Suggestions) < maxShow {
			maxShow = len(m.Suggestions)
		}
		for i := 0; i < maxShow; i++ {
			s := m.Suggestions[i]
			desc := "@" + s.ID
			if s.Stack != "" {
				desc += " (" + s.Stack + ")"
			}
			if s.DisplayName != "" {
				desc += " — " + s.DisplayName
			}
			line := "  " + desc
			if i == m.SuggestIdx {
				line = "▸ " + desc
				b.WriteString(theme.ItemSelected.Width(m.width-8).Render(panes.Truncate(line, m.width-8)) + "\n")
			} else {
				b.WriteString(theme.ItemNormal.Render(panes.Truncate(line, m.width-8)) + "\n")
			}
		}
	}

	b.WriteByte('\n')
	agentLabel := fmt.Sprintf("padrão (%s)", m.DefaultAgent)
	if ov := m.SelectedAgentOverride(); ov != "" {
		agentLabel = ov + " (override)"
	}
	b.WriteString(fmt.Sprintf("Agente: %s  %s\n", theme.BadgeRun.Render(agentLabel), theme.FormatKeyHint("Ctrl+A", "Trocar agente")))
	b.WriteString(fmt.Sprintf("Perfil: %s  %s\n", theme.BadgeRun.Render(m.SelectedProfile()), theme.FormatKeyHint("Ctrl+P", "Trocar perfil")))

	if m.ErrorMsg != "" {
		b.WriteByte('\n')
		b.WriteString(theme.ErrorText.Render("✗ "+m.ErrorMsg) + "\n")
	}

	b.WriteByte('\n')
	b.WriteString(lipgloss.JoinHorizontal(
		lipgloss.Left,
		theme.FormatKeyHint("Enter", "Iniciar FSM"),
		"  ",
		theme.FormatKeyHint("Tab", "Completar @"),
		"  ",
		theme.FormatKeyHint("Esc", "Cancelar"),
	))

	return theme.RenderModal(m.width, b.String())
}
