package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"bitrail/internal/core/bus"
	"bitrail/internal/core/engine"
	"bitrail/internal/core/repo"
	"bitrail/internal/store"
)

func TestThinClientPreviewAndOneKeyOverride(t *testing.T) {
	repoDir := t.TempDir()
	cfg := repo.DefaultConfig("billing", []string{"go"})
	cfg.Project.Legacy = true
	cfg.Gates.Commands = []repo.GateCommand{{Name: "test", Cmd: "go test ./..."}}
	if err := repo.SaveRepoConfig(repoDir, cfg); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repoDir, "AGENTS.md"), []byte("# billing\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(repoDir, ".bitrail", "memory"), 0o755)

	st, err := store.Open(filepath.Join(t.TempDir(), "tui.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	gcfg, _ := repo.LoadGlobalConfig("/nonexistent")
	gcfg.Projects["billing"] = repoDir

	evBus := bus.New()
	defer evBus.Close()
	cp, err := engine.New(engine.Options{
		GlobalConfig: gcfg,
		Store:        st,
		Bus:          evBus,
		LogsDir:      t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	app := NewApp(cp)
	defer app.unsub()

	app.input.SetValue("@billing corrija log de erro")
	app.refreshPreview()
	view1 := app.View()
	if !strings.Contains(view1, "[auto: plan | legacy-map + blind-critic + gates + mem-sync | worktree]") {
		t.Fatalf("expected auto legacy plan summary in TUI view, got:\n%s", view1)
	}

	// 1-key override: Ctrl+L forces fast lane, Ctrl+B disables blind-critic.
	_, _ = app.Update(tea.KeyMsg{Type: tea.KeyCtrlL})
	_, _ = app.Update(tea.KeyMsg{Type: tea.KeyCtrlB})
	view2 := app.View()
	if !strings.Contains(view2, "[override: fast |") || strings.Contains(view2, "blind-critic") {
		t.Fatalf("expected 1-key override fast without blind-critic, got:\n%s", view2)
	}

	// Help key palette must NEVER be hidden even when an error status is shown.
	app.statusMsg = "Attach error: simulated error"
	app.statusIsErr = true
	viewErr := app.View()
	if !strings.Contains(viewErr, "simulated error") || !strings.Contains(viewErr, "Enter Attach/Resume") || !strings.Contains(viewErr, "q Sair") {
		t.Fatalf("expected both error status AND persistent help palette, got:\n%s", viewErr)
	}

	app.width, app.height = 80, 24
	app.demands = []*store.Demand{{ID: "20261230-170443-b92a", Projects: []string{"demo"}, Lane: "plan", Phase: store.PhaseExecuting, NeedsInput: true, ErrorMsg: strings.Repeat("á界", 200)}}
	view := app.View()
	if !strings.Contains(view, "waiting_input [INPUT]") || !strings.Contains(view, "confiança") || !utf8.ValidString(view) || lipgloss.Width(view) > 80 || lipgloss.Height(view) > 24 {
		t.Fatalf("invalid waiting frame: %s", view)
	}
	app.demands[0].Phase = store.PhaseBlocked
	if view := app.View(); strings.Contains(view, "[INPUT]") || !strings.Contains(view, "[REVISAR]") {
		t.Fatalf("wrong blocked prompt: %s", view)
	}
}

func TestDemandDeleteConfirmation(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "tui-del.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.CreateDemand(ctx, &store.Demand{
		ID:       "dem-del-1",
		Prompt:   "@api fix",
		Projects: []string{"api"},
		Lane:     "fast",
		Agent:    "claude",
		Phase:    store.PhaseDone,
	}); err != nil {
		t.Fatal(err)
	}

	gcfg, _ := repo.LoadGlobalConfig("/nonexistent")
	evBus := bus.New()
	defer evBus.Close()
	cp, err := engine.New(engine.Options{
		GlobalConfig: gcfg,
		Store:        st,
		Bus:          evBus,
		LogsDir:      t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	app := NewApp(cp)
	defer app.unsub()
	app.focus = focusDemands
	app.input.Blur()

	// Press 'd' to arm confirmation, then cancel with 'n'.
	_, _ = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if app.pendingDelete != "dem-del-1" || !strings.Contains(app.statusMsg, "Remover demanda @api?") {
		t.Fatalf("expected pending delete prompt, got pending=%q msg=%q", app.pendingDelete, app.statusMsg)
	}
	_, _ = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if app.pendingDelete != "" || app.statusMsg != "Remoção cancelada." || len(app.demands) != 1 {
		t.Fatalf("expected cancelled delete, got pending=%q msg=%q len=%d", app.pendingDelete, app.statusMsg, len(app.demands))
	}

	// Press 'd' then 'y' to confirm deletion.
	_, _ = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	_, _ = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if app.pendingDelete != "" || app.statusMsg != "Demanda removida." || len(app.demands) != 0 {
		t.Fatalf("expected deleted demand, got pending=%q msg=%q len=%d", app.pendingDelete, app.statusMsg, len(app.demands))
	}
}
