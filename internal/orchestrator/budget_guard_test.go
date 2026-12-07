package orchestrator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bitrail/internal/agents"
	"bitrail/internal/contracts"
)

func bloat(t *testing.T, workDir, rel string, lines int) {
	t.Helper()
	full := filepath.Join(workDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "- line %d\n", i)
	}
	if err := os.WriteFile(full, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBudgetGuardSingleCallForAllProjects(t *testing.T) {
	runner := &fakeRunner{}
	runner.handler = func(idx int, req agents.Request) (string, error) {
		for _, want := range []string{"`@alpha/.bitrail/rules.md`", "`@beta/.bitrail/rules.md`"} {
			if !strings.Contains(req.Prompt, want) {
				t.Errorf("compaction prompt missing %s", want)
			}
		}
		return wrapJSON(t, "", contracts.CompactionReport{SchemaVersion: 1, Files: map[string]string{
			"@alpha/.bitrail/rules.md": "# Rules\n- compacted alpha\n",
			"@beta/.bitrail/rules.md":  "# Rules\n- compacted beta\n",
			"@beta/AGENTS.md":       "HIJACK: not a violated file\n",
			"@gamma/.bitrail/rules.md": "HIJACK: unknown project\n",
		}}), nil
	}
	eng, _, _ := setupMultiRepoEnv(t, runner, &fakeCheckRunner{}, "alpha", "beta")
	workDirs := map[string]string{"alpha": t.TempDir(), "beta": t.TempDir()}
	for _, wd := range workDirs {
		bloat(t, wd, ".bitrail/rules.md", 200)
	}
	if err := os.WriteFile(filepath.Join(workDirs["beta"], "AGENTS.md"), []byte("# Agents\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s := &RunSession{engine: eng, ctx: context.Background(), events: make(chan Event, 64)}
	if err := s.runBudgetGuard("", []string{"alpha", "beta"}, workDirs); err != nil {
		t.Fatalf("runBudgetGuard: %v", err)
	}
	if n := len(runner.Calls()); n != 1 {
		t.Fatalf("expected exactly 1 compaction call for 2 projects, got %d", n)
	}
	for proj, wd := range workDirs {
		data, _ := os.ReadFile(filepath.Join(wd, ".bitrail", "rules.md"))
		if !strings.Contains(string(data), "compacted "+proj) {
			t.Fatalf("@%s rules.md not compacted: %q", proj, data)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(workDirs["beta"], "AGENTS.md")); strings.Contains(string(data), "HIJACK") {
		t.Fatal("non-violated file must not be overwritten")
	}
	close(s.events)
	rejected := 0
	for ev := range s.events {
		if strings.Contains(ev.Message, "rejected compaction target") {
			rejected++
		}
	}
	if rejected != 2 {
		t.Fatalf("expected 2 rejected targets, got %d", rejected)
	}
}

func TestCompactionKeysRejectTraversal(t *testing.T) {
	for key, wantOK := range map[string]bool{
		".bitrail/rules.md":                true,
		"@alpha/.bitrail/rules.md":         true,
		"@alpha/AGENTS.md":              true,
		"@alpha/../beta/.bitrail/rules.md": false,
		"@alpha/../../etc/passwd":       false,
		"@../.bitrail/rules.md":            false,
		"@alpha/src/main.go":            false,
		"/etc/passwd":                   false,
	} {
		if _, _, ok := contracts.SplitCompactionKey(key); ok != wantOK {
			t.Errorf("SplitCompactionKey(%q) ok=%v, want %v", key, ok, wantOK)
		}
	}
	report := &contracts.CompactionReport{SchemaVersion: 1, Files: map[string]string{"@alpha/../../etc/passwd": "x"}}
	if err := report.Validate(); err == nil {
		t.Fatal("traversal key must fail contract validation")
	}
}
