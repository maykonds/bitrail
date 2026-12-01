package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestComposeExplicitLoadsIntentSkillWithoutPollutingDefaultCompose(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "global"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "phases"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "intent"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "global", "base.md"), []byte("global base"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "phases", "discovery.md"), []byte("phase discovery"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "intent", "intent-compiler.md"), []byte("INTENT COMPILER SENTINEL"), 0o644)

	c := New(dir)

	// Default Compose must NEVER auto-inject intent-compiler.md.
	def, err := c.Compose(ComposeOptions{Phase: "discovery"})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if strings.Contains(def.Render(), "INTENT COMPILER SENTINEL") {
		t.Fatal("default Compose must not auto-inject intent/intent-compiler.md")
	}

	// ComposeExplicit loads ONLY the requested skill.
	exp, err := c.ComposeExplicit("intent/intent-compiler.md")
	if err != nil {
		t.Fatalf("ComposeExplicit: %v", err)
	}
	if len(exp.Entries) != 1 || !strings.Contains(exp.Render(), "INTENT COMPILER SENTINEL") {
		t.Fatalf("unexpected explicit skill output: %+v", exp.Entries)
	}

	// Path traversal must be rejected.
	if _, err := c.ComposeExplicit("../secret.md"); err == nil {
		t.Fatal("expected error for path traversal in ComposeExplicit")
	}
}

func TestIntentEvalFixturesCompleteAndValid(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "evals", "intent", "fixtures.yaml"))
	if err != nil {
		t.Fatalf("read fixtures.yaml: %v", err)
	}
	var doc struct {
		SchemaVersion int    `yaml:"schema_version"`
		Skill         string `yaml:"skill"`
		SkillVersion  string `yaml:"skill_version"`
		Cases         []struct {
			ID                 string   `yaml:"id"`
			Name               string   `yaml:"name"`
			Input              string   `yaml:"input"`
			Proportionality    string   `yaml:"proportionality"`
			ExpectedProfile    string   `yaml:"expected_profile"`
			ExpectedInvariants []string `yaml:"expected_invariants"`
			ForbiddenFailures  []string `yaml:"forbidden_failures"`
		} `yaml:"cases"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal fixtures.yaml: %v", err)
	}
	if doc.SchemaVersion != 1 || doc.Skill != "intent/intent-compiler.md" {
		t.Fatalf("unexpected header: %+v", doc)
	}
	wantIDs := map[string]bool{"A": false, "B": false, "C": false, "D": false, "E": false, "F": false, "G": false, "H": false}
	for _, tc := range doc.Cases {
		if _, ok := wantIDs[tc.ID]; ok {
			wantIDs[tc.ID] = true
		}
		if strings.TrimSpace(tc.Input) == "" || len(tc.ExpectedInvariants) == 0 || len(tc.ForbiddenFailures) == 0 {
			t.Fatalf("case %s incomplete: %+v", tc.ID, tc)
		}
	}
	for id, found := range wantIDs {
		if !found {
			t.Fatalf("required fixture case %s missing from evals/intent/fixtures.yaml", id)
		}
	}
}
