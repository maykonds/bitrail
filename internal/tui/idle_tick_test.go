package tui

import (
	"testing"
)

func TestIdleTUISchedulesNoSpinnerTick(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)
	app := NewApp(Options{HomeDir: home, Config: cfg, ProjectsFile: pf, Store: st})
	if cmd := app.Init(); cmd != nil {
		t.Fatal("Init must not start the spinner without an active run")
	}
	_ = app.View()
	if _, cmd := app.Update(app.spinner.Tick()); cmd != nil {
		t.Fatal("a stray tick without an active run must not re-arm the spinner")
	}
}
