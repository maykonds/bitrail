package modals

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/config"
	"bitrail/internal/tui/panes"
)

func TestNewDemandAutocompleteAndAgentOverride(t *testing.T) {
	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"api-gateway": {DisplayName: "API Gateway", Path: "/tmp/api", Stack: "go"},
			"api-billing": {DisplayName: "Billing API", Path: "/tmp/billing", Stack: "go"},
			"web-app":     {DisplayName: "Web App", Path: "/tmp/web", Stack: "ts"},
		},
	}
	cfg := &config.Config{
		SchemaVersion: 1,
		ActiveAgent:   "claude",
		Agents: map[string]config.AgentConfig{
			"claude": {Enabled: true, Binary: "claude", Models: config.AgentModelsConfig{Orchestrator: "opus", Executor: "sonnet"}},
			"agy":    {Enabled: true, Binary: "agy", Models: config.AgentModelsConfig{Orchestrator: "neon", Executor: "hydrogen"}},
		},
	}

	m := NewDemand(pf, cfg)
	m.Show("")

	// Type "@api"
	for _, r := range "@api" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if len(m.Suggestions) != 2 {
		t.Fatalf("expected 2 autocomplete suggestions for @api, got %d", len(m.Suggestions))
	}
	if m.Suggestions[0].ID != "api-billing" || m.Suggestions[1].ID != "api-gateway" {
		t.Fatalf("unexpected sorted suggestions: %+v", m.Suggestions)
	}

	// Move down to api-gateway and accept with Tab
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := m.Input.Value(); got != "@api-gateway " {
		t.Fatalf("expected '@api-gateway ', got %q", got)
	}

	// Type demand text
	for _, r := range "corrigir timeout" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}

	// Cycle agent override with Ctrl+A (default -> agy)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlA})
	if ov := m.SelectedAgentOverride(); ov != "agy" {
		t.Fatalf("expected agent override 'agy', got %q", ov)
	}

	// Verify view renders without panicking
	view := m.View(panes.DefaultTheme())
	if !strings.Contains(view, "Nova Demanda") || !strings.Contains(view, "agy") {
		t.Fatalf("expected modal view to contain title and override agent, got:\n%s", view)
	}

	// Submit with Enter
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if res == nil {
		t.Fatalf("expected non-nil NewDemandResult on Enter, error=%q", m.ErrorMsg)
	}
	if res.Prompt != "@api-gateway corrigir timeout" {
		t.Fatalf("unexpected prompt: %q", res.Prompt)
	}
	if res.AgentOverride != "agy" {
		t.Fatalf("unexpected agent override: %q", res.AgentOverride)
	}
	if m.Open {
		t.Fatalf("expected modal to close after submission")
	}
}

func TestNewDemandValidationErrors(t *testing.T) {
	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"demo": {Path: "/tmp/demo", Stack: "go"},
		},
	}
	cfg := &config.Config{
		SchemaVersion: 1,
		ActiveAgent:   "claude",
		Agents: map[string]config.AgentConfig{
			"claude": {Enabled: true, Binary: "claude", Models: config.AgentModelsConfig{Orchestrator: "opus", Executor: "sonnet"}},
		},
	}

	m := NewDemand(pf, cfg)
	m.Show("texto sem mencao")
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if res != nil || !m.Open || m.ErrorMsg == "" {
		t.Fatalf("expected validation error when no @project mentioned")
	}

	m.Show("@unknown ajustar algo")
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if res != nil || !m.Open || !strings.Contains(m.ErrorMsg, "@unknown") {
		t.Fatalf("expected unknown project error, got %q", m.ErrorMsg)
	}
}
