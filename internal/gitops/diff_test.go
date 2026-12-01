package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiffWithOptionsBudget(t *testing.T) {
	dir := initTestRepo(t)
	mustGit(t, dir, "config", "core.autocrlf", "false")
	var lock strings.Builder
	for i := 0; lock.Len() < 500*1024; i++ {
		fmt.Fprintf(&lock, "  package_%05d: version %d.0.0 sha256:%064d\n", i, i, i)
	}
	if err := os.WriteFile(filepath.Join(dir, "pubspec.lock"), []byte("# lock\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-m", "lock")
	if err := os.WriteFile(filepath.Join(dir, "pubspec.lock"), []byte(lock.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	code := "package main\n\nfunc main() { println(\"CODE_SENTINEL\") }\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	// Untracked file above MaxFileBytes: header + first lines only.
	if err := os.WriteFile(filepath.Join(dir, "big_new.txt"), []byte(strings.Repeat("new line content\n", 5000)), 0o644); err != nil {
		t.Fatal(err)
	}

	const maxTotal = 40 * 1024
	opts := DiffOptions{MaxFileBytes: 4096, MaxTotalBytes: maxTotal, ExcludeGlobs: []string{"*.lock", "go.sum"}}
	out, err := DiffWithOptions(context.Background(), dir, opts)
	if err != nil {
		t.Fatalf("DiffWithOptions: %v", err)
	}
	if len(out) > maxTotal {
		t.Fatalf("diff is %d bytes, above the %d budget", len(out), maxTotal)
	}
	if !strings.HasPrefix(out, "# git diff --stat\n") || !strings.Contains(out, "pubspec.lock |") || !strings.Contains(out, "big_new.txt | untracked") {
		t.Fatalf("complete --stat header missing:\n%s", out[:min(len(out), 600)])
	}
	if !strings.Contains(out, "diff --git a/pubspec.lock b/pubspec.lock [omitted: excluded by *.lock, +") {
		t.Fatalf("lockfile must be summarized:\n%s", out)
	}
	if strings.Contains(out, "package_00001") {
		t.Fatal("lockfile content leaked into the budgeted diff")
	}
	if !strings.Contains(out, "+func main() { println(\"CODE_SENTINEL\") }") {
		t.Fatalf("code diff must be intact:\n%s", out)
	}
	if !strings.Contains(out, "+++ b/big_new.txt") || !strings.Contains(out, "[truncated: ") {
		t.Fatalf("large untracked file must be truncated:\n%s", out)
	}

	// Zero options reproduce the raw diff (lockfile included, no stat header).
	raw, err := Diff(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(raw, "# git diff --stat") || !strings.Contains(raw, "package_00001") {
		t.Fatal("Diff without options must stay the raw, unbounded diff")
	}
}

func TestDiffWithOptionsTotalBudgetSummarizesRest(t *testing.T) {
	dir := initTestRepo(t)
	for i := 0; i < 5; i++ {
		body := strings.Repeat(fmt.Sprintf("line %d\n", i), 300)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d.txt", i)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := DiffWithOptions(context.Background(), dir, DiffOptions{MaxTotalBytes: 4000})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > 4000 {
		t.Fatalf("diff %d bytes exceeds total budget", len(out))
	}
	if !strings.Contains(out, "[omitted: total diff budget exceeded, +300 -0]") {
		t.Fatalf("files beyond budget must be summarized:\n%s", out)
	}
}

func TestDiffWithOptionsHiddenGlobs(t *testing.T) {
	dir := initTestRepo(t)
	mustGit(t, dir, "config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(dir, "analysis_options.yaml"), []byte("linter:\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-m", "add analysis_options")

	if err := os.WriteFile(filepath.Join(dir, "analysis_options.yaml"), []byte("linter:\n  rules: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "android"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "android", "local.properties"), []byte("sdk.dir=/tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\n\nfunc Ok() bool { return true }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := DiffWithOptions(context.Background(), dir, DiffOptions{
		MaxFileBytes:  4096,
		MaxTotalBytes: 32 * 1024,
		HiddenGlobs:   []string{"analysis_options.yaml", "android/local.properties"},
	})
	if err != nil {
		t.Fatalf("DiffWithOptions: %v", err)
	}
	for _, hidden := range []string{"analysis_options.yaml", "local.properties"} {
		if strings.Contains(out, hidden) {
			t.Fatalf("hidden scope_exempt file %q leaked into diff/stat:\n%s", hidden, out)
		}
	}
	if !strings.Contains(out, "app.go") || !strings.Contains(out, "func Ok() bool") {
		t.Fatalf("real code diff missing:\n%s", out)
	}
}
