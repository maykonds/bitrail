package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"bitrail/internal/core/engine"
	"bitrail/internal/core/repo"
	"bitrail/internal/store"
)

func newSuggestionApp(t *testing.T) *App {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "preview.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, _ := repo.LoadGlobalConfig(filepath.Join(t.TempDir(), "config.json"))
	cfg.Projects = map[string]string{
		"api": "/code/api", "app": "/code/app", "billing": "/code/billing", "billing_api": "/code/billing_api",
		"docs": "/code/docs", "frontend": "/code/frontend", "web": "/code/" + strings.Repeat("á界", 60),
	}
	cp, err := engine.New(engine.Options{GlobalConfig: cfg, Store: st, LogsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	app := NewApp(cp)
	t.Cleanup(app.unsub)
	app.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return app
}

func typePrompt(a *App, text string) {
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)})
}

func TestProjectPreview(t *testing.T) {
	a := newSuggestionApp(t)
	a.demands = []*store.Demand{{ID: "d1"}, {ID: "d2"}}
	a.selectedIdx = 1
	typePrompt(a, "@")
	view := ansi.Strip(a.View())
	if !strings.Contains(view, "Projetos · 1/7") || !strings.Contains(view, "▸ @api") || !strings.Contains(view, "/code/api") || !strings.Contains(view, "Live Tail · d2") || strings.Contains(view, "Demandas Live") {
		t.Fatalf("missing contextual project list:\n%s", view)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyUp})
	view = ansi.Strip(a.View())
	if !strings.Contains(view, "▸ @web") || lipgloss.Width(view) > 80 || lipgloss.Height(view) > 24 {
		t.Fatalf("wrong scrolled view:\n%s", view)
	}
	typePrompt(a, "BI")
	view = ansi.Strip(a.View())
	if !strings.Contains(view, "▸ @billing") || strings.Contains(view, "@web") || strings.Contains(view, "unknown project") {
		t.Fatalf("filter: %s", view)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyDown})
	a.Update(tea.KeyMsg{Type: tea.KeyTab})
	if a.input.Value() != "@billing_api " || a.selectedIdx != 1 || a.focus != focusPrompt || !strings.Contains(a.View(), "Demandas Live") {
		t.Fatalf("lost selection or input: %q", a.input.Value())
	}
	typePrompt(a, "@api")
	if list := a.suggestions; list == nil || len(list.items) != 2 || list.items[0].token != "@api" || !list.exact() {
		t.Fatalf("want prefix before substring: %+v", list)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyTab})
	if a.input.Value() != "@billing_api @api " {
		t.Fatal(a.input.Value())
	}
}

func TestCommandPreviewAndCursor(t *testing.T) {
	a := newSuggestionApp(t)
	typePrompt(a, "ação @api /")
	view := ansi.Strip(a.View())
	for _, part := range []string{"Comandos do BitRail", "/br-spec", "Planejar", "/br-critic", "/br-ship", "/br-impact", "/br-specialize"} {
		if !strings.Contains(view, part) {
			t.Fatalf("missing %q: %s", part, view)
		}
	}
	a.Update(tea.KeyMsg{Type: tea.KeyUp})
	if !strings.Contains(ansi.Strip(a.View()), "▸ /br-init") {
		t.Fatal("last command not reachable")
	}
	typePrompt(a, "BR-I")
	a.Update(tea.KeyMsg{Type: tea.KeyDown})
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := a.input.Value(); got != "ação @api /br-init " {
		t.Fatalf("unexpected completion: %q", got)
	}
	if rows, err := a.cp.ListDemands(context.Background(), 1); err != nil || len(rows) != 0 {
		t.Fatal("completion should not submit")
	}
	typePrompt(a, "@billing-typo depois")
	for range len("typo depois") {
		a.Update(tea.KeyMsg{Type: tea.KeyLeft})
	}
	a.Update(tea.KeyMsg{Type: tea.KeyTab})
	typePrompt(a, "aqui ")
	if got := a.input.Value(); got != "ação @api /br-init @billing_api aqui depois" {
		t.Fatalf("cursor completion changed surrounding text: %q", got)
	}
}

func TestSuggestionDismissalAndNonMentions(t *testing.T) {
	a := newSuggestionApp(t)
	typePrompt(a, "alguém@example.com https://example.com /tmp/src")
	if a.suggestions != nil {
		t.Fatal("URL, email or path opened suggestions")
	}
	typePrompt(a, " @inexistente")
	if !strings.Contains(a.View(), "Nenhum projeto encontrado") {
		t.Fatal(a.View())
	}
	before := a.input.Value()
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.suggestions != nil || a.input.Value() != before {
		t.Fatal("Esc should dismiss without clearing")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyTab})
	if a.focus != focusDemands {
		t.Fatal("normal Tab focus broken")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyTab})
	typePrompt(a, " /br-xyz")
	if !strings.Contains(a.View(), "Nenhum comando") {
		t.Fatal(a.View())
	}
	a.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if a.suggestions != nil || a.input.Value() != "" {
		t.Fatal("stale suggestions")
	}
}

func TestSuggestionExactAliasAndShortTerminal(t *testing.T) {
	a := newSuggestionApp(t)
	a.cp.GlobalConfig().Projects["BILLING-API-client"] = "/other"
	typePrompt(a, "@billing-api")
	if list := a.suggestions; list == nil || !list.exact() || list.items[0].token != "@billing_api" {
		t.Fatalf("exact alias lost: %+v", list)
	}
	if a.handleSuggestionKey("enter") {
		t.Fatal("Enter on full alias should go to submit")
	}
	for _, h := range []int{8, 9, 12, 14, 15, 24} {
		a.Update(tea.WindowSizeMsg{Width: 80, Height: h})
		view := ansi.Strip(a.View())
		if lipgloss.Height(view) > h || lipgloss.Width(view) > 80 || !strings.Contains(view, "@billing-api") || !strings.Contains(view, "▸ @billing_api") {
			t.Fatalf("height %d: %s", h, view)
		}
	}
}
