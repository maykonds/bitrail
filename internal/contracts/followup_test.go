package contracts

import (
	"strings"
	"testing"
)

func validDelta() DeltaSpec {
	return DeltaSpec{
		SchemaVersion: 1, RunID: "r-fu1", ParentRunID: "r",
		Items: []DeltaItem{
			{ID: "F1", Kind: DeltaKindBug, Project: "api", Summary: "500 no login", Files: []FileChange{{Path: "auth.go", Action: "modify", Intent: "nil check"}}, Verify: []string{"go test ./auth"}},
			{ID: "F2", Kind: DeltaKindAdjust, Project: "api", Summary: "mensagem", Files: []FileChange{{Path: "auth.go", Action: "modify", Intent: "texto"}, {Path: "msg.go", Action: "modify", Intent: "texto"}}},
			{ID: "F3", Kind: DeltaKindNewScope, Summary: "SSO"},
		},
		Questions: []string{},
	}
}

func TestDeltaSpecValidate(t *testing.T) {
	cases := map[string]func(*DeltaSpec){
		"project not delivered": func(d *DeltaSpec) { d.Items[0].Project = "web" },
		"memory path":           func(d *DeltaSpec) { d.Items[0].Files[0].Path = ".bitrail/rules.md" },
		"absolute path":         func(d *DeltaSpec) { d.Items[0].Files[0].Path = "/etc/passwd" },
		"escaping path":         func(d *DeltaSpec) { d.Items[0].Files[0].Path = "../x.go" },
		"no files":              func(d *DeltaSpec) { d.Items[1].Files = nil },
		"bad kind":              func(d *DeltaSpec) { d.Items[0].Kind = "refactor" },
		"duplicate id":          func(d *DeltaSpec) { d.Items[1].ID = "F1" },
		"too many questions":    func(d *DeltaSpec) { d.Questions = []string{"a", "b", "c", "d"} },
		"no items":              func(d *DeltaSpec) { d.Items = nil },
	}
	ok := validDelta()
	if err := ok.Validate([]string{"api"}); err != nil {
		t.Fatalf("valid delta rejected: %v", err)
	}
	for name, mutate := range cases {
		d := validDelta()
		mutate(&d)
		if err := d.Validate([]string{"api"}); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestDeltaSpecToSpecMergesFilesAndExcludesNewScope(t *testing.T) {
	d := validDelta()
	parent := &Spec{Title: "login", CommitType: "feat", BranchSlug: "login", ExecutionOrder: []string{"api"},
		ChangePlan: []ProjectChangePlan{{Project: "api", VerificationCommands: []string{"go vet ./..."}}}}
	sp := d.ToSpec(FollowupSpecInput{RunID: "r-fu1", Seq: 1, Parent: parent, ParentRunID: "r"})
	if sp == nil {
		t.Fatal("nil spec")
	}
	if err := sp.Validate(); err != nil {
		t.Fatalf("synthetic spec invalid: %v", err)
	}
	if sp.CommitType != "fix" || sp.BranchSlug != "login-fu1" {
		t.Fatalf("commit/branch = %s %s", sp.CommitType, sp.BranchSlug)
	}
	files := sp.ChangePlan[0].Files
	if len(files) != 2 || files[0].Path != "auth.go" || !strings.Contains(files[0].Intent, "[F1]") || !strings.Contains(files[0].Intent, "[F2]") {
		t.Fatalf("files not merged: %+v", files)
	}
	if v := sp.ChangePlan[0].VerificationCommands; len(v) != 2 || v[0] != "go test ./auth" || v[1] != "go vet ./..." {
		t.Fatalf("verification = %v", v)
	}
	if len(sp.NonGoals) != 1 || !strings.Contains(sp.NonGoals[0], "SSO") || len(sp.DoneWhen) != 2 {
		t.Fatalf("non-goals/done-when = %v / %v", sp.NonGoals, sp.DoneWhen)
	}

	onlyNew := DeltaSpec{SchemaVersion: 1, RunID: "x", Items: []DeltaItem{{ID: "F1", Kind: DeltaKindNewScope, Summary: "s"}}}
	if onlyNew.ToSpec(FollowupSpecInput{RunID: "x", Seq: 1}) != nil {
		t.Fatal("new_scope-only delta must not produce a spec")
	}
}
