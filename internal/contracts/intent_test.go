package contracts

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestIntentIRValidateAndProjections(t *testing.T) {
	if !json.Valid([]byte(IntentIRJSONSchema)) {
		t.Fatal("IntentIRJSONSchema is not valid JSON")
	}

	ir := &IntentIR{
		SchemaVersion:   1,
		SkillVersion:    "1.0.0",
		CompilationMode: IntentModeCompile,
		OriginalRequest: "A aplicação está lenta, implemente Redis.",
		Objective:       "Melhorar latência das requisições críticas com base em diagnóstico.",
		KnownFacts: []ProvenancedFact{
			{Statement: "Usuário reportou lentidão", Provenance: ProvenanceUserReported},
		},
		Hypotheses:                []string{"Gargalo pode estar em queries SQL sem índice"},
		Unknowns:                  []string{"Baseline p95 atual"},
		Constraints:               []string{"Não adicionar infra externa sem evidência"},
		InvestigationRequirements: []string{"Coletar profiling antes de propor cache"},
		AcceptanceCriteria:        []string{"Baseline medido e gargalo confirmado"},
		RecommendedProfile:        "standard",
	}
	if err := ir.Validate(); err != nil {
		t.Fatalf("expected valid IntentIR, got %v", err)
	}

	disc := ir.ProjectForDiscovery()
	for _, want := range []string{"Hypotheses to Verify", "queries SQL", "Investigation Requirements", "Constraints"} {
		if !strings.Contains(disc, want) {
			t.Fatalf("Discovery projection missing %q:\n%s", want, disc)
		}
	}
	if strings.Contains(disc, "Acceptance Criteria") {
		t.Fatalf("Discovery projection should stay focused and omit Spec-only sections:\n%s", disc)
	}

	spec := ir.ProjectForSpec()
	for _, want := range []string{"Original Request", "Acceptance Criteria", "Constraints"} {
		if !strings.Contains(spec, want) {
			t.Fatalf("Spec projection missing %q:\n%s", want, spec)
		}
	}

	// Missing original_request must fail.
	bad := *ir
	bad.OriginalRequest = ""
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for empty original_request")
	}

	// Invalid provenance must fail.
	badProv := *ir
	badProv.KnownFacts = []ProvenancedFact{{Statement: "x", Provenance: "invented"}}
	if err := badProv.Validate(); err == nil {
		t.Fatal("expected error for invalid provenance")
	}
}
