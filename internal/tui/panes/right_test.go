package panes

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/contracts"
	"bitrail/internal/store"
)

func TestWrapTextWordAndLongToken(t *testing.T) {
	in := "Leia o arquivo D:\\Projects\\Documents\\Bill\\roadmap\\21_notas_mercado_comparacao_precos.md agora"
	wrapped := WrapText(in, 30)
	for _, line := range strings.Split(wrapped, "\n") {
		if len([]rune(line)) > 30 {
			t.Fatalf("expected every wrapped line <= 30 runes, got %d: %q", len([]rune(line)), line)
		}
	}
	if !strings.Contains(wrapped, "21_notas_mercado") {
		t.Fatalf("expected wrapped text to preserve full token content, got:\n%s", wrapped)
	}
}

func TestRightPaneWrapsSummaryAndSupportsHorizontalScroll(t *testing.T) {
	rp := NewRightPane()
	rp.Artifacts = RunArtifacts{
		Meta: &store.RunMeta{
			RunID:             "2026-11-29_01-long-run",
			State:             store.StateError,
			Projects:          []string{"bill"},
			Agent:             "agy",
			OrchestratorModel: "gemini-4-neon-medium",
			ExecutorModel:     "gemini-4-hydrogen-medium",
			Prompt:            "Leia o arquivo D:\\Projects\\Documents\\Bill\\roadmap\\21_notas_mercado_comparacao_precos.md para entender a solicitacao completa",
			Error:             "discovery: exit status 1",
		},
	}
	rp.SetSize(48, 20)
	view := rp.Viewport.View()
	if !strings.Contains(view, "Erro:") || !strings.Contains(view, "21_notas_") || !strings.Contains(view, "mercado_comparacao_precos.md") {
		t.Fatalf("expected wrapped prompt and error in summary viewport, got:\n%s", view)
	}

	// Horizontal scroll on wide content
	rp.Viewport.SetContent("ABCD" + strings.Repeat("0123456789", 10))
	before := rp.Viewport.View()
	handled, _, _ := rp.HandleInput(tea.KeyMsg{Type: tea.KeyRight})
	if !handled {
		t.Fatal("expected right key to be handled for horizontal scroll")
	}
	afterRight := rp.Viewport.View()
	if afterRight == before || strings.HasPrefix(afterRight, "ABCD") {
		t.Fatalf("expected horizontal scroll right to shift view, before=%q after=%q", before, afterRight)
	}
	handled, _, _ = rp.HandleInput(tea.KeyMsg{Type: tea.KeyLeft})
	if !handled {
		t.Fatal("expected left key to be handled for horizontal scroll")
	}
	if afterLeft := rp.Viewport.View(); afterLeft != before {
		t.Fatalf("expected horizontal scroll left to restore view, want=%q got=%q", before, afterLeft)
	}

	// Pressing 'h' at column 0 should fall through so App can focus left pane
	handled, _, _ = rp.HandleInput(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	if handled {
		t.Fatal("expected 'h' at column 0 to return handled=false for pane switching")
	}
}

func TestRightPaneAppendStreamTextAndRunLogIsolation(t *testing.T) {
	rp := NewRightPane()
	rp.SetSize(80, 20)
	rp.ResetLiveLogs("run-1")
	rp.AppendStreamText("[10:00:00] [discovery] ", "Hello ")
	rp.AppendStreamText("[10:00:00] [discovery] ", "world\nLine 2")
	if len(rp.LiveLogs()) != 2 {
		t.Fatalf("expected 2 merged stream lines, got %d: %#v", len(rp.LiveLogs()), rp.LiveLogs())
	}
	if rp.LiveLogs()[0] != "[10:00:00] [discovery] Hello world" {
		t.Fatalf("unexpected first merged stream line: %q", rp.LiveLogs()[0])
	}

	// Selecting another run should display its persisted RunLog instead of run-1 LiveLogs.
	rp.Artifacts = RunArtifacts{
		Meta:   &store.RunMeta{RunID: "run-2"},
		RunLog: "[2026-11-29T20:00:00Z] ERROR persisted log",
	}
	rp.SetTab(TabLogs)
	if !strings.Contains(rp.Viewport.View(), "ERROR persisted log") {
		t.Fatalf("expected run-2 persisted run.log, got:\n%s", rp.Viewport.View())
	}
}

func TestRightPaneMultiQuestionEnterAdvancesAndCtrlSGuard(t *testing.T) {
	rp := NewRightPane()
	rp.SetSize(90, 28)
	rp.InitQuestionsForm(&contracts.QuestionsReport{
		SchemaVersion: 1,
		RunID:         "run-q",
		Status:        "needs_clarification",
		Questions: []contracts.Question{
			{ID: "Q1", Project: "bill", Question: "Pergunta 1?", WhyItMatters: "Motivo 1", Type: "single_choice", Options: []string{"A", "B"}, Default: "A"},
			{ID: "Q2", Project: "bill", Question: "Pergunta 2?", WhyItMatters: "Motivo 2", Type: "single_choice", Options: []string{"C", "D"}, Default: "C"},
			{ID: "Q3", Project: "bill", Question: "Pergunta 3?", WhyItMatters: "Motivo 3", Type: "single_choice", Options: []string{"E", "F"}, Default: "E"},
		},
	})
	rp.SetTab(TabQuestions)

	// 1. Pressing Ctrl+S on Q1 when Q2/Q3 are unreviewed must NOT submit prematurely;
	// it confirms Q1 and advances to Q2 with a warning.
	handled, _, action := rp.HandleInput(tea.KeyMsg{Type: tea.KeyCtrlS})
	if !handled || action != "" {
		t.Fatalf("expected Ctrl+S guard to block premature submit, got handled=%v action=%q", handled, action)
	}
	if rp.QuestionIdx != 1 {
		t.Fatalf("expected jump to Q2 (idx 1), got idx %d", rp.QuestionIdx)
	}
	if view := rp.View(DefaultTheme(), 90, 28, true); !strings.Contains(view, "Faltam 2 pergunta") {
		t.Fatalf("expected warning banner for remaining questions, got:\n%s", view)
	}

	// 2. Pressing Enter on Q2 selects option under cursor, confirms Q2, and advances to Q3.
	rp.HandleInput(tea.KeyMsg{Type: tea.KeyDown})
	_, _, action = rp.HandleInput(tea.KeyMsg{Type: tea.KeyEnter})
	if action != "" || rp.QuestionIdx != 2 {
		t.Fatalf("expected Enter on Q2 to advance to Q3, got idx=%d action=%q", rp.QuestionIdx, action)
	}

	// 3. Pressing Enter on Q3 (last question) confirms Q3, then Ctrl+S submits all answers.
	_, _, action = rp.HandleInput(tea.KeyMsg{Type: tea.KeyEnter})
	if action != "" {
		t.Fatalf("expected Enter on last question to confirm without submitting, got %q", action)
	}
	_, _, action = rp.HandleInput(tea.KeyMsg{Type: tea.KeyCtrlS})
	if action != "answers" {
		t.Fatalf("expected Ctrl+S after confirming all questions to submit, got %q", action)
	}

	rep := rp.BuildAnswersReport("run-q")
	if len(rep.Answers) != 3 || len(rep.Answers[1].SelectedOptions) != 1 || rep.Answers[1].SelectedOptions[0] != "D" {
		t.Fatalf("expected Q2 answer 'D', got %+v", rep.Answers)
	}
}

func TestRightPaneBatchAssumptionsSpaceToggleAndOversizeSpecGuard(t *testing.T) {
	rp := NewRightPane()
	rp.SetSize(96, 30)
	qr := &contracts.QuestionsReport{
		SchemaVersion:    2,
		RunID:            "run-assump",
		Status:           "ready_for_spec",
		AffectedProjects: []string{"legacy"},
		Assumptions: []contracts.Assumption{
			{ID: "A1", Text: "Banco usa latin1", Confidence: contracts.ConfidenceMedium, Evidence: "db.ini"},
			{ID: "A2", Text: "Cron não roda aos domingos", Confidence: contracts.ConfidenceLow, Evidence: "sem crontab no repo"},
		},
	}
	if err := qr.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	rp.InitQuestionsForm(qr)
	rp.SetTab(TabQuestions)
	if !rp.QuestionsActive || !rp.InAssumptions {
		t.Fatalf("expected batch assumptions form active when 0 questions + assumptions exist")
	}

	// Move down to A2 and toggle with Space -> rejected ("PREMISSA FALSA").
	rp.HandleInput(tea.KeyMsg{Type: tea.KeyDown})
	rp.HandleInput(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	view := rp.View(DefaultTheme(), 96, 30, true)
	if !strings.Contains(view, "PREMISSA FALSA") {
		t.Fatalf("expected PREMISSA FALSA badge in view:\n%s", view)
	}

	// Batch assumptions do not block Ctrl+S (do not count toward question confirmation cap).
	_, _, action := rp.HandleInput(tea.KeyMsg{Type: tea.KeyCtrlS})
	if action != "answers" {
		t.Fatalf("expected immediate Ctrl+S submit for batch assumptions, got %q", action)
	}
	ans := rp.BuildAnswersReport("run-assump")
	falseAssumps := ans.FalseAssumptions(qr)
	if len(falseAssumps) != 1 || falseAssumps[0].ID != "A2" {
		t.Fatalf("expected A2 marked as false assumption, got %+v", falseAssumps)
	}

	// Spec approval with LegacyOversize: first 'a' warns, second 'a' explicitly approves oversize.
	rp.SetTab(TabSpec)
	rp.SpecApprovalActive = true
	rp.LegacyOversize = "10 arquivos no plano (limite legacy.max_plan_files=8)"
	_, _, act1 := rp.HandleInput(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if act1 != "" || !rp.OversizeWarned {
		t.Fatalf("expected first 'a' on oversized legacy spec to warn without approving, got act=%q warned=%v", act1, rp.OversizeWarned)
	}
	_, _, act2 := rp.HandleInput(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if act2 != "spec_approve_oversize" {
		t.Fatalf("expected second 'a' to return spec_approve_oversize, got %q", act2)
	}
}
