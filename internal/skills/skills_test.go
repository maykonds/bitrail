package skills

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestComposerFourLayerOrderAndDedup(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	write("global/base.md", "global base rules")
	write("global/extra.md", "global extra rules")
	write("stacks/go.md", "go stack rules")
	write("projects/bitrail.md", "bitrail project rules")
	write("phases/discovery.md", "discovery phase rules")

	c := New(dir)
	composed, err := c.Compose(ComposeOptions{
		Stacks:            []string{"go"},
		ProjectIDs:        []string{"bitrail"},
		ProjectSkillPaths: []string{"stacks/go.md"}, // duplicate of stack layer, must be deduplicated
		Phase:             "discovery",
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}

	wantOrder := []string{
		"global/base.md",
		"global/extra.md",
		"stacks/go.md",
		"projects/bitrail.md",
		"phases/discovery.md",
	}
	if got := composed.LoadedFiles(); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("LoadedFiles = %v, want %v", got, wantOrder)
	}

	rendered := composed.Render()
	if !strings.Contains(rendered, "global base rules") || !strings.Contains(rendered, "discovery phase rules") {
		t.Fatalf("unexpected rendered skills:\n%s", rendered)
	}

	// Missing explicitly requested phase must fail.
	if _, err := c.Compose(ComposeOptions{Phase: "missing-phase"}); err == nil {
		t.Fatal("expected error for missing phase skill")
	}

	// Path traversal must fail.
	if _, err := c.Compose(ComposeOptions{ProjectSkillPaths: []string{"../secret.md"}}); err == nil {
		t.Fatal("expected error for path traversal in project skill path")
	}
}

func TestPhaseSchemaHintFromPhaseLayer(t *testing.T) {
	c := ComposedSkills{Entries: []SkillEntry{
		{Layer: "global", RelPath: "global/base.md", Content: "```json\n{\"wrong\":1}\n```"},
		{Layer: "phase", RelPath: "phases/x.md", Content: "# Fase\n\ntext\n\n```json\n{\n  \"schema_version\": 1\n}\n```\nafter"},
	}}
	if got := c.PhaseSchemaHint(); got != "{\n  \"schema_version\": 1\n}" {
		t.Fatalf("unexpected hint %q", got)
	}
	if got := (ComposedSkills{Entries: []SkillEntry{{Layer: "phase", Content: "no schema"}}}).PhaseSchemaHint(); got != "" {
		t.Fatalf("expected empty hint, got %q", got)
	}
}

func TestPhaseSchemaHintShippedTemplates(t *testing.T) {
	for _, phase := range []string{"discovery", "spec", "critic", "consolidate"} {
		composed, err := New("../../templates/skills").Compose(ComposeOptions{Phase: phase})
		if err != nil {
			t.Fatalf("compose %s: %v", phase, err)
		}
		hint := composed.PhaseSchemaHint()
		if !strings.Contains(hint, "\"schema_version\"") {
			t.Fatalf("phase %s: schema hint missing schema_version: %q", phase, hint)
		}
	}
}

func TestComposeFallsBackToEmbeddedBuiltinSkills(t *testing.T) {
	dir := t.TempDir() // an old home: no phases/triage.md, no stacks/x.md
	got, err := New(dir).Compose(ComposeOptions{Phase: "triage", PhaseOnly: true})
	if err != nil || len(got.Entries) != 1 || !strings.Contains(got.Entries[0].Content, "Triage") {
		t.Fatalf("embedded phase fallback: %+v %v", got, err)
	}
	if _, err := New(dir).Compose(ComposeOptions{Phase: "does-not-exist", PhaseOnly: true}); err == nil {
		t.Fatal("unknown phase must still fail")
	}
	if IsBuiltin("stacks/go.md") || IsBuiltin("global/base.md") || !IsBuiltin("intent/intent-compiler.md") {
		t.Fatal("only phases/ and intent/ are bitrail-owned")
	}
}
