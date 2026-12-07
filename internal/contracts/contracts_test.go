package contracts

import (
	"strings"
	"testing"
)

func TestExtractJSONMarkersAndFallback(t *testing.T) {
	marked := "Resumo técnico\n<<<BITRAIL_JSON_START>>>\n{\"schema_version\":1,\"ok\":true}\n<<<BITRAIL_JSON_END>>>\nFim"
	got, err := ExtractJSON(marked)
	if err != nil {
		t.Fatalf("ExtractJSON markers: %v", err)
	}
	if string(got) != `{"schema_version":1,"ok":true}` {
		t.Fatalf("unexpected extracted payload: %s", string(got))
	}

	fenced := "Texto\n```json\n{\"first\":1}\n```\nMais texto\n```json\n{\"second\":2}\n```"
	got, err = ExtractJSON(fenced)
	if err != nil {
		t.Fatalf("ExtractJSON fenced fallback: %v", err)
	}
	if string(got) != `{"second":2}` {
		t.Fatalf("expected last fenced JSON block, got %s", string(got))
	}

	fencedInsideMarkers := "Resumo\n<<<BITRAIL_JSON_START>>>\n```json\n{\"schema_version\":1,\"wrapped\":true}\n```\n<<<BITRAIL_JSON_END>>>"
	got, err = ExtractJSON(fencedInsideMarkers)
	if err != nil {
		t.Fatalf("ExtractJSON fenced inside markers: %v", err)
	}
	if string(got) != `{"schema_version":1,"wrapped":true}` {
		t.Fatalf("unexpected extracted fenced marker payload: %s", string(got))
	}

	badMarked := "<<<BITRAIL_JSON_START>>>\n{broken json\n<<<BITRAIL_JSON_END>>>"
	if _, err := ExtractJSON(badMarked); err == nil {
		t.Fatal("expected error for invalid JSON inside markers")
	}
}

func TestQuestionsReportInvariants(t *testing.T) {
	// Valid ready_for_spec with 0 questions.
	readyRaw := `<<<BITRAIL_JSON_START>>>
{
  "schema_version": 1,
  "run_id": "2026-11-28_01-test",
  "status": "ready_for_spec",
  "affected_projects": ["api"],
  "discovered_files": [],
  "referenced_past_specs": [],
  "assumptions": [],
  "questions": []
}
<<<BITRAIL_JSON_END>>>`
	q, err := ParseJSON(readyRaw, (*QuestionsReport).Validate)
	if err != nil {
		t.Fatalf("valid ready_for_spec failed: %v", err)
	}
	if q.Status != "ready_for_spec" {
		t.Fatalf("unexpected status: %s", q.Status)
	}

	// Invalid: ready_for_spec with a question.
	invalidReady := &QuestionsReport{
		SchemaVersion: 1,
		RunID:         "2026-11-28_01-test",
		Status:        "ready_for_spec",
		Questions: []Question{
			{ID: "q1", Question: "?", WhyItMatters: "x", Type: "free_text"},
		},
	}
	if err := invalidReady.Validate(); err == nil {
		t.Fatal("expected error when status==ready_for_spec has questions")
	}

	// Invalid: > 5 questions.
	tooMany := &QuestionsReport{
		SchemaVersion: 1,
		RunID:         "2026-11-28_01-test",
		Status:        "needs_clarification",
		Questions:     make([]Question, 6),
	}
	for i := range tooMany.Questions {
		tooMany.Questions[i] = Question{ID: "q", Question: "?", WhyItMatters: "x", Type: "free_text"}
	}
	if err := tooMany.Validate(); err == nil {
		t.Fatal("expected error when questions > 5")
	}
}

func TestQuestionsReportV2AssumptionsImpactMapAndLowConfidenceForce(t *testing.T) {
	// 1. Backward-compatible v1 string assumptions unmarshal as high confidence.
	v1Raw := `<<<BITRAIL_JSON_START>>>
{
  "schema_version": 1,
  "run_id": "2026-12-03_01-v1",
  "status": "ready_for_spec",
  "affected_projects": ["api"],
  "assumptions": ["Legacy cron is disabled"],
  "questions": []
}
<<<BITRAIL_JSON_END>>>`
	q1, err := ParseJSON(v1Raw, (*QuestionsReport).Validate)
	if err != nil {
		t.Fatalf("ParseJSON v1 assumptions: %v", err)
	}
	if q1.Status != "ready_for_spec" || len(q1.Assumptions) != 1 || q1.Assumptions[0].ID != "A1" || q1.Assumptions[0].Confidence != ConfidenceHigh {
		t.Fatalf("unexpected v1 assumption parse: %+v", q1)
	}

	// 2. Contract B v2: low-confidence assumption without corresponding question forces needs_clarification.
	v2LowRaw := `<<<BITRAIL_JSON_START>>>
{
  "schema_version": 2,
  "run_id": "2026-12-03_02-v2",
  "status": "ready_for_spec",
  "affected_projects": ["legacy-zf1"],
  "impact_map": {
    "entry_points": ["PedidoController::fecharAction"],
    "callers": ["cron/fechamento.php:42"],
    "data_writes": ["pedidos"],
    "side_effects": ["fila_nfe"],
    "contracts_touched": ["Pedido::calcularTotal"],
    "unknowns": ["se cron roda em paralelo"]
  },
  "assumptions": [
    {"id": "A1", "text": "Tabela pedidos usa UTC", "confidence": "high", "evidence": "config/db.ini"},
    {"id": "A2", "text": "cron/fechamento.php não chama calcularTotal com desconto negativo", "confidence": "low", "evidence": "sem validação no cron"}
  ],
  "questions": []
}
<<<BITRAIL_JSON_END>>>`
	q2, err := ParseJSON(v2LowRaw, (*QuestionsReport).Validate)
	if err != nil {
		t.Fatalf("ParseJSON v2 low assumption: %v", err)
	}
	if q2.Status != "needs_clarification" {
		t.Fatalf("expected low assumption without question to force needs_clarification, got %q", q2.Status)
	}
	if q2.ImpactMap == nil || len(q2.ImpactMap.RemainingUnknowns()) != 1 {
		t.Fatalf("expected impact_map unknowns preserved, got %+v", q2.ImpactMap)
	}

	// 3. FalseAssumptions extracts rejected assumptions from AnswersReport.
	ans := &AnswersReport{
		SchemaVersion: 2,
		RunID:         "2026-12-03_02-v2",
		AssumptionDecisions: []AssumptionDecision{
			{AssumptionID: "A1", Confirmed: true},
			{AssumptionID: "A2", Confirmed: false},
		},
	}
	if err := ans.Validate(); err != nil {
		t.Fatalf("AnswersReport.Validate: %v", err)
	}
	falseList := ans.FalseAssumptions(q2)
	if len(falseList) != 1 || falseList[0].ID != "A2" || !strings.Contains(falseList[0].Text, "desconto negativo") {
		t.Fatalf("unexpected FalseAssumptions: %+v", falseList)
	}
}

func TestSpecCharacterizationAndVerifiableDoneWhenJSON(t *testing.T) {
	raw := `<<<BITRAIL_JSON_START>>>
{
  "schema_version": 2,
  "run_id": "2026-12-03_03-spec",
  "title": "Protect legacy discount",
  "commit_type": "fix",
  "branch_slug": "legacy-discount",
  "objective": "Fix zero division in discount",
  "execution_order": ["legacy"],
  "change_plan": [
    {
      "project": "legacy",
      "files": [{"path": "billing/discount.go", "action": "modify", "intent": "guard zero total"}],
      "verification_commands": ["go test ./..."]
    }
  ],
  "characterization": [
    {
      "project": "legacy",
      "test_path": "billing/discount_char_test.go",
      "covers": ["billing/discount.go"],
      "expected_behavior_change": ["TestZeroTotal"]
    }
  ],
  "done_when": [
    {"criterion": "Zero total returns 0", "verify": "go test -run TestZeroTotal ./...", "project": "legacy"},
    "Cron log format preserved"
  ]
}
<<<BITRAIL_JSON_END>>>`
	sp, err := ParseJSON(raw, (*Spec).Validate)
	if err != nil {
		t.Fatalf("ParseJSON Spec v2: %v", err)
	}
	if len(sp.Characterization) != 1 || sp.Characterization[0].TestPath != "billing/discount_char_test.go" {
		t.Fatalf("unexpected characterization: %+v", sp.Characterization)
	}
	if len(sp.VerifiableDoneWhen()) != 1 || sp.VerifiableDoneWhen()[0].Verify != "go test -run TestZeroTotal ./..." {
		t.Fatalf("unexpected verifiable done_when: %+v", sp.VerifiableDoneWhen())
	}
	if len(sp.ManualDoneWhen()) != 1 || sp.ManualDoneWhen()[0] != "Cron log format preserved" {
		t.Fatalf("unexpected manual done_when: %+v", sp.ManualDoneWhen())
	}
	md := sp.RenderMarkdown()
	if !strings.Contains(md, "## CHARACTERIZATION TESTS") || !strings.Contains(md, "discount_char_test.go") {
		t.Fatalf("RenderMarkdown missing characterization section:\n%s", md)
	}
}

func TestReviewReportForcesRejectOnBlockerOrMajor(t *testing.T) {
	// Even if LLM returns verdict="approve", Go MUST force verdict="reject" on blocker/major.
	raw := `<<<BITRAIL_JSON_START>>>
{
  "schema_version": 1,
  "pass": 1,
  "verdict": "approve",
  "spec_compliance": {
    "priorities_respected": true,
    "constraints_violated": [],
    "missing_edge_cases": ["timeout"]
  },
  "defects": [
    {
      "id": "d1",
      "severity": "major",
      "project": "api",
      "file": "handler.go",
      "line_hint": "10-20",
      "issue": "missing timeout handling",
      "expected": "context timeout"
    }
  ]
}
<<<BITRAIL_JSON_END>>>`

	rev, err := ParseJSON(raw, (*ReviewReport).Validate)
	if err != nil {
		t.Fatalf("ParseJSON review: %v", err)
	}
	if rev.Verdict != "reject" {
		t.Fatalf("expected verdict forced to 'reject' for major defect, got %q", rev.Verdict)
	}

	// Minor-only defects can remain approved.
	minorOnly := &ReviewReport{
		SchemaVersion: 1,
		Pass:          1,
		Verdict:       "approve",
		Defects: []Defect{
			{ID: "d1", Severity: "minor", Issue: "small naming polish"},
		},
	}
	if err := minorOnly.Validate(); err != nil {
		t.Fatalf("minor-only review validate: %v", err)
	}
	if minorOnly.Verdict != "approve" {
		t.Fatalf("expected minor-only review to remain 'approve', got %q", minorOnly.Verdict)
	}
}

func TestSpecValidateAndRenderMarkdown(t *testing.T) {
	spec := &Spec{
		SchemaVersion:  1,
		RunID:          "2026-11-28_01-webhook",
		Title:          "Idempotency on Webhook",
		CommitType:     "fix",
		BranchSlug:     "webhook-idempotency",
		Objective:      "Enforce idempotency by event_id.",
		Priorities:     []string{"1. Correctness", "2. Simplicity"},
		Constraints:    []string{"No new dependencies"},
		ExecutionOrder: []string{"api"},
		ChangePlan: []ProjectChangePlan{
			{
				Project: "api",
				Files: []FileChange{
					{Path: "internal/webhook.go", Action: "modify", Intent: "check event_id before processing"},
				},
				VerificationCommands: []string{"go test ./..."},
			},
		},
		DoneWhen: []DoneWhenItem{{Criterion: "Gate 1 exit code 0"}},
	}

	if err := spec.Validate(); err != nil {
		t.Fatalf("Spec.Validate: %v", err)
	}
	md := spec.RenderMarkdown()
	for _, want := range []string{"# SPEC — Idempotency on Webhook", "## OBJECTIVE", "## CHANGE PLAN", "`modify` `internal/webhook.go`"} {
		if !strings.Contains(md, want) {
			t.Errorf("rendered markdown missing %q", want)
		}
	}
}

func TestSpecValidateDoneWhenBySchemaVersion(t *testing.T) {
	baseSpec := func(schemaVersion int, doneWhen []DoneWhenItem) *Spec {
		return &Spec{
			SchemaVersion:  schemaVersion,
			RunID:          "2026-12-07_01-donewhen",
			Title:          "DoneWhen validation",
			CommitType:     "feat",
			BranchSlug:     "donewhen-validation",
			Objective:      "Ensure schema_version 2 requires done_when.",
			ExecutionOrder: []string{"api"},
			ChangePlan: []ProjectChangePlan{
				{
					Project: "api",
					Files: []FileChange{
						{Path: "internal/handler.go", Action: "modify", Intent: "update handler"},
					},
				},
			},
			DoneWhen: doneWhen,
		}
	}

	// v1 empty done_when still passes (backward-compatible).
	if err := baseSpec(1, nil).Validate(); err != nil {
		t.Fatalf("expected v1 spec with empty done_when to pass, got: %v", err)
	}

	// v2 empty done_when fails with clear error.
	if err := baseSpec(2, nil).Validate(); err == nil {
		t.Fatal("expected v2 spec with empty done_when to fail")
	} else if !strings.Contains(err.Error(), "done_when") {
		t.Fatalf("expected error to mention done_when, got: %v", err)
	}

	// v2 with at least 1 done_when passes.
	if err := baseSpec(2, []DoneWhenItem{{Criterion: "All tests pass"}}).Validate(); err != nil {
		t.Fatalf("expected v2 spec with done_when to pass, got: %v", err)
	}
}

func TestConsolidationAndDeliveryValidation(t *testing.T) {
	cons := &ConsolidationReport{
		SchemaVersion: 1,
		RunID:         "2026-11-28_01-test",
		MemoryUpdates: []MemoryUpdate{
			{Project: "api", File: ".bitrail/rules.md", Action: "noop", Reason: "trivial change"},
		},
	}
	if err := cons.Validate(); err != nil {
		t.Fatalf("ConsolidationReport.Validate: %v", err)
	}

	consBad := &ConsolidationReport{
		SchemaVersion: 1,
		RunID:         "2026-11-28_01-test",
		MemoryUpdates: []MemoryUpdate{
			{Project: "api", File: "README.md", Action: "upsert_section"},
		},
	}
	if err := consBad.Validate(); err == nil {
		t.Fatal("expected error for non-.bitrail target file")
	}

	deliv := &DeliveryReport{
		SchemaVersion: 1,
		RunID:         "2026-11-28_01-test",
		Strategy:      "commit_push_pr",
	}
	if err := deliv.Validate(); err != nil {
		t.Fatalf("DeliveryReport.Validate: %v", err)
	}
}

func TestParseJSONDeterministicRepairs(t *testing.T) {
	type payload struct {
		Name  string   `json:"name"`
		Items []string `json:"items"`
	}
	const S, E = JSONStartMarker, JSONEndMarker
	cases := []struct {
		name      string
		raw       string
		wantName  string
		wantItems int
		wantErr   bool
	}{
		{"start without end", "# Doc\nprose\n" + S + "\n{\"name\":\"a\",\"items\":[\"x\"]}\n", "a", 1, false},
		{"start without end with trailing prose", "md\n" + S + "\n{\"name\":\"a\",\"items\":[]}\nthat's all", "a", 0, false},
		{"fence inside markers", S + "\n```json\n{\"name\":\"b\",\"items\":[]}\n```\n" + E, "b", 0, false},
		{"trailing commas", S + "\n{\"name\":\"c\",\"items\":[\"x\",\"y\",],}\n" + E, "c", 2, false},
		{"comma inside string preserved", S + "{\"name\":\"a,]\",\"items\":[\"x\",],}" + E, "a,]", 1, false},
		{"typographic quotes", S + "{“name”: “d”, \"items\": [\"he said “hi”\"]}" + E, "d", 1, false},
		{"unterminated fence without markers", "text\n```json\n{\"name\":\"e\",\"items\":[\"z\",]}\n", "e", 1, false},
		{"truncated mid-object stays an error", "md\n" + S + "\n{\"name\":\"f\",\"items\":[", "", 0, true},
		{"no json at all", "just markdown", "", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseJSON[payload](tc.raw, nil)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseJSON: %v", err)
			}
			if got.Name != tc.wantName || len(got.Items) != tc.wantItems {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestParseJSONRepairStillRunsValidate(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}
	raw := JSONStartMarker + "{\"name\":\"\",}" // repairable syntax, invalid contract
	_, err := ParseJSON(raw, func(p *payload) error {
		if p.Name == "" {
			return errTestEmptyName
		}
		return nil
	})
	if err == nil {
		t.Fatal("repaired payload must still be rejected by validate")
	}
}

var errTestEmptyName = &testError{"name required"}

type testError struct{ s string }

func (e *testError) Error() string { return e.s }
