package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type phaseFixturesFile struct {
	SchemaVersion int            `yaml:"schema_version"`
	Fixtures      []phaseFixture `yaml:"fixtures"`
}

type phaseFixture struct {
	ID                  string `yaml:"id"`
	Name                string `yaml:"name"`
	Phase               string `yaml:"phase"`
	RawOutput           string `yaml:"raw_output"`
	ExpectValid         bool   `yaml:"expect_valid"`
	ExpectErrorContains string `yaml:"expect_error_contains"`
	ExpectStatus        string `yaml:"expect_status"`
	ExpectVerdict       string `yaml:"expect_verdict"`
}

func TestPhaseEvalFixtures(t *testing.T) {
	path := filepath.Join("..", "..", "evals", "phases", "fixtures.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	var file phaseFixturesFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if file.SchemaVersion != 1 {
		t.Fatalf("unexpected schema_version %d in %s", file.SchemaVersion, path)
	}
	if len(file.Fixtures) < 8 {
		t.Fatalf("expected at least 8 fixtures, got %d", len(file.Fixtures))
	}

	seenIDs := make(map[string]bool, len(file.Fixtures))
	seenPhases := make(map[string]bool, 4)

	for _, fx := range file.Fixtures {
		if strings.TrimSpace(fx.ID) == "" {
			t.Fatal("fixture with empty id")
		}
		if seenIDs[fx.ID] {
			t.Fatalf("duplicate fixture id %q", fx.ID)
		}
		seenIDs[fx.ID] = true
		seenPhases[fx.Phase] = true

		t.Run(fx.ID+"_"+fx.Phase, func(t *testing.T) {
			switch fx.Phase {
			case "discovery":
				got, err := ParseJSON(fx.RawOutput, (*QuestionsReport).Validate)
				assertPhaseFixtureOutcome(t, fx, err)
				if fx.ExpectValid && fx.ExpectStatus != "" && got.Status != fx.ExpectStatus {
					t.Fatalf("%s: expected status %q, got %q", fx.Name, fx.ExpectStatus, got.Status)
				}
			case "spec":
				_, err := ParseJSON(fx.RawOutput, (*Spec).Validate)
				assertPhaseFixtureOutcome(t, fx, err)
			case "critic":
				got, err := ParseJSON(fx.RawOutput, (*ReviewReport).Validate)
				assertPhaseFixtureOutcome(t, fx, err)
				if fx.ExpectValid && fx.ExpectVerdict != "" && got.Verdict != fx.ExpectVerdict {
					t.Fatalf("%s: expected verdict %q, got %q", fx.Name, fx.ExpectVerdict, got.Verdict)
				}
			case "consolidate":
				_, err := ParseJSON(fx.RawOutput, (*ConsolidationReport).Validate)
				assertPhaseFixtureOutcome(t, fx, err)
			default:
				t.Fatalf("unknown phase %q in fixture %s", fx.Phase, fx.ID)
			}
		})
	}

	for _, reqPhase := range []string{"discovery", "spec", "critic", "consolidate"} {
		if !seenPhases[reqPhase] {
			t.Errorf("fixtures.yaml missing coverage for phase %q", reqPhase)
		}
	}
}

func assertPhaseFixtureOutcome(t *testing.T, fx phaseFixture, err error) {
	t.Helper()
	if fx.ExpectValid {
		if err != nil {
			t.Fatalf("%s: expected valid contract, got error: %v", fx.Name, err)
		}
		if fx.ExpectErrorContains != "" {
			t.Fatalf("%s: fixture sets expect_error_contains with expect_valid=true", fx.Name)
		}
		return
	}
	if err == nil {
		t.Fatalf("%s: expected validation error, got nil", fx.Name)
	}
	if fx.ExpectErrorContains != "" && !strings.Contains(err.Error(), fx.ExpectErrorContains) {
		t.Fatalf("%s: expected error containing %q, got %q", fx.Name, fx.ExpectErrorContains, err.Error())
	}
}
