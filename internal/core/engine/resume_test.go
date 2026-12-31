package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"bitrail/internal/core/repo"
	"bitrail/internal/store"
)

func TestResumeVerifiesOnlyNewCode(t *testing.T) {
	ctx := context.Background()
	root := initGitRepo(t)
	cfg := repo.DefaultConfig("demo", []string{"go"})
	cfg.Gates.Commands = []repo.GateCommand{{Name: "test", Cmd: "fake-test"}}
	if err := repo.SaveRepoConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = root
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("add", "-A")
	git("commit", "-m", "config")

	st, err := store.Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	g, _ := repo.LoadGlobalConfig("/nonexistent")
	g.Projects["demo"] = root
	cp, err := New(Options{Store: st, GlobalConfig: g, LogsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	d := &store.Demand{ID: "r1", Projects: []string{"demo"}, Lane: "fast", Phase: store.PhaseDone,
		WorktreePath: root, PlanJSON: `{"lane":"fast","gates_enabled":true}`}
	if err := st.CreateDemand(ctx, d); err != nil {
		t.Fatal(err)
	}
	_, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ad := cp.resumedDemand(d, root, cancel)
	cp.recordBase(ctx, ad)

	if cp.codeChanged(ctx, ad) {
		t.Fatal("untouched worktree must not be verified")
	}
	if err := os.WriteFile(filepath.Join(root, "relatório novo.go"), []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !cp.codeChanged(ctx, ad) {
		t.Fatal("uncommitted change must be verified")
	}
	git("add", "-A")
	git("commit", "-m", "agent work")
	if !cp.codeChanged(ctx, ad) {
		t.Fatal("committed change must be verified")
	}
	if got := cp.PendingShip("r1"); got != "1 commit(s) sem push" {
		t.Fatalf("pending = %q", got)
	}
	if err := st.SetVerifiedState(ctx, "r1", cp.fingerprint(ad)); err != nil {
		t.Fatal(err)
	}
	if cp.codeChanged(ctx, ad) {
		t.Fatal("already verified code must not be verified again")
	}
	if err := os.WriteFile(filepath.Join(root, "relatório novo.go"), []byte("package demo // edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !cp.codeChanged(ctx, ad) {
		t.Fatal("edit after verification must be verified")
	}
	// An accented file that is already dirty must still be compared by content.
	if err := st.SetVerifiedState(ctx, "r1", cp.fingerprint(ad)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "relatório novo.go"), []byte("package demo // again\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !cp.codeChanged(ctx, ad) {
		t.Fatal("second edit of an accented file must be verified")
	}
}
