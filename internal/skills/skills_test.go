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
	write("projects/koda.md", "koda project rules")
	write("phases/discovery.md", "discovery phase rules")

	c := New(dir)
	composed, err := c.Compose(ComposeOptions{
		Stacks:            []string{"go"},
		ProjectIDs:        []string{"koda"},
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
		"projects/koda.md",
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
