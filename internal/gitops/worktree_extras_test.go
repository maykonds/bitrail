package gitops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		p, glob string
		want    bool
	}{
		{"android/local.properties", "android/local.properties", true},
		{"android/local.properties", "local.properties", true},
		{"build/app/x.o", "build/**", true},
		{"build", "build/**", true},
		{"buildx/a", "build/**", false},
		{"ios/Runner/GeneratedPluginRegistrant.m", "**/GeneratedPluginRegistrant.*", true},
		{"a/ios/Flutter/Generated.xcconfig", "**/Flutter/Generated.xcconfig", true},
		{"lib/main.dart", "**/Flutter/Generated.xcconfig", false},
		{"lib/x.g.dart", "*.g.dart", true},
		{"analysis_options.yaml", "android/**", false},
	}
	for _, c := range cases {
		if got := MatchGlob(c.p, []string{c.glob}) != ""; got != c.want {
			t.Errorf("MatchGlob(%q, %q) = %v, want %v", c.p, c.glob, got, c.want)
		}
	}
}

func TestSplitScopeExempt(t *testing.T) {
	changed := []ChangedFile{{Path: "lib/a.dart", Status: "M"}, {Path: "android/local.properties", Status: "M"}, {Path: "analysis_options.yaml", Status: "M"}}
	kept, exempt := SplitScopeExempt(changed, []string{"android/local.properties"})
	if len(kept) != 2 || len(exempt) != 1 || exempt[0].Path != "android/local.properties" {
		t.Fatalf("kept=%v exempt=%v", kept, exempt)
	}
	if kept, exempt := SplitScopeExempt(changed, nil); len(kept) != 3 || exempt != nil {
		t.Fatalf("nil globs: kept=%v exempt=%v", kept, exempt)
	}
}

func TestLinkWorktreeFiles(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	wt := filepath.Join(root, "wt")
	shared := filepath.Join(root, "Zend-shared")
	for _, d := range []string{filepath.Join(repo, "library", "Local"), wt, shared, filepath.Join(wt, "exists")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	got := LinkWorktreeFiles(wt, repo, map[string]string{
		"library/Zend":  shared, // absolute target
		"library/Local": "",     // same path in repo
		"exists":        shared, // untouched
		"missing":       "nope", // relative to repo, absent
		"../escape":     shared,
	})
	byPath := map[string]WorktreeLink{}
	for _, l := range got {
		byPath[l.Path] = l
	}
	if l := byPath["library/Zend"]; l.Skipped != "" {
		t.Fatalf("library/Zend skipped: %s", l.Skipped)
	}
	if dst, err := os.Readlink(filepath.Join(wt, "library", "Zend")); err != nil || dst != shared {
		t.Fatalf("library/Zend link = %q, %v", dst, err)
	}
	if dst, _ := os.Readlink(filepath.Join(wt, "library", "Local")); dst != filepath.Join(repo, "library", "Local") {
		t.Fatalf("library/Local link = %q", dst)
	}
	if byPath["exists"].Skipped != "already exists" {
		t.Fatalf("exists: %+v", byPath["exists"])
	}
	if !strings.HasPrefix(byPath["missing"].Skipped, "target not found") {
		t.Fatalf("missing: %+v", byPath["missing"])
	}
	if byPath["../escape"].Skipped == "" {
		t.Fatalf("escape must be rejected: %+v", byPath["../escape"])
	}
	if _, err := os.Lstat(filepath.Join(root, "escape")); err == nil {
		t.Fatal("link created outside the worktree")
	}
}

func TestDeliverSkipsScopeExemptFiles(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wtPath := filepath.Join(t.TempDir(), "worktrees", "run-exempt", "demo")
	if err := CreateWorktree(ctx, repo, wtPath, "main"); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, "main.go"), []byte("package main\n\nfunc main() { println(\"v3\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(wtPath, "android"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, "android", "local.properties"), []byte("flutter.sdk=/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Deliver(ctx, DeliverRequest{
		RepoDir:           repo,
		WorktreeDir:       wtPath,
		Project:           "demo",
		BaseBranch:        "main",
		BranchName:        "feat/exempt",
		Strategy:          "commit_only",
		CodeCommitMessage: "feat(demo): v3",
		ScopeExempt:       []string{"android/local.properties"},
	}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	files := mustGit(t, wtPath, "show", "--name-only", "--format=", "HEAD")
	if strings.Contains(files, "local.properties") || !strings.Contains(files, "main.go") {
		t.Fatalf("committed files = %q", files)
	}
}

func TestEnsureWorktreeDirs(t *testing.T) {
	wt := t.TempDir()
	got := EnsureWorktreeDirs(wt, []string{"public/tmp", "../out", "public/tmp"})
	if got[0].Skipped != "" || got[1].Skipped == "" || got[2].Skipped != "already exists" {
		t.Fatalf("got %+v", got)
	}
	if fi, err := os.Stat(filepath.Join(wt, "public", "tmp")); err != nil || !fi.IsDir() {
		t.Fatalf("public/tmp not created: %v", err)
	}
}
