package gitops

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLinkPathDepsMirrorsSiblingsAndDemandWorktrees(t *testing.T) {
	root := t.TempDir()
	makeWritableCleanup(t, root)
	projects := filepath.Join(root, "Projects")
	app := filepath.Join(projects, "app")
	for _, d := range []string{app, filepath.Join(projects, "plugins", "vp_ble"), filepath.Join(projects, "plugins", "vp_core"), filepath.Join(projects, "shared"), filepath.Join(app, "packages", "feature")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, body string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(app, "pubspec.yaml"), "name: app\ndependencies:\n  vp_ble:\n    path: ../plugins/vp_ble\n  local_pkg:\n    path: packages/feature\n  far:\n    path: ../../../outside\n")
	write(filepath.Join(app, "packages", "feature", "pubspec.yaml"), "name: feature\ndev_dependencies:\n  vp_core:\n    path: ../../../plugins/vp_core\n")
	write(filepath.Join(app, "go.mod"), "module app\n\nreplace example.com/shared => ../shared\n")
	mustGit(t, app, "init", "-b", "main")
	mustGit(t, app, "config", "user.email", "koda@test.local")
	mustGit(t, app, "config", "user.name", "BitRail Test")
	mustGit(t, app, "add", ".")
	mustGit(t, app, "commit", "-m", "init")

	runDir := filepath.Join(root, "worktrees", "run1")
	wt := filepath.Join(runDir, "app")
	ctx := context.Background()
	if err := CreateWorktree(ctx, app, wt, "main"); err != nil {
		t.Fatal(err)
	}
	// vp_core is part of the demand: its worktree must win over the original directory.
	coreWT := filepath.Join(runDir, "core")
	if err := os.MkdirAll(coreWT, 0o755); err != nil {
		t.Fatal(err)
	}
	demand := map[string]string{app: wt, filepath.Join(projects, "plugins", "vp_core"): coreWT}

	links, err := LinkPathDeps(ctx, wt, app, runDir, demand)
	if err != nil {
		t.Fatalf("LinkPathDeps: %v", err)
	}
	readlink := func(p string) string {
		t.Helper()
		got, err := os.Readlink(p)
		if err != nil {
			t.Fatalf("readlink %s: %v", p, err)
		}
		return got
	}
	if got := readlink(filepath.Join(runDir, "plugins", "vp_ble")); got != filepath.Join(projects, "plugins", "vp_ble") {
		t.Fatalf("vp_ble -> %s", got)
	}
	if got := readlink(filepath.Join(runDir, "plugins", "vp_core")); got != coreWT {
		t.Fatalf("vp_core must link to its demand worktree, got %s", got)
	}
	if got := readlink(filepath.Join(runDir, "shared")); got != filepath.Join(projects, "shared") {
		t.Fatalf("shared -> %s", got)
	}
	var skippedFar bool
	for _, l := range links {
		if l.Dep == filepath.FromSlash("../../../outside") && l.Skipped != "" {
			skippedFar = true
		}
		if l.Dep == "packages/feature" {
			t.Fatal("in-repo path deps must be ignored")
		}
	}
	if !skippedFar {
		t.Fatalf("a dep resolving above the run dir must be skipped: %+v", links)
	}

	// Resume: running again is a no-op.
	if _, err := LinkPathDeps(ctx, wt, app, runDir, demand); err != nil {
		t.Fatalf("second LinkPathDeps: %v", err)
	}

	RemovePathDepLinks(runDir, nil)
	for _, p := range []string{filepath.Join(runDir, "plugins"), filepath.Join(runDir, "shared")} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s should be removed (err=%v)", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(wt, "pubspec.yaml")); err != nil {
		t.Fatal("worktree must never be touched by RemovePathDepLinks")
	}
	if _, err := os.Stat(filepath.Join(projects, "plugins", "vp_ble")); err != nil {
		t.Fatal("link targets must never be removed")
	}
}

func TestParseLocalPathDepsComposer(t *testing.T) {
	got := parseLocalPathDeps("composer.json", []byte(`{"repositories":[{"type":"path","url":"../lib"},{"type":"vcs","url":"https://x"}]}`))
	if len(got) != 1 || got[0] != filepath.FromSlash("../lib") {
		t.Fatalf("composer: %v", got)
	}
}
