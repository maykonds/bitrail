package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/preflight"
	"bitrail/internal/store"
)

func createSyntheticLegacyRepo(t *testing.T, parent string) string {
	t.Helper()
	repo := filepath.Join(parent, "legacy-erp")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatalf("mkdir legacy-erp: %v", err)
	}
	mustGit(t, repo, "init", "-b", "main")
	mustGit(t, repo, "config", "core.autocrlf", "false")
	mustGit(t, repo, "config", "user.email", "koda@test.local")
	mustGit(t, repo, "config", "user.name", "BitRail Test")

	write := func(rel, content string) {
		p := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	write("go.mod", "module example.com/legacyerp\n\ngo 1.22\n")
	write("billing/discount.go", "package billing\n\nfunc CalcDiscount(cents int) int {\n\tif cents <= 0 {\n\t\treturn 0\n\t}\n\treturn cents / 10\n}\n")
	// Hidden caller never mentioned in the user prompt!
	write("cron/nightly_invoice.go", "package cron\n\nimport \"example.com/legacyerp/billing\"\n\nfunc NightlyNet(cents int) int {\n\treturn cents - billing.CalcDiscount(cents)\n}\n")
	write(".bitrail/specs/INDEX.md", "# Index\n\n| Data | Run ID | Resumo | Arquivos-chave | Spec |\n| :--- | :--- | :--- | :--- | :--- |\n")
	write(".bitrail/areas/billing.md", preflight.RenderArea([]string{"billing/**"}, "# Área: billing\n\n## Armadilhas\n- CalcDiscount usado no fechamento noturno"))
	write(".bitrail/areas/cron.md", preflight.RenderArea([]string{"cron/**"}, "# Área: cron\n\n## Armadilhas\n- roda meia-noite"))
	write(".bitrail/areas/reports.md", preflight.RenderArea([]string{"reports/**"}, "# Área: reports\n\n## Armadilhas\n- relatórios mensais"))

	mustGit(t, repo, "add", ".")
	mustGit(t, repo, "commit", "-m", "chore: initial legacy erp")
	return repo
}

func TestLegacyPolicyNonDowngradable(t *testing.T) {
	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"modern-ui":  {Path: "/ui", Maturity: "modern"},
			"legacy-zf1": {Path: "/zf1", Maturity: "legacy"},
		},
	}

	// 1. User requests --profile fast AND IntentIR recommends fast on a multi-project demand touching legacy-zf1.
	pol := ResolveEffectivePolicy(store.ProfileFast, &contracts.IntentIR{
		RecommendedProfile: store.ProfileFast,
	}, []string{"modern-ui", "legacy-zf1"}, pf)
	if !pol.LegacyMode || pol.EffectiveProfile != store.ProfileStandard || !pol.DowngradeBlocked {
		t.Fatalf("legacy policy must block fast profile and enable LegacyMode: %+v", pol)
	}

	// 2. Single legacy project with standard requested and IntentIR attempting downgrade to fast.
	pol2 := ResolveEffectivePolicy(store.ProfileStandard, &contracts.IntentIR{
		RecommendedProfile: store.ProfileFast,
	}, []string{"legacy-zf1"}, pf)
	if !pol2.LegacyMode || pol2.EffectiveProfile != store.ProfileStandard || !pol2.DowngradeBlocked {
		t.Fatalf("legacy policy must block IntentIR fast downgrade: %+v", pol2)
	}

	// 3. Read-only inspect remains allowed (cannot write code).
	polInspect := ResolveEffectivePolicy(store.ProfileInspect, nil, []string{"legacy-zf1"}, pf)
	if polInspect.EffectiveProfile != store.ProfileInspect || !polInspect.AuthorizedReadOnly || !polInspect.LegacyMode {
		t.Fatalf("inspect on legacy project should stay read-only: %+v", polInspect)
	}
}

// TestLegacyFixtureHiddenCallerInImpactAndCriticRejection proves the M25 acceptance criterion:
// synthetic legacy fixture detects hidden caller in 01-impact.json, enforces mandatory
// characterization[] on untested legacy file, feeds hidden caller into Critic checklist,
// rejects when ignored (Pass 1), unlocks caller via scope_extension, and approves in Pass 2.
func TestLegacyFixtureHiddenCallerInImpactAndCriticRejection(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, true); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Guardrails.WorktreeBaseDir = filepath.Join(home, "worktrees")
	cfg.Guardrails.ConsolidateMode = "deterministic"
	cfg.Guardrails.Impact.Disabled = true // Legacy policy still requires impact analysis.
	cfg.Delivery.DefaultStrategy = "commit_only"
	cfg.Delivery.PRProvider = "none"

	reposRoot := t.TempDir()
	makeWritableCleanup(t, reposRoot)
	repo := createSyntheticLegacyRepo(t, reposRoot)

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"legacy": {
				DisplayName:   "Legacy ERP",
				Maturity:      "legacy",
				Path:          repo,
				Stack:         "go",
				DefaultBranch: "main",
				Checks:        map[string]string{"test": "go test ./..."},
			},
		},
	}

	runID := newRunIDBox()
	var sawCriticHiddenCaller, sawManualDoneWhen bool
	specCalls := 0

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		id := runID.Get()
		switch {
		case strings.Contains(req.Prompt, "# Fase: Discovery"):
			return wrapJSON(t, "## Discovery\nLegacy billing discount.", contracts.QuestionsReport{
				SchemaVersion:    2,
				RunID:            id,
				Status:           "ready_for_spec",
				AffectedProjects: []string{"legacy"},
				ImpactMap: &contracts.DiscoveryImpactMap{
					EntryPoints: []string{"billing.CalcDiscount"},
					Callers:     []string{"cron/nightly_invoice.go:6"},
				},
				Assumptions: []contracts.Assumption{
					{ID: "A1", Text: "Valores em centavos inteiros", Confidence: contracts.ConfidenceHigh, Evidence: "discount.go:3"},
				},
			}), nil

		case strings.Contains(req.Prompt, "# Fase: Spec") || strings.Contains(req.Prompt, "failed strict Go parsing/validation"):
			specCalls++
			sp := contracts.Spec{
				SchemaVersion:  2,
				RunID:          id,
				Title:          "cap max discount at 500 cents",
				CommitType:     "fix",
				BranchSlug:     "cap-discount",
				Objective:      "Cap CalcDiscount at 500 cents",
				ExecutionOrder: []string{"legacy"},
				ChangePlan: []contracts.ProjectChangePlan{
					{
						Project: "legacy",
						Files: []contracts.FileChange{
							{Path: "billing/discount.go", Action: "modify", Intent: "Cap discount at 500"},
						},
						VerificationCommands: []string{"go test ./..."},
					},
				},
				DoneWhen: []contracts.DoneWhenItem{
					{Criterion: "Unit tests green", Verify: "go test ./...", Project: "legacy"},
					{Criterion: "Nightly cron net invoice remains consistent"},
				},
			}
			// First Spec response omits characterization[] on untested billing/discount.go -> Go validator must reject and trigger repair!
			if specCalls >= 2 {
				sp.Characterization = []contracts.CharacterizationSpec{
					{
						Project:  "legacy",
						TestPath: "billing/discount_char_test.go",
						Covers:   []string{"billing/discount.go"},
					},
				}
			}
			return wrapJSON(t, "", sp), nil

		case req.Mode == agents.ModeExecute && !strings.Contains(req.Prompt, "# MODE: FIX_PASS"):
			// Pass 1: writes characterization test (valid on base_sha and result for cents=200) + modifies discount.go,
			// but ignores cron/nightly_invoice.go!
			charTest := "package billing\n\nimport \"testing\"\n\nfunc TestCalcDiscountCharacterization(t *testing.T) {\n\tif got := CalcDiscount(200); got != 20 {\n\t\tt.Fatalf(\"got %d, want 20\", got)\n\t}\n}\n"
			_ = os.WriteFile(filepath.Join(req.WorkDir, "billing", "discount_char_test.go"), []byte(charTest), 0o644)
			newDiscount := "package billing\n\nfunc CalcDiscount(cents int) int {\n\tif cents <= 0 {\n\t\treturn 0\n\t}\n\td := cents / 10\n\tif d > 500 {\n\t\treturn 500\n\t}\n\treturn d\n}\n"
			_ = os.WriteFile(filepath.Join(req.WorkDir, "billing", "discount.go"), []byte(newDiscount), 0o644)
			return "updated discount.go with characterization test", nil

		case strings.Contains(req.Prompt, "# REVIEW PASS: 1"):
			if strings.Contains(req.Prompt, "CHECKLIST DE IMPACTO LEGADO") && strings.Contains(req.Prompt, "cron/nightly_invoice.go") {
				sawCriticHiddenCaller = true
			}
			if strings.Contains(req.Prompt, "MANUAL DONE_WHEN CHECKLIST") && strings.Contains(req.Prompt, "Nightly cron net invoice remains consistent") {
				sawManualDoneWhen = true
			}
			// Reject because hidden caller cron/nightly_invoice.go was ignored!
			return wrapJSON(t, "", contracts.ReviewReport{
				SchemaVersion: 1,
				Pass:          1,
				Verdict:       "reject",
				Defects: []contracts.Defect{
					{
						ID:             "D1",
						Severity:       "major",
						Project:        "legacy",
						File:           "cron/nightly_invoice.go",
						LineHint:       "L5-L7",
						Issue:          "Hidden caller NightlyNet ignores 500-cent discount cap guard for negative net protection",
						Expected:       "Ensure NightlyNet clamps at >= 0 when discount is applied",
						ScopeExtension: []string{"cron/nightly_invoice.go"},
					},
				},
			}), nil

		case req.Mode == agents.ModeExecute && strings.Contains(req.Prompt, "# MODE: FIX_PASS"):
			updatedCron := "package cron\n\nimport \"example.com/legacyerp/billing\"\n\nfunc NightlyNet(cents int) int {\n\tnet := cents - billing.CalcDiscount(cents)\n\tif net < 0 {\n\t\treturn 0\n\t}\n\treturn net\n}\n"
			_ = os.WriteFile(filepath.Join(req.WorkDir, "cron", "nightly_invoice.go"), []byte(updatedCron), 0o644)
			return "updated cron/nightly_invoice.go", nil

		case strings.Contains(req.Prompt, "# REVIEW PASS: 2"):
			return wrapJSON(t, "", contracts.ReviewReport{
				SchemaVersion:  1,
				Pass:           2,
				Verdict:        "approve",
				SpecCompliance: contracts.SpecCompliance{PrioritiesRespected: true},
			}), nil

		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	st := store.New(home)
	eng, err := NewEngine(Dependencies{
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
		HomeDir:      home,
		SkillsDir:    filepath.Join(home, "skills"),
		Runner:       runner,
		CheckRunner:  ShellCheckRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Attempt to bypass legacy policy with Profile: fast — must be promoted to standard!
	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@legacy limitar desconto em billing/discount.go",
		Profile: store.ProfileFast,
	})
	if err != nil {
		t.Fatal(err)
	}
	runID.Set(sess.RunID())
	res := drive(t, sess, "commit_only")
	if res.FinalState != store.StateDone || res.Err != nil {
		gate, _ := st.ReadArtifact(sess.RunID(), "06-gate1.json")
		t.Fatalf("expected DONE, got state=%s err=%v\n%s", res.FinalState, res.Err, gate)
	}
	if specCalls < 2 {
		t.Fatalf("expected Spec without characterization[] on untested legacy file to require repair, got %d spec call(s)", specCalls)
	}
	if !sawCriticHiddenCaller {
		t.Fatal("expected Legacy Critic prompt to include untouched hidden caller cron/nightly_invoice.go")
	}
	if !sawManualDoneWhen {
		t.Fatal("expected Critic prompt to include manual done_when checklist")
	}

	// Verify 01-impact.json found cron/nightly_invoice.go as caller of CalcDiscount!
	rawImpact, err := st.ReadArtifact(sess.RunID(), impactJSONArtifact)
	if err != nil {
		t.Fatalf("read 01-impact.json: %v", err)
	}
	var imp preflight.ImpactReport
	_ = json.Unmarshal(rawImpact, &imp)
	foundInImpact := false
	for _, c := range imp.Projects[0].Callers {
		if c.Path == "cron/nightly_invoice.go" && c.Symbol == "CalcDiscount" {
			foundInImpact = true
		}
	}
	if !foundInImpact {
		t.Fatalf("expected cron/nightly_invoice.go in 01-impact.json callers, got %+v", imp.Projects[0].Callers)
	}

	// Verify 06-gate1.json recorded passing characterization test!
	rawG1, err := st.ReadArtifact(sess.RunID(), "06-gate1.json")
	if err != nil {
		t.Fatalf("read 06-gate1.json: %v", err)
	}
	var g1 contracts.Gate1Report
	_ = json.Unmarshal(rawG1, &g1)
	if len(g1.Characterization) != 1 || !g1.Characterization[0].Passed || g1.Characterization[0].BaseExitCode != 0 || g1.Characterization[0].ResultExitCode != 0 {
		t.Fatalf("expected passing characterization record in 06-gate1.json, got %+v", g1.Characterization)
	}
}

// TestLegacyCharacterizationFailingOnBaseSHARejectsGate1 proves the M25 acceptance criterion:
// a characterization test that fails on base_sha (without expected_behavior_change) fails Gate 1;
// once fixed to match base_sha (or declared in expected_behavior_change), Gate 1 passes.
func TestLegacyCharacterizationFailingOnBaseSHARejectsGate1(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, true); err != nil {
		t.Fatal(err)
	}
	cfg, _ := config.LoadConfig(filepath.Join(home, "config.yaml"))
	cfg.Guardrails.WorktreeBaseDir = filepath.Join(home, "worktrees")
	cfg.Guardrails.ConsolidateMode = "deterministic"
	cfg.Delivery.DefaultStrategy = "commit_only"
	cfg.Delivery.PRProvider = "none"

	reposRoot := t.TempDir()
	makeWritableCleanup(t, reposRoot)
	repo := createSyntheticLegacyRepo(t, reposRoot)

	pf := &config.ProjectsFile{
		SchemaVersion: 1,
		Projects: map[string]config.ProjectConfig{
			"legacy": {
				Maturity:      "legacy",
				Path:          repo,
				Stack:         "go",
				DefaultBranch: "main",
				Checks:        map[string]string{"test": "go test ./..."},
			},
		},
	}

	runID := newRunIDBox()
	var pass1Gate1 *contracts.Gate1Report
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		id := runID.Get()
		switch {
		case strings.Contains(req.Prompt, "# Fase: Discovery"):
			return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{
				SchemaVersion: 2, RunID: id, Status: "ready_for_spec", AffectedProjects: []string{"legacy"},
				ImpactMap: &contracts.DiscoveryImpactMap{},
			}), nil
		case strings.Contains(req.Prompt, "# Fase: Spec"):
			return wrapJSON(t, "", contracts.Spec{
				SchemaVersion:  2,
				RunID:          id,
				Title:          "cap discount",
				CommitType:     "fix",
				BranchSlug:     "cap-discount-char",
				Objective:      "Cap CalcDiscount at 500 without breaking smaller orders",
				ExecutionOrder: []string{"legacy"},
				ChangePlan: []contracts.ProjectChangePlan{{
					Project:              "legacy",
					Files:                []contracts.FileChange{{Path: "billing/discount.go", Action: "modify", Intent: "cap at 500"}},
					VerificationCommands: []string{"go test ./..."},
				}},
				Characterization: []contracts.CharacterizationSpec{{
					Project:  "legacy",
					TestPath: "billing/discount_char_test.go",
					Covers:   []string{"billing/discount.go"},
					// ExpectedBehaviorChange is intentionally EMPTY!
				}},
				DoneWhen: []contracts.DoneWhenItem{{Criterion: "CalcDiscount capped at 500 without regressions"}},
			}), nil
		case req.Mode == agents.ModeExecute && !strings.Contains(req.Prompt, "# MODE: FIX_PASS"):
			// Pass 1: writes a test asserting CalcDiscount(10000) == 500 (passes on result, FAILS on base_sha where 10000/10 == 1000)!
			badCharTest := "package billing\n\nimport \"testing\"\n\nfunc TestCapAt500(t *testing.T) {\n\tif got := CalcDiscount(10000); got != 500 {\n\t\tt.Fatalf(\"got %d, want 500\", got)\n\t}\n}\n"
			_ = os.WriteFile(filepath.Join(req.WorkDir, "billing", "discount_char_test.go"), []byte(badCharTest), 0o644)
			newDiscount := "package billing\n\nfunc CalcDiscount(cents int) int {\n\tif cents <= 0 {\n\t\treturn 0\n\t}\n\td := cents / 10\n\tif d > 500 {\n\t\treturn 500\n\t}\n\treturn d\n}\n"
			_ = os.WriteFile(filepath.Join(req.WorkDir, "billing", "discount.go"), []byte(newDiscount), 0o644)
			return "wrote bad characterization test", nil
		case req.Mode == agents.ModeExecute && strings.Contains(req.Prompt, "# MODE: FIX_PASS"):
			// Pass 2 FIX_PASS: receives Failed Characterization tests and fixes characterization test to lock unchanged behavior!
			if !strings.Contains(req.Prompt, "Failed Characterization tests") {
				t.Errorf("expected FIX_PASS prompt to report Failed Characterization tests")
			}
			goodCharTest := "package billing\n\nimport \"testing\"\n\nfunc TestExistingSmallOrderCharacterization(t *testing.T) {\n\tif got := CalcDiscount(1000); got != 100 {\n\t\tt.Fatalf(\"got %d, want 100\", got)\n\t}\n}\n"
			_ = os.WriteFile(filepath.Join(req.WorkDir, "billing", "discount_char_test.go"), []byte(goodCharTest), 0o644)
			return "fixed characterization test for base_sha", nil
		case strings.Contains(req.Prompt, "# Fase: Blind Critic"):
			return wrapJSON(t, "", contracts.ReviewReport{
				SchemaVersion: 1, Pass: 2, Verdict: "approve", SpecCompliance: contracts.SpecCompliance{PrioritiesRespected: true},
			}), nil
		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	st := store.New(home)
	eng, err := NewEngine(Dependencies{
		Config: cfg, ProjectsFile: pf, Store: st, HomeDir: home,
		SkillsDir: filepath.Join(home, "skills"), Runner: runner, CheckRunner: ShellCheckRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}

	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@legacy ajustar desconto em billing/discount.go"})
	if err != nil {
		t.Fatal(err)
	}
	runID.Set(sess.RunID())
	for ev := range sess.Events() {
		if ev.Type == EventGate1Result && ev.Gate1 != nil && ev.Gate1.Pass == 1 {
			cp := *ev.Gate1
			pass1Gate1 = &cp
		}
		if ev.Type == EventAwaitingHuman {
			switch ev.State {
			case store.StateAwaitingSpecApproval:
				_ = sess.SubmitSpecDecision(SpecDecision{Action: "approve"})
			case store.StateAwaitingDeliveryApproval:
				_ = sess.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"})
			}
		}
	}
	res := <-sess.Done()
	if res.FinalState != store.StateDone || res.Err != nil {
		gate, _ := st.ReadArtifact(sess.RunID(), "06-gate1.json")
		t.Fatalf("expected DONE after FIX_PASS, got state=%s err=%v\n%s", res.FinalState, res.Err, gate)
	}
	if pass1Gate1 == nil || pass1Gate1.Passed {
		t.Fatalf("expected Pass 1 Gate 1 to FAIL when characterization test fails on base_sha, got %+v", pass1Gate1)
	}
	if len(pass1Gate1.Characterization) != 1 || pass1Gate1.Characterization[0].Passed || pass1Gate1.Characterization[0].BaseExitCode == 0 || pass1Gate1.Characterization[0].ResultExitCode != 0 {
		t.Fatalf("unexpected Pass 1 characterization result: %+v", pass1Gate1.Characterization)
	}
}

func TestDiscoveryRound2ResumesWithAnswersAndFalseAssumptions(t *testing.T) {
	runID := newRunIDBox()
	var round2Prompt, specPrompt string
	discCall, round2Calls := 0, 0

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		id := runID.Get()
		switch {
		case strings.Contains(req.Prompt, "# DISCOVERY ROUND 2/2"):
			round2Calls++
			round2Prompt = req.Prompt
			return wrapJSON(t, "## Round 2\nResolved XML encoding.", contracts.QuestionsReport{
				SchemaVersion:    2,
				RunID:            id,
				Status:           "needs_clarification",
				AffectedProjects: []string{"demo"},
				Questions: []contracts.Question{{
					ID: "Q2", Project: "demo", Topic: "fallback", Question: "Fallback encoding?",
					WhyItMatters: "Legacy XML", Type: "single_choice", Options: []string{"ISO-8859-1", "erro"}, Default: "ISO-8859-1",
				}},
			}), nil
		case strings.Contains(req.Prompt, "# Fase: Discovery"):
			discCall++
			return wrapJSON(t, "## Round 1\n", contracts.QuestionsReport{
				SchemaVersion:    2,
				RunID:            id,
				Status:           "needs_clarification",
				AffectedProjects: []string{"demo"},
				ImpactMap: &contracts.DiscoveryImpactMap{
					Unknowns: []string{"qual encoding quando header XML ausente"},
				},
				Assumptions: []contracts.Assumption{
					{ID: "A1", Text: "Todos os XMLs vêm em UTF-8", Confidence: contracts.ConfidenceMedium, Evidence: "suposição"},
				},
				Questions: []contracts.Question{{
					ID: "Q1", Project: "demo", Topic: "xml", Question: "Aceitar XML sem BOM?",
					WhyItMatters: "Parser", Type: "single_choice", Options: []string{"sim", "não"}, Default: "sim",
				}},
			}), nil
		case strings.Contains(req.Prompt, "# Fase: Spec"):
			specPrompt = req.Prompt
			return wrapJSON(t, "", sampleSpec(id)), nil
		case req.Mode == agents.ModeExecute:
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "ok", nil
		case strings.Contains(req.Prompt, "# Fase: Blind Critic"):
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		default:
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1, RunID: id,
				AsBuiltSpecs: []contracts.AsBuiltSpec{{Project: "demo", Filename: ".bitrail/specs/" + id + ".md", IndexEntry: "| 2026-12-03 | " + id + " | ok | app.go | spec |"}},
			}), nil
		}
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	eng.deps.Config.Guardrails.ConsolidateMode = "deterministic"
	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo ajustar parser"})
	if err != nil {
		t.Fatal(err)
	}
	runID.Set(sess.RunID())

	answerRound := 0
	for ev := range sess.Events() {
		if ev.Type == EventAwaitingHuman {
			switch ev.State {
			case store.StateAwaitingAnswers:
				answerRound++
				if answerRound == 1 {
					_ = sess.SubmitAnswers(&contracts.AnswersReport{
						SchemaVersion: 2,
						RunID:         sess.RunID(),
						Answers:       []contracts.Answer{{QuestionID: "Q1", SelectedOptions: []string{"sim"}}},
						AssumptionDecisions: []contracts.AssumptionDecision{
							{AssumptionID: "A1", Text: "Todos os XMLs vêm em UTF-8", Confirmed: false},
						},
					})
				} else if answerRound == 2 {
					sess.Cancel()
				}
			}
		}
	}
	if res := <-sess.Done(); res.FinalState != store.StateCancelled || answerRound != 2 {
		t.Fatalf("expected cancellation at second answer checkpoint, got %s after %d checkpoints", res.FinalState, answerRound)
	}
	sess, err = eng.Resume(context.Background(), ResumeOptions{RunID: runID.Get()})
	if err != nil {
		t.Fatal(err)
	}
	for ev := range sess.Events() {
		if ev.Type == EventAwaitingHuman {
			switch ev.State {
			case store.StateAwaitingAnswers:
				answerRound++
				_ = sess.SubmitAnswers(&contracts.AnswersReport{
					SchemaVersion: 2,
					RunID:         sess.RunID(),
					Answers:       []contracts.Answer{{QuestionID: "Q2", SelectedOptions: []string{"ISO-8859-1"}}},
				})
			case store.StateAwaitingSpecApproval:
				_ = sess.SubmitSpecDecision(SpecDecision{Action: "approve"})
			case store.StateAwaitingDeliveryApproval:
				_ = sess.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"})
			}
		}
	}
	res := <-sess.Done()
	if res.FinalState != store.StateDone || res.Err != nil {
		t.Fatalf("expected DONE, got %s (%v)", res.FinalState, res.Err)
	}
	if answerRound != 3 || discCall != 1 || round2Calls != 1 {
		t.Fatalf("expected one invocation per round and the second checkpoint repeated, got discovery=%d round2=%d checkpoints=%d", discCall, round2Calls, answerRound)
	}
	if strings.Contains(round2Prompt, "# 01-context.md") {
		t.Fatal("Discovery Round 2 must NOT re-inject 01-context.md")
	}
	if !strings.Contains(round2Prompt, "qual encoding quando header XML ausente") || !strings.Contains(round2Prompt, "PREMISSA FALSA") {
		t.Fatalf("Discovery Round 2 missing remaining unknowns or false assumptions:\n%s", round2Prompt)
	}
	if !strings.Contains(specPrompt, "# PREMISSAS FALSAS") || !strings.Contains(specPrompt, "Todos os XMLs vêm em UTF-8") || !strings.Contains(specPrompt, "ISO-8859-1") {
		t.Fatalf("Spec prompt missing false assumption A1 or Round 2 answer Q2:\n%s", specPrompt)
	}
}

func TestLegacySliceGuardBouncesWithDividirEmEtapasAndRequiresExplicitOversize(t *testing.T) {
	makeManyFiles := func(n int) []contracts.FileChange {
		out := make([]contracts.FileChange, n)
		for i := 0; i < n; i++ {
			out[i] = contracts.FileChange{Path: fmt.Sprintf("pkg/f%d.go", i+1), Action: "create", Intent: "add stage file"}
		}
		return out
	}

	t.Run("bounces once with dividir em etapas and succeeds when sliced", func(t *testing.T) {
		runID := newRunIDBox()
		specAttempt := 0
		var secondSpecPrompt string
		runner := &fakeRunner{}
		runner.handler = func(idx int, req agents.Request) (string, error) {
			id := runID.Get()
			switch {
			case strings.Contains(req.Prompt, "# Fase: Discovery"):
				return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{SchemaVersion: 2, RunID: id, Status: "ready_for_spec", AffectedProjects: []string{"demo"}, ImpactMap: &contracts.DiscoveryImpactMap{}}), nil
			case strings.Contains(req.Prompt, "# Fase: Spec"):
				specAttempt++
				files := makeManyFiles(9) // > default legacy.max_plan_files (8)
				if specAttempt == 2 {
					secondSpecPrompt = req.Prompt
					files = []contracts.FileChange{{Path: "app.go", Action: "modify", Intent: "slice 1 only"}}
				}
				return wrapJSON(t, "", contracts.Spec{
					SchemaVersion: 2, RunID: id, Title: "sliced legacy change", CommitType: "refactor", BranchSlug: "slice-1",
					Objective: "Stage 1", ExecutionOrder: []string{"demo"},
					ChangePlan: []contracts.ProjectChangePlan{{Project: "demo", Files: files, VerificationCommands: []string{"echo ok"}}},
					Characterization: []contracts.CharacterizationSpec{{
						Project: "demo", TestPath: "app_char_test.go", Covers: []string{"app.go"},
					}},
					DoneWhen: []contracts.DoneWhenItem{{Criterion: "Stage 1 applied cleanly"}},
				}), nil
			case req.Mode == agents.ModeExecute:
				_ = os.WriteFile(filepath.Join(req.WorkDir, "app_char_test.go"), []byte("package app\n"), 0o644)
				_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
				return "done", nil
			case strings.Contains(req.Prompt, "# Fase: Blind Critic"):
				return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
			default:
				return "", fmt.Errorf("unexpected call %d", idx)
			}
		}
		eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
		eng.deps.Config.Guardrails.ConsolidateMode = "deterministic"
		d := eng.deps.ProjectsFile.Projects["demo"]
		d.Maturity = "legacy"
		eng.deps.ProjectsFile.Projects["demo"] = d

		sess, _ := eng.Start(context.Background(), StartOptions{Prompt: "@demo refatorar app.go"})
		runID.Set(sess.RunID())
		res := drive(t, sess, "commit_only")
		if res.FinalState != store.StateDone || specAttempt != 2 || !strings.Contains(secondSpecPrompt, "dividir em etapas") {
			t.Fatalf("expected deterministic bounce with 'dividir em etapas', got state=%s attempts=%d", res.FinalState, specAttempt)
		}
	})

	t.Run("oversized spec after bounce escalates without explicit AllowOversize", func(t *testing.T) {
		runID := newRunIDBox()
		runner := &fakeRunner{}
		runner.handler = func(idx int, req agents.Request) (string, error) {
			id := runID.Get()
			if strings.Contains(req.Prompt, "# Fase: Discovery") {
				return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{SchemaVersion: 2, RunID: id, Status: "ready_for_spec", AffectedProjects: []string{"demo"}, ImpactMap: &contracts.DiscoveryImpactMap{}}), nil
			}
			return wrapJSON(t, "", contracts.Spec{
				SchemaVersion: 2, RunID: id, Title: "still oversized", CommitType: "refactor", BranchSlug: "oversize",
				Objective: "All 9 files", ExecutionOrder: []string{"demo"},
				ChangePlan: []contracts.ProjectChangePlan{{Project: "demo", Files: makeManyFiles(9), VerificationCommands: []string{"echo ok"}}},
				DoneWhen:   []contracts.DoneWhenItem{{Criterion: "All 9 files refactored"}},
			}), nil
		}
		eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
		d := eng.deps.ProjectsFile.Projects["demo"]
		d.Maturity = "legacy"
		eng.deps.ProjectsFile.Projects["demo"] = d

		sess, _ := eng.Start(context.Background(), StartOptions{Prompt: "@demo refatorar tudo"})
		runID.Set(sess.RunID())
		for ev := range sess.Events() {
			if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingSpecApproval {
				// Non-explicit approval (AllowOversize: false) must NOT execute!
				_ = sess.SubmitSpecDecision(SpecDecision{Action: "approve", Approved: true, AllowOversize: false})
			}
		}
		res := <-sess.Done()
		if res.FinalState != store.StateEscalated {
			t.Fatalf("expected ESCALATED when oversized legacy spec approved without AllowOversize, got %s", res.FinalState)
		}
	})
}

func TestVerifiableDoneWhenRunsInGate1OnModernProfile(t *testing.T) {
	runID := newRunIDBox()
	var ranCommands []string
	checkRunner := &recordingCheckRunner{onRun: func(cmd string) { ranCommands = append(ranCommands, cmd) }}

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		id := runID.Get()
		switch {
		case strings.Contains(req.Prompt, "# Fase: Discovery"):
			return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{SchemaVersion: 1, RunID: id, Status: "ready_for_spec", AffectedProjects: []string{"demo"}}), nil
		case strings.Contains(req.Prompt, "# Fase: Spec"):
			sp := sampleSpec(id)
			sp.DoneWhen = []contracts.DoneWhenItem{
				{Criterion: "Smoke endpoint returns 200", Verify: "smoke-verify-cmd"},
				{Criterion: "Manual UI contrast check"},
			}
			return wrapJSON(t, "", sp), nil
		case req.Mode == agents.ModeExecute:
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "ok", nil
		case strings.Contains(req.Prompt, "# Fase: Blind Critic"):
			if !strings.Contains(req.Prompt, "Manual UI contrast check") {
				t.Errorf("expected manual done_when in Blind Critic prompt")
			}
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	eng, _, _, _ := setupTestEnv(t, runner, checkRunner)
	eng.deps.Config.Guardrails.ConsolidateMode = "deterministic"
	sess, _ := eng.Start(context.Background(), StartOptions{Prompt: "@demo add smoke"})
	runID.Set(sess.RunID())
	res := drive(t, sess, "commit_only")
	if res.FinalState != store.StateDone {
		t.Fatalf("expected DONE, got %s (%v)", res.FinalState, res.Err)
	}
	foundSmoke := false
	for _, c := range ranCommands {
		if c == "smoke-verify-cmd" {
			foundSmoke = true
		}
	}
	if !foundSmoke {
		t.Fatalf("expected done_when.verify command 'smoke-verify-cmd' executed by Gate 1, got %v", ranCommands)
	}
}

type recordingCheckRunner struct {
	onRun func(cmd string)
}

func (r *recordingCheckRunner) RunCheck(_ context.Context, _ string, command string) CheckResult {
	if r.onRun != nil {
		r.onRun(command)
	}
	return CheckResult{ExitCode: 0, DurationMs: 2, OutputTail: "ok"}
}
