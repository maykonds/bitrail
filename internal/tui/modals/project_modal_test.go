package modals

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/config"
	"bitrail/internal/tui/panes"
)

func TestCompleteDirectories(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"alpha", "alpha-api", "beta", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "alpha-file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	// Trailing separator lists non-hidden directories only.
	all := CompleteDirectories(root + string(os.PathSeparator))
	if len(all) != 3 {
		t.Fatalf("expected 3 non-hidden dirs, got %d: %v", len(all), all)
	}

	// Case-insensitive prefix match excludes files and non-matching dirs.
	pref := CompleteDirectories(filepath.Join(root, "ALP"))
	if len(pref) != 2 {
		t.Fatalf("expected 2 matches for ALP, got %d: %v", len(pref), pref)
	}
	if !strings.HasSuffix(pref[0], "alpha"+string(os.PathSeparator)) || !strings.HasSuffix(pref[1], "alpha-api"+string(os.PathSeparator)) {
		t.Fatalf("unexpected matches: %v", pref)
	}

	// Hidden directories appear when prefix starts with '.'.
	hidden := CompleteDirectories(filepath.Join(root, ".h"))
	if len(hidden) != 1 || !strings.HasSuffix(hidden[0], ".hidden"+string(os.PathSeparator)) {
		t.Fatalf("expected .hidden match, got %v", hidden)
	}
}

func TestProjectModalCreateWithDirectoryAutocomplete(t *testing.T) {
	root := t.TempDir()
	targetA := filepath.Join(root, "proj-a")
	targetB := filepath.Join(root, "proj-b")
	if err := os.MkdirAll(targetA, 0o755); err != nil {
		t.Fatalf("mkdir proj-a: %v", err)
	}
	if err := os.MkdirAll(targetB, 0o755); err != nil {
		t.Fatalf("mkdir proj-b: %v", err)
	}

	m := NewProjectModal()
	m.ShowCreate(&config.ProjectsFile{SchemaVersion: 1, Projects: map[string]config.ProjectConfig{}})

	// Type project ID and press Enter to advance to Path field.
	for _, r := range "meu-app" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.FocusIdx != fieldProjectPath {
		t.Fatalf("expected focus on path field (%d), got %d", fieldProjectPath, m.FocusIdx)
	}

	// Type partial path prefix and verify autocomplete suggestions.
	partial := filepath.Join(root, "proj-")
	for _, r := range partial {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if len(m.Suggestions) != 2 {
		t.Fatalf("expected 2 directory suggestions, got %d: %v", len(m.Suggestions), m.Suggestions)
	}

	// Move down to proj-b and accept with Tab.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if !strings.HasPrefix(m.PathInput.Value(), targetB) {
		t.Fatalf("expected completed path to start with %q, got %q", targetB, m.PathInput.Value())
	}

	// Render view to verify no panic and expected content.
	view := m.View(panes.DefaultTheme())
	if !strings.Contains(view, "Novo Projeto") {
		t.Fatalf("expected modal title in view")
	}

	// Save immediately with Ctrl+S.
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if res == nil {
		t.Fatalf("expected ProjectModalResult on Ctrl+S, err=%q", m.ErrorMsg)
	}
	if res.Mode != ProjectModeCreate || res.ID != "meu-app" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Config.Path != targetB {
		t.Fatalf("expected cleaned path %q, got %q", targetB, res.Config.Path)
	}
	if res.Config.DefaultBranch != "main" {
		t.Fatalf("expected default branch 'main', got %q", res.Config.DefaultBranch)
	}
	if m.Open {
		t.Fatalf("expected modal to close after save")
	}
}

func TestProjectModalEditPreservesExtraFieldsAndRename(t *testing.T) {
	dir := t.TempDir()
	existing := config.ProjectConfig{
		DisplayName:     "Old App",
		Path:            dir,
		Stack:           "go",
		DefaultBranch:   "develop",
		RelatedProjects: []string{"api"},
		Skills:          []string{"stacks/go.md"},
		KeyFiles:        []string{"go.mod"},
		Checks:          map[string]string{"test": "go test ./..."},
	}
	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects:      map[string]config.ProjectConfig{"old-app": existing},
	}

	m := NewProjectModal()
	m.ShowEdit("old-app", existing, pf)

	// Rename ID
	m.IDInput.SetValue("new-app")
	m.StackInput.SetValue("golang")

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if res == nil {
		t.Fatalf("expected edit result, err=%q", m.ErrorMsg)
	}
	if res.Mode != ProjectModeEdit || res.OriginalID != "old-app" || res.ID != "new-app" {
		t.Fatalf("unexpected edit result: %+v", res)
	}
	if res.Config.Stack != "golang" {
		t.Fatalf("expected stack 'golang', got %q", res.Config.Stack)
	}
	if res.Config.Checks["test"] != "go test ./..." || len(res.Config.KeyFiles) != 1 || len(res.Config.RelatedProjects) != 1 {
		t.Fatalf("expected extra ProjectConfig fields to be preserved, got %+v", res.Config)
	}
}

func TestProjectModalValidationErrors(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "not-a-dir.txt")
	if err := os.WriteFile(filePath, []byte("hi"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects:      map[string]config.ProjectConfig{"demo": {Path: dir}},
	}

	m := NewProjectModal()
	m.ShowCreate(pf)

	// Invalid ID with spaces
	m.IDInput.SetValue("bad id")
	m.PathInput.SetValue(dir)
	if res, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS}); res != nil || !m.Open || m.ErrorMsg == "" {
		t.Fatalf("expected error for invalid ID")
	}

	// Duplicate ID
	m.IDInput.SetValue("demo")
	if res, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS}); res != nil || !m.Open || !strings.Contains(m.ErrorMsg, "já existe") {
		t.Fatalf("expected duplicate ID error, got %q", m.ErrorMsg)
	}

	// Non-existent path
	m.IDInput.SetValue("valid-id")
	m.PathInput.SetValue(filepath.Join(dir, "does-not-exist"))
	if res, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS}); res != nil || !m.Open || !strings.Contains(m.ErrorMsg, "não encontrado") {
		t.Fatalf("expected missing directory error, got %q", m.ErrorMsg)
	}

	// File instead of directory
	m.PathInput.SetValue(filePath)
	if res, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS}); res != nil || !m.Open || !strings.Contains(m.ErrorMsg, "não é um diretório") {
		t.Fatalf("expected not-a-directory error, got %q", m.ErrorMsg)
	}
}

func TestDeleteProjectModal(t *testing.T) {
	m := NewDeleteProjectModal()
	m.Show("demo", "/tmp/demo")
	if view := m.View(panes.DefaultTheme()); !strings.Contains(view, "@demo") {
		t.Fatalf("expected project ID in delete modal view")
	}

	confirmed, handled := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if confirmed || !handled || m.Open {
		t.Fatalf("expected cancel on 'n', got confirmed=%v handled=%v open=%v", confirmed, handled, m.Open)
	}

	m.Show("demo", "/tmp/demo")
	confirmed, handled = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if !confirmed || !handled || m.Open {
		t.Fatalf("expected confirm on 'y', got confirmed=%v handled=%v open=%v", confirmed, handled, m.Open)
	}
}

func TestPathSuggestionsCacheDirectoryListingsPerSession(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"alpha", "beta"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m := NewProjectModal()
	m.ShowCreate(nil)
	m.PathInput.SetValue(root + string(os.PathSeparator))
	m.updatePathSuggestions()
	if len(m.Suggestions) != 2 {
		t.Fatalf("expected 2 suggestions, got %v", m.Suggestions)
	}
	// A directory created mid-session is not re-read on every keystroke (cached listing)...
	if err := os.MkdirAll(filepath.Join(root, "gamma"), 0o755); err != nil {
		t.Fatal(err)
	}
	m.PathInput.SetValue(root + string(os.PathSeparator))
	m.updatePathSuggestions()
	if len(m.Suggestions) != 2 {
		t.Fatalf("listing must be served from the per-session cache, got %v", m.Suggestions)
	}
	// ...and a new modal session sees fresh listings.
	m.Hide()
	m.ShowCreate(nil)
	m.PathInput.SetValue(root + string(os.PathSeparator))
	m.updatePathSuggestions()
	if len(m.Suggestions) != 3 {
		t.Fatalf("new session must re-read the directory, got %v", m.Suggestions)
	}
}
