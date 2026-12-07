package orchestrator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bitrail/internal/contracts"
)

func rejectWith(defects ...contracts.Defect) *contracts.ReviewReport {
	return &contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "reject", Defects: defects}
}

func TestGrantScopeExtensionsRules(t *testing.T) {
	spec := multiRepoSpec("r", "alpha", "beta")
	review := rejectWith(
		contracts.Defect{ID: "D1", Severity: "major", Project: "alpha", File: "wiring.go",
			ScopeExtension: []string{"wiring.go", "./iface/repo.go", "alpha/caller.go", "alpha.go"}},
		contracts.Defect{ID: "D2", Severity: "minor", Project: "alpha", ScopeExtension: []string{"minor.go"}},
		contracts.Defect{ID: "D3", Severity: "blocker", Project: "beta",
			ScopeExtension: []string{"../escape.go", "/abs.go", ".bitrail/rules.md", "AGENTS.md"}},
		contracts.Defect{ID: "D4", Severity: "major", ScopeExtension: []string{"x.go"}}, // unattributable
		contracts.Defect{ID: "D5", Severity: "major", Project: "alpha", File: "a.go"},   // no extension
	)
	all, granted, refused := grantScopeExtensions(review, &spec, spec.ExecutionOrder, nil)

	var got []string
	for _, e := range granted {
		got = append(got, e.Project+":"+e.File+":"+e.DefectID)
	}
	want := "alpha:wiring.go:D1 alpha:iface/repo.go:D1 alpha:caller.go:D1"
	if strings.Join(got, " ") != want {
		t.Fatalf("granted = %v, want %s", got, want)
	}
	if len(all) != 3 {
		t.Fatalf("all = %v", all)
	}
	if len(refused) != 6 { // D2 severity, 4x D3 paths, D4 project
		t.Fatalf("refused = %v", refused)
	}

	// Cumulative and idempotent: re-granting the same review adds nothing.
	all2, granted2, _ := grantScopeExtensions(review, &spec, spec.ExecutionOrder, all)
	if len(granted2) != 0 || len(all2) != 3 {
		t.Fatalf("regrant: granted=%v all=%v", granted2, all2)
	}

	// Approved reviews never grant.
	if _, g, _ := grantScopeExtensions(&contracts.ReviewReport{Verdict: "approve", Defects: review.Defects}, &spec, spec.ExecutionOrder, nil); len(g) != 0 {
		t.Fatalf("approve granted %v", g)
	}
}

func TestGrantScopeExtensionsCap(t *testing.T) {
	spec := multiRepoSpec("r", "alpha")
	var files []string
	for i := 0; i < maxScopeExtensionFiles+3; i++ {
		files = append(files, filepath.Join("pkg", string(rune('a'+i))+".go"))
	}
	all, _, refused := grantScopeExtensions(rejectWith(contracts.Defect{ID: "D1", Severity: "major", Project: "alpha", ScopeExtension: files}), &spec, spec.ExecutionOrder, nil)
	if len(all) != maxScopeExtensionFiles || len(refused) != 3 {
		t.Fatalf("all=%d refused=%d", len(all), len(refused))
	}
}

func TestEffectivePlanAndPrompt(t *testing.T) {
	spec := multiRepoSpec("r", "alpha", "beta")
	exts := []contracts.ScopeExtension{{Project: "alpha", File: "wiring.go", DefectID: "D1", Pass: 1}}
	plan, _ := effectivePlan(&spec, "alpha", exts)
	if len(plan.Files) != 2 || plan.Files[1].Path != "wiring.go" {
		t.Fatalf("alpha plan = %+v", plan.Files)
	}
	if len(spec.ChangePlan[0].Files) != 1 {
		t.Fatal("effectivePlan mutated the spec")
	}
	if p, _ := effectivePlan(&spec, "beta", exts); len(p.Files) != 1 {
		t.Fatalf("beta plan = %+v", p.Files)
	}
	prompt := buildExecutePrompt("", "", plan, &projectFailures{}, nil, "", nil)
	if !strings.Contains(prompt, "`wiring.go` — scope extension granted by Blind Critic D1") {
		t.Fatalf("extension missing from fix prompt:\n%s", prompt)
	}
}

func TestPriorFailurePlanDropsExtendedViolations(t *testing.T) {
	spec := multiRepoSpec("r", "alpha")
	failed := &contracts.Gate1Report{SchemaVersion: 1, Pass: 2, Passed: false,
		ScopeViolations: []contracts.ScopeViolation{{Project: "alpha", File: "wiring.go", Status: "M"}},
		ProjectChecks:   []contracts.ProjectCheck{{Project: "alpha", Command: "check-alpha", ExitCode: 0}},
	}
	exts := []contracts.ScopeExtension{{Project: "alpha", File: "wiring.go", DefectID: "D1"}}
	if p := priorFailurePlan(&resumePoint{gate1: failed}, &spec, spec.ExecutionOrder, exts); p != nil {
		t.Fatalf("covered violation still reported: %+v", p.byProject["alpha"])
	}
	if p := priorFailurePlan(&resumePoint{gate1: failed}, &spec, spec.ExecutionOrder, nil); p == nil || len(p.failuresFor("alpha").Scope) != 1 {
		t.Fatal("without extensions the violation must remain")
	}
	if failed.Passed || len(failed.ScopeViolations) != 1 {
		t.Fatal("dropExtendedViolations mutated the persisted report")
	}
}

func TestGate1HonorsScopeExtensions(t *testing.T) {
	s, workDirs := gate1Session(t, &commandCheckRunner{}, "alpha")
	s.engine.deps.Config.Guardrails.EnforceDiffScopeGuard = true
	spec := multiRepoSpec("r", "alpha")
	if err := os.WriteFile(filepath.Join(workDirs["alpha"], "wiring.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := s.runGate1(1, &spec, []string{"alpha"}, workDirs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Passed || len(report.ScopeViolations) != 1 || report.ScopeViolations[0].File != "wiring.go" {
		t.Fatalf("expected wiring.go violation without extension: %+v", report)
	}

	exts := []contracts.ScopeExtension{{Project: "alpha", File: "wiring.go", DefectID: "D1", Pass: 1}}
	report, err = s.runGate1(2, &spec, []string{"alpha"}, workDirs, exts)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Passed || len(report.ScopeViolations) != 0 {
		t.Fatalf("extension not honored: %+v", report)
	}
	if len(report.ScopeExtensions) != 1 || report.ScopeExtensions[0].DefectID != "D1" {
		t.Fatalf("06-gate1.json must record the applied extensions: %+v", report.ScopeExtensions)
	}
}

func TestLoadScopeExtensionsSanitizes(t *testing.T) {
	raw := []byte(`{"schema_version":1,"extensions":[
		{"project":"alpha","file":"./a.go","defect_id":"D1"},
		{"project":"alpha","file":"../x.go","defect_id":"D1"},
		{"project":"alpha","file":".bitrail/rules.md","defect_id":"D1"},
		{"project":"","file":"b.go","defect_id":"D1"}]}`)
	got := loadScopeExtensions(raw)
	if len(got) != 1 || got[0].File != "a.go" {
		t.Fatalf("got %+v", got)
	}
	if loadScopeExtensions([]byte(`{"schema_version":2}`)) != nil {
		t.Fatal("unknown schema must be ignored")
	}
}
