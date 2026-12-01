package contracts

import (
	"encoding/json"
	"testing"
)

func TestContractJSONSchemasAreValidJSON(t *testing.T) {
	schemas := map[string]string{
		"spec":          SpecJSONSchema,
		"review":        ReviewJSONSchema,
		"consolidation": ConsolidationJSONSchema,
	}
	for name, raw := range schemas {
		if !json.Valid([]byte(raw)) {
			t.Fatalf("%s JSON schema is not valid JSON", name)
		}
	}
}

func TestParseJSONAcceptsRawStructuredOutputWithoutMarkers(t *testing.T) {
	raw := `{"schema_version":1,"pass":1,"verdict":"approve","spec_compliance":{"priorities_respected":true,"constraints_violated":[],"missing_edge_cases":[]},"defects":[]}`
	rev, err := ParseJSON(raw, func(r *ReviewReport) error { return r.Validate() })
	if err != nil {
		t.Fatalf("ParseJSON raw failed: %v", err)
	}
	if rev.Verdict != "approve" {
		t.Fatalf("expected approve, got %q", rev.Verdict)
	}
}
