package orchestrator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/gitops"
	"bitrail/internal/store"
)

func TestCeremonyStrictRequiresImpactMapAndEdgeCases(t *testing.T) {
	runID := newRunIDBox()
	var discCalls, specCalls, criticCalls, consolidateCalls int32
	var sawDiscImpactHint, sawSpecEdgeCaseHint bool

	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		id := runID.Get()
		switch {
		case strings.Contains(req.Prompt, "# Fase: Discovery") || strings.Contains(req.Prompt, "impact_map is required"):
			n := atomic.AddInt32(&discCalls, 1)
			if strings.Contains(req.Prompt, "PERFIL STRICT") && strings.Contains(req.Prompt, "impact_map") {
				sawDiscImpactHint = true
			}
			if n == 1 {
				// Omit ImpactMap on first response — strict validator must reject and trigger repair!
				return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{
					SchemaVersion:    2,
					RunID:            id,
					Status:           "ready_for_spec",
					AffectedProjects: []string{"demo"},
				}), nil
			}
			return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{
				SchemaVersion:    2,
				RunID:            id,
				Status:           "ready_for_spec",
				AffectedProjects: []string{"demo"},
				ImpactMap: &contracts.DiscoveryImpactMap{
					EntryPoints: []string{"app.Hello"},
				},
			}), nil

		case strings.Contains(req.Prompt, "# Fase: Spec") || strings.Contains(req.Prompt, "strict profile requires at least 1 edge case"):
			n := atomic.AddInt32(&specCalls, 1)
			if strings.Contains(req.Prompt, "PERFIL STRICT") && strings.Contains(req.Prompt, "edge_cases") {
				sawSpecEdgeCaseHint = true
			}
			sp := sampleSpec(id)
			sp.SchemaVersion = 2
			sp.DoneWhen = []contracts.DoneWhenItem{{Criterion: "Hello returns v2", Verify: "go test ./...", Project: "demo"}}
			sp.QAScenarios = []contracts.QAScenario{
				{Flow: "Call Hello()", Expected: "Returns v2", Type: "automated"},
			}
			if n >= 2 {
				sp.ContractsAndBehavior.EdgeCases = []string{"Empty input returns default"}
			}
			return wrapJSON(t, "", sp), nil

		case req.Mode == agents.ModeExecute:
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v2\" }\n"), 0o644)
			return "updated app.go", nil

		case strings.Contains(req.Prompt, "# Fase: Blind Critic"):
			atomic.AddInt32(&criticCalls, 1)
			return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil

		case strings.Contains(req.Prompt, "# Fase: Consolidate"):
			atomic.AddInt32(&consolidateCalls, 1)
			return wrapJSON(t, "", contracts.ConsolidationReport{
				SchemaVersion: 1,
				RunID:         id,
				AsBuiltSpecs: []contracts.AsBuiltSpec{
					{Project: "demo", Filename: ".bitrail/specs/" + id + ".md", IndexEntry: "| 2026-12-07 | " + id + " | strict | app.go | spec |"},
				},
			}), nil

		default:
			return "", fmt.Errorf("unexpected call %d", idx)
		}
	}

	eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	// Even with ConsolidateMode = deterministic, strict must force LLM consolidation.
	eng.deps.Config.Guardrails.ConsolidateMode = "deterministic"

	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@demo atualizar Hello com rigor arquitetural",
		Profile: store.ProfileStrict,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())
	res := drive(t, sess, "commit_only")
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("expected DONE for strict run, got state=%s err=%v", res.FinalState, res.Err)
	}
	if discCalls < 2 {
		t.Fatalf("expected strict Discovery without impact_map to trigger repair (calls=%d)", discCalls)
	}
	if specCalls < 2 {
		t.Fatalf("expected strict Spec without edge_cases to trigger repair (calls=%d)", specCalls)
	}
	if !sawDiscImpactHint || !sawSpecEdgeCaseHint {
		t.Fatalf("expected strict prompt hints in Discovery (%v) and Spec (%v)", sawDiscImpactHint, sawSpecEdgeCaseHint)
	}
	if criticCalls != 1 || consolidateCalls != 1 {
		t.Fatalf("expected Blind Critic (1) and LLM Consolidate (1) in strict profile, got critic=%d consolidate=%d", criticCalls, consolidateCalls)
	}

	specMD, err := st.ReadArtifact(sess.RunID(), "05-spec.md")
	if err != nil {
		t.Fatalf("read 05-spec.md: %v", err)
	}
	if !strings.Contains(string(specMD), "## QA SCENARIOS") || !strings.Contains(string(specMD), "Call Hello()") {
		t.Fatalf("expected 05-spec.md to render QA SCENARIOS:\n%s", specMD)
	}
}

func TestCeremonyAllowLegacyFastWithinCapAndPromotion(t *testing.T) {
	t.Run("policy_resolution", func(t *testing.T) {
		pf := &config.ProjectsFile{
			SchemaVersion: 1,
			Projects: map[string]config.ProjectConfig{
				"legacy": {Path: "/legacy", Maturity: "legacy"},
				"modern": {Path: "/modern", Maturity: "modern"},
			},
		}

		// Default (allowLegacyFast=false): legacy fast is blocked and promoted to standard.
		polDefault := ResolveEffectivePolicyWithOptions(store.ProfileFast, nil, []string{"legacy"}, pf, false)
		if polDefault.EffectiveProfile != store.ProfileStandard || !polDefault.DowngradeBlocked || polDefault.AllowLegacyFast {
			t.Fatalf("expected default legacy policy to promote fast->standard, got %+v", polDefault)
		}

		// Opt-in (allowLegacyFast=true): single-project legacy stays fast with AllowLegacyFast=true.
		polOptIn := ResolveEffectivePolicyWithOptions(store.ProfileFast, nil, []string{"legacy"}, pf, true)
		if polOptIn.EffectiveProfile != store.ProfileFast || !polOptIn.LegacyMode || !polOptIn.AllowLegacyFast || polOptIn.Promoted {
			t.Fatalf("expected allowLegacyFast=true to keep fast profile, got %+v", polOptIn)
		}

		// Multi-project fast still promotes to standard even with allowLegacyFast=true.
		polMulti := ResolveEffectivePolicyWithOptions(store.ProfileFast, nil, []string{"legacy", "modern"}, pf, true)
		if polMulti.EffectiveProfile != store.ProfileStandard || !polMulti.Promoted {
			t.Fatalf("expected multi-project fast to promote to standard, got %+v", polMulti)
		}

		// IntentIR recommending strict still promotes upward.
		polStrictIR := ResolveEffectivePolicyWithOptions(store.ProfileFast, &contracts.IntentIR{RecommendedProfile: store.ProfileStrict}, []string{"legacy"}, pf, true)
		if polStrictIR.EffectiveProfile != store.ProfileStrict || !polStrictIR.Promoted {
			t.Fatalf("expected IntentIR strict recommendation to promote, got %+v", polStrictIR)
		}
	})

	t.Run("allows_fast_on_legacy_within_2_files", func(t *testing.T) {
		var calls atomic.Int32
		runner := &fakeRunner{}
		runner.handler = func(idx int, req agents.Request) (string, error) {
			calls.Add(1)
			if idx != 0 {
				return "", fmt.Errorf("expected only 1 LLM call (Execute) within 2-file cap, got call %d", idx)
			}
			_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"fast-legacy\" }\n"), 0o644)
			_ = os.WriteFile(filepath.Join(req.WorkDir, "helper.go"), []byte("package app\n\nfunc Helper() string { return \"ok\" }\n"), 0o644)
			return "edited 2 files", nil
		}

		eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
		d := eng.deps.ProjectsFile.Projects["demo"]
		d.Maturity = "legacy"
		eng.deps.ProjectsFile.Projects["demo"] = d
		// Even if global fast_max_changed_files is 5, legacy fast must cap at LegacyFastMaxChangedFiles (2).
		eng.deps.Config.Guardrails.FastMaxChangedFiles = 5

		sess, err := eng.Start(context.Background(), StartOptions{
			Prompt:          "@demo ajuste cirurgico em 2 arquivos",
			Profile:         store.ProfileFast,
			AllowLegacyFast: true,
		})
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		res := drive(t, sess, "commit_only")
		if res.Err != nil || res.FinalState != store.StateDone {
			t.Fatalf("expected DONE for allow-legacy-fast <= 2 files, got state=%s err=%v", res.FinalState, res.Err)
		}
		if calls.Load() != 1 {
			t.Fatalf("expected exactly 1 LLM call, got %d", calls.Load())
		}
		if _, err := st.ReadArtifact(sess.RunID(), "07-review.json"); err == nil {
			t.Fatal("expected Blind Critic to be skipped when changed files <= 2")
		}
		meta, err := st.LoadMeta(sess.RunID())
		if err != nil || !meta.AllowLegacyFast {
			t.Fatalf("expected meta.AllowLegacyFast=true, got %+v err=%v", meta, err)
		}
	})

	t.Run("promotes_to_blind_critic_when_exceeding_2_files", func(t *testing.T) {
		runID := newRunIDBox()
		var calls atomic.Int32
		runner := &fakeRunner{}
		runner.handler = func(idx int, req agents.Request) (string, error) {
			calls.Add(1)
			switch idx {
			case 0: // Execute edits 3 files (> LegacyFastMaxChangedFiles=2)
				_ = os.WriteFile(filepath.Join(req.WorkDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"v3\" }\n"), 0o644)
				_ = os.WriteFile(filepath.Join(req.WorkDir, "f2.go"), []byte("package app\n"), 0o644)
				_ = os.WriteFile(filepath.Join(req.WorkDir, "f3.go"), []byte("package app\n"), 0o644)
				return "edited 3 files", nil
			case 1: // Promoted -> Blind Critic MUST run!
				return wrapJSON(t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
			default:
				return "", fmt.Errorf("unexpected call %d", idx)
			}
		}

		eng, st, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
		eng.deps.Config.Guardrails.ConsolidateMode = "deterministic"
		d := eng.deps.ProjectsFile.Projects["demo"]
		d.Maturity = "legacy"
		eng.deps.ProjectsFile.Projects["demo"] = d
		// Global threshold is 5, so promotion proves the LegacyFastMaxChangedFiles=2 cap is enforced!
		eng.deps.Config.Guardrails.FastMaxChangedFiles = 5

		sess, err := eng.Start(context.Background(), StartOptions{
			Prompt:          "@demo ajuste que toca 3 arquivos",
			Profile:         store.ProfileFast,
			AllowLegacyFast: true,
		})
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		runID.Set(sess.RunID())

		var sawPromotion bool
		for ev := range sess.Events() {
			if ev.Type == EventLog && strings.Contains(ev.Message, "FAST -> STANDARD promoted") && strings.Contains(ev.Message, "FAST cap: 2") {
				sawPromotion = true
			}
			if ev.Type == EventAwaitingHuman && ev.State == store.StateAwaitingDeliveryApproval {
				_ = sess.SubmitDeliveryDecision(DeliveryDecision{Strategy: "commit_only"})
			}
		}
		res := <-sess.Done()
		if res.Err != nil || res.FinalState != store.StateDone {
			t.Fatalf("expected DONE after promotion, got state=%s err=%v", res.FinalState, res.Err)
		}
		if !sawPromotion {
			t.Fatal("expected FAST -> STANDARD promotion with FAST cap: 2")
		}
		if calls.Load() != 2 {
			t.Fatalf("expected 2 calls (Execute + Blind Critic; deterministic Consolidate), got %d", calls.Load())
		}
		if _, err := st.ReadArtifact(sess.RunID(), "07-review.json"); err != nil {
			t.Fatalf("expected 07-review.json after promotion: %v", err)
		}
	})
}

func TestCeremonyQAScenariosValidationAndRendering(t *testing.T) {
	// 1. Spec validation & 05-spec.md markdown rendering.
	validSpec := sampleSpec("2026-12-07_01-qa")
	validSpec.QAScenarios = []contracts.QAScenario{
		{Flow: "User submits valid form", Expected: "201 Created returned", Type: "automated"},
		{Flow: "Inspect mobile layout", Expected: "No horizontal overflow", Type: "device"},
		{Flow: "Manual smoke check", Expected: "Toast notification appears"},
	}
	if err := validSpec.Validate(); err != nil {
		t.Fatalf("expected valid QAScenarios to pass Validate(): %v", err)
	}
	md := validSpec.RenderMarkdown()
	for _, want := range []string{
		"## QA SCENARIOS",
		"- `[automated]` User submits valid form — 201 Created returned",
		"- `[device]` Inspect mobile layout — No horizontal overflow",
		"- Manual smoke check — Toast notification appears",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("05-spec.md missing %q:\n%s", want, md)
		}
	}

	// Invalid entries fail Validate().
	badFlow := sampleSpec("2026-12-07_02-qa")
	badFlow.QAScenarios = []contracts.QAScenario{{Flow: " ", Expected: "ok"}}
	if err := badFlow.Validate(); err == nil {
		t.Fatal("expected empty flow to fail Validate()")
	}

	badExpected := sampleSpec("2026-12-07_03-qa")
	badExpected.QAScenarios = []contracts.QAScenario{{Flow: "run", Expected: ""}}
	if err := badExpected.Validate(); err == nil {
		t.Fatal("expected empty expected to fail Validate()")
	}

	badType := sampleSpec("2026-12-07_04-qa")
	badType.QAScenarios = []contracts.QAScenario{{Flow: "run", Expected: "ok", Type: "invalid"}}
	if err := badType.Validate(); err == nil {
		t.Fatal("expected invalid qa_scenarios type to fail Validate()")
	}

	// 2. PRBody rendering via PR_TEMPLATE.md (directly + via deliverRepositories).
	prBody, err := gitops.RenderPRBody("", gitops.PRTemplateData{
		RunID:        validSpec.RunID,
		Project:      "demo",
		Objective:    validSpec.Objective,
		Files:        validSpec.ChangePlan[0].Files,
		QAScenarios:  []string{"[automated] User submits valid form — 201 Created returned"},
		Gate1Summary: "PASS",
		Gate2Summary: "APPROVE",
	})
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	if !strings.Contains(prBody, "## Cenários de Teste (QA)") || !strings.Contains(prBody, "- [ ] [automated] User submits valid form — 201 Created returned") {
		t.Fatalf("PRBody missing QA scenarios section:\n%s", prBody)
	}

	// 3. End-to-end deliverRepositories populates QAScenarios into PR body passed to gh.
	bodyOutFile := filepath.Join(t.TempDir(), "captured-pr-body.md")
	fakeGH := writeFakeGHCapturingBody(t, bodyOutFile, "https://github.com/org/demo/pull/99")

	eng, _, _, repo := setupTestEnv(t, &fakeRunner{}, &fakeCheckRunner{})
	eng.deps.GHBinary = fakeGH
	eng.deps.Config.Delivery.PRProvider = "gh"
	eng.deps.PushFunc = func(_ context.Context, _ string, _ string) error { return nil }

	wtDir := filepath.Join(t.TempDir(), "wt")
	if err := gitops.CreateWorktree(context.Background(), repo, wtDir, "main"); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, "app.go"), []byte("package app\n\nfunc Hello() string { return \"qa\" }\n"), 0o644); err != nil {
		t.Fatalf("write app.go: %v", err)
	}

	sess := &RunSession{
		engine: eng,
		ctx:    context.Background(),
		runID:  validSpec.RunID,
		events: make(chan Event, 128),
	}
	rep, err := sess.deliverRepositories(
		"commit_push_pr",
		&validSpec,
		&contracts.Gate1Report{SchemaVersion: 1, Pass: 1, Passed: true},
		&contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"},
		&contracts.ConsolidationReport{SchemaVersion: 1, RunID: validSpec.RunID},
		[]string{"demo"},
		map[string]string{"demo": wtDir},
	)
	if err != nil {
		t.Fatalf("deliverRepositories: %v", err)
	}
	if len(rep.Repositories) != 1 || rep.Repositories[0].PRURL != "https://github.com/org/demo/pull/99" {
		t.Fatalf("unexpected delivery report: %+v", rep)
	}
	captured, err := os.ReadFile(bodyOutFile)
	if err != nil {
		t.Fatalf("read captured PR body: %v", err)
	}
	if !strings.Contains(string(captured), "## Cenários de Teste (QA)") || !strings.Contains(string(captured), "[device] Inspect mobile layout — No horizontal overflow") {
		t.Fatalf("deliverRepositories PR body missing QAScenarios:\n%s", captured)
	}
}

func writeFakeGHCapturingBody(t *testing.T, capturePath, prURL string) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		p := filepath.Join(dir, "gh.cmd")
		script := fmt.Sprintf("@echo off\r\nif \"%%1\"==\"--version\" (\r\n  echo gh version 2.50.0\r\n  exit /b 0\r\n)\r\n:loop\r\nif \"%%~1\"==\"\" goto done\r\nif \"%%~1\"==\"--body-file\" (\r\n  copy /Y \"%%~2\" \"%s\" >nul\r\n)\r\nshift\r\ngoto loop\r\n:done\r\necho %s\r\n", capturePath, prURL)
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake gh.cmd: %v", err)
		}
		return p
	}
	p := filepath.Join(dir, "gh")
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "gh version 2.50.0"
  exit 0
fi
while [ $# -gt 0 ]; do
  if [ "$1" = "--body-file" ]; then
    cp "$2" %q
    shift 2
    continue
  fi
  shift
done
echo %q
`, capturePath, prURL)
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}
	return p
}
