package panes

import (
	"strings"
	"testing"

	"bitrail/internal/config"
	"bitrail/internal/store"
)

func TestDemandListNavigationAndSelection(t *testing.T) {
	var p DemandListPane
	if p.Current() != nil {
		t.Fatal("empty list must have no current item")
	}
	p.Move(1)
	if p.Selected != 0 {
		t.Fatalf("moving an empty list keeps cursor at 0, got %d", p.Selected)
	}

	p.Runs = []store.RunMeta{{RunID: "r1"}, {RunID: "r2"}, {RunID: "r3"}}
	p.Move(1)
	p.Move(5)
	if got := p.Current().RunID; got != "r3" {
		t.Fatalf("cursor must clamp at the last item, got %s", got)
	}
	p.Move(-10)
	if got := p.Current().RunID; got != "r1" {
		t.Fatalf("cursor must clamp at the first item, got %s", got)
	}

	cur := p.Current()
	cur.State = store.StateDone
	if p.Runs[0].State == store.StateDone {
		t.Fatal("Current must return a copy")
	}

	p.SelectByID("r2")
	if p.Selected != 1 {
		t.Fatalf("SelectByID r2 -> %d", p.Selected)
	}
	p.Selected = 7
	p.SelectByID("missing")
	if p.Selected != 2 {
		t.Fatalf("unknown id must clamp an out-of-range cursor to the last item, got %d", p.Selected)
	}
}

func TestDemandListSelectAtVisibleRow(t *testing.T) {
	p := DemandListPane{Runs: []store.RunMeta{{RunID: "a"}, {RunID: "b"}, {RunID: "c"}}}
	if !p.SelectAtVisibleRow(2, 30) || p.Current().RunID != "c" {
		t.Fatalf("click on row 2 must select c, got %+v", p.Current())
	}
	if p.SelectAtVisibleRow(-1, 30) || p.SelectAtVisibleRow(50, 30) {
		t.Fatal("clicks outside the list must be ignored")
	}
}

func TestProjectAndAgentListsFromConfig(t *testing.T) {
	var pp ProjectListPane
	pp.SetProjects(&config.ProjectsFile{Projects: map[string]config.ProjectConfig{
		"zeta": {Path: "/nonexistent/z"}, "alpha": {Path: "/nonexistent/a"}, "mid": {Path: "/nonexistent/m"},
	}})
	if got := pp.Current().ID; got != "alpha" {
		t.Fatalf("projects must be sorted by id, first=%s", got)
	}
	pp.Move(2)
	pp.SelectByID("mid")
	if pp.Current().ID != "mid" {
		t.Fatalf("SelectByID mid -> %s", pp.Current().ID)
	}
	pp.Selected = 2
	pp.SetProjects(&config.ProjectsFile{Projects: map[string]config.ProjectConfig{"only": {}}})
	if pp.Selected != 0 || pp.Current().ID != "only" {
		t.Fatalf("shrinking the list must clamp the cursor, got %d", pp.Selected)
	}
	pp.SetProjects(nil)
	if pp.Current() != nil || pp.Selected != 0 {
		t.Fatal("nil projects file must empty the list")
	}

	var ap AgentListPane
	ap.SetConfig(&config.Config{ActiveAgent: "codex", Agents: map[string]config.AgentConfig{"codex": {}, "agy": {}, "claude": {}}})
	var names []string
	for range ap.Items {
		names = append(names, ap.Current().Name)
		ap.Move(1)
	}
	if strings.Join(names, ",") != "agy,claude,codex" || ap.ActiveAgent != "codex" {
		t.Fatalf("agents = %v active=%s", names, ap.ActiveAgent)
	}
	ap.Move(1)
	if ap.Current().Name != "codex" {
		t.Fatal("agent cursor must clamp at the end")
	}
}

func TestQuestionOptionSelectionSpaceAndEnter(t *testing.T) {
	single := &QuestionDraft{SelectedOptions: map[int]bool{0: true}}
	single.Question.Type = "single_choice"
	single.OptionCursor = 1
	selectOption(single, true)
	if single.SelectedOptions[0] || !single.SelectedOptions[1] {
		t.Fatalf("single_choice must select exclusively: %v", single.SelectedOptions)
	}

	multi := &QuestionDraft{SelectedOptions: map[int]bool{}}
	multi.Question.Type = "multi_choice"
	multi.OptionCursor = 2
	selectOption(multi, true) // space toggles on
	selectOption(multi, true) // space toggles off
	if multi.SelectedOptions[2] {
		t.Fatal("space must toggle a multi_choice option")
	}
	multi.SelectedOptions = map[int]bool{}
	selectOption(multi, false) // enter selects the cursor when nothing is selected
	multi.OptionCursor = 0
	selectOption(multi, false) // ...but never adds to an existing selection
	if !multi.SelectedOptions[2] || multi.SelectedOptions[0] {
		t.Fatalf("enter on multi_choice: %v", multi.SelectedOptions)
	}
}
