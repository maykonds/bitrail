package gitops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"bitrail/internal/contracts"
)

func makeWritableCleanup(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				_ = os.Chmod(p, 0o666)
			}
			return nil
		})
	})
}

func initTestRepo(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	makeWritableCleanup(t, base)
	dir := filepath.Join(base, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	mustGit(t, dir, "init", "-b", "main")
	mustGit(t, dir, "config", "user.email", "koda@test.local")
	mustGit(t, dir, "config", "user.name", "BitRail Test")

	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-m", "initial commit")
	return dir
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return string(out)
}

func TestWorktreeDiffAndScopeGuard(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wtPath := filepath.Join(t.TempDir(), "worktrees", "run-1", "demo")

	if err := CreateWorktree(ctx, repo, wtPath, "main"); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	// Modify tracked file + create untracked file + touch out-of-scope file.
	if err := os.WriteFile(filepath.Join(wtPath, "main.go"), []byte("package main\n\nfunc main() { println(\"hi\") }\n"), 0o644); err != nil {
		t.Fatalf("modify main.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, "new_feature.go"), []byte("package main\n\nfunc feature() {}\n"), 0o644); err != nil {
		t.Fatalf("write new_feature.go: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(wtPath, ".bitrail"), 0o755); err != nil {
		t.Fatalf("mkdir .bitrail: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, ".bitrail", "rules.md"), []byte("# Rules\n"), 0o644); err != nil {
		t.Fatalf("write .bitrail/rules.md: %v", err)
	}

	changed, err := ChangedFiles(ctx, wtPath)
	if err != nil {
		t.Fatalf("ChangedFiles: %v", err)
	}
	if len(changed) != 3 {
		t.Fatalf("expected 3 changed files, got %d: %+v", len(changed), changed)
	}

	diff, err := Diff(ctx, wtPath)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !strings.Contains(diff, "println") || !strings.Contains(diff, "func feature()") {
		t.Fatalf("expected Diff to contain both tracked and untracked changes, got:\n%s", diff)
	}

	allowed := []contracts.FileChange{
		{Path: "main.go", Action: "modify", Intent: "update main"},
		{Path: "new_feature.go", Action: "create", Intent: "add feature"},
	}
	// Gate 1 forbids .bitrail/ edits during Execute.
	violations := CheckDiffScope("demo", changed, allowed, false)
	if len(violations) != 1 || violations[0].File != ".bitrail/rules.md" {
		t.Fatalf("expected 1 violation for .bitrail/rules.md, got %+v", violations)
	}

	// When allowKodaMemory is true, no violations.
	violations = CheckDiffScope("demo", changed, allowed, true)
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations with allowKodaMemory=true, got %+v", violations)
	}

	if err := RemoveWorktree(ctx, repo, wtPath); err != nil {
		t.Fatalf("RemoveWorktree: %v", err)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree directory to be removed")
	}
}

func TestBranchNameAndRenderPRBody(t *testing.T) {
	got := BranchName("feat", "bitrail", "Add Webhook Retry!")
	if got != "feat/bitrail-add-webhook-retry" {
		t.Fatalf("unexpected branch name: %q", got)
	}

	body, err := RenderPRBody("", PRTemplateData{
		RunID:        "2026-11-28_01-webhook",
		Project:      "api",
		Objective:    "Add idempotent webhook retry.",
		Files:        []contracts.FileChange{{Path: "webhook.go", Action: "modify", Intent: "retry logic"}},
		Deviations:   []string{"Added unit helper"},
		Gate1Summary: "PASS (1 check)",
		Gate2Summary: "APPROVE (0 defects)",
		RelatedPRs:   []RelatedPR{{Project: "web", URL: "https://github.com/org/web/pull/10"}},
		Followups:    []string{"Monitor latency"},
	})
	if err != nil {
		t.Fatalf("RenderPRBody: %v", err)
	}
	for _, want := range []string{
		"Add idempotent webhook retry.",
		"`modify` `webhook.go` — retry logic",
		"PASS (1 check)",
		"APPROVE (0 defects)",
		"https://github.com/org/web/pull/10",
		"2026-11-28_01-webhook",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected PR body to contain %q, got:\n%s", want, body)
		}
	}
}

func TestRenderPRBodyQASectionsPopulatedAndEmpty(t *testing.T) {
	populated, err := RenderPRBody("", PRTemplateData{
		RunID:        "2026-12-07_01-qa",
		Project:      "api",
		Objective:    "Add QA sections to PR body.",
		Files:        []contracts.FileChange{{Path: "handler.go", Action: "modify", Intent: "validate input"}},
		DoneWhen:     []string{"Returns 400 on empty payload", "Unit tests pass"},
		EdgeCases:    []string{"Empty body", "Whitespace-only token"},
		Risks:        []string{"Legacy client might send empty body"},
		Gate1Summary: "PASS (2 checks)",
		Gate2Summary: "APPROVE (0 defects)",
	})
	if err != nil {
		t.Fatalf("RenderPRBody populated: %v", err)
	}
	for _, want := range []string{
		"## Critérios de Aceite (QA / Done When)\n- [x] Returns 400 on empty payload\n- [x] Unit tests pass",
		"## Edge Cases Cobertos\n- Empty body\n- Whitespace-only token",
		"## Riscos Conhecidos\n- Legacy client might send empty body",
	} {
		if !strings.Contains(populated, want) {
			t.Fatalf("expected populated PR body to contain %q, got:\n%s", want, populated)
		}
	}

	// Verify ordering: QA sections appear after Resumo das Alterações and before Verificação.
	idxResumo := strings.Index(populated, "## Resumo das Alterações")
	idxDone := strings.Index(populated, "## Critérios de Aceite (QA / Done When)")
	idxEdge := strings.Index(populated, "## Edge Cases Cobertos")
	idxRisks := strings.Index(populated, "## Riscos Conhecidos")
	idxVerif := strings.Index(populated, "## Verificação (BitRail Dual Gate)")
	if !(idxResumo < idxDone && idxDone < idxEdge && idxEdge < idxRisks && idxRisks < idxVerif) {
		t.Fatalf("unexpected section order in PR body:\n%s", populated)
	}
	if strings.Contains(populated, "\n\n\n") {
		t.Fatalf("unexpected triple newline in populated PR body:\n%s", populated)
	}

	empty, err := RenderPRBody("", PRTemplateData{
		RunID:        "2026-12-07_02-qa-empty",
		Project:      "api",
		Objective:    "Minimal PR body.",
		Files:        []contracts.FileChange{{Path: "handler.go", Action: "modify", Intent: "validate input"}},
		Gate1Summary: "PASS (1 check)",
		Gate2Summary: "APPROVE (0 defects)",
	})
	if err != nil {
		t.Fatalf("RenderPRBody empty: %v", err)
	}
	for _, unwanted := range []string{
		"## Desvios em Relação ao Plano Original",
		"## Critérios de Aceite (QA / Done When)",
		"## Edge Cases Cobertos",
		"## Riscos Conhecidos",
	} {
		if strings.Contains(empty, unwanted) {
			t.Fatalf("expected empty PR body not to contain %q, got:\n%s", unwanted, empty)
		}
	}
	if strings.Contains(empty, "\n\n\n") {
		t.Fatalf("unexpected triple newline in empty PR body:\n%s", empty)
	}
}

func TestDeliverSplitCommitsPushAndFakeGHPR(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)

	wtPath := filepath.Join(t.TempDir(), "worktrees", "run-2", "demo")
	if err := CreateWorktree(ctx, repo, wtPath, "main"); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	// Code change + .bitrail/ memory change.
	if err := os.WriteFile(filepath.Join(wtPath, "main.go"), []byte("package main\n\nfunc main() { println(\"v2\") }\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(wtPath, ".bitrail", "specs"), 0o755); err != nil {
		t.Fatalf("mkdir .bitrail/specs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, ".bitrail", "specs", "2026-11-28_02-demo.md"), []byte("# As-Built\n"), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	fakeGH := writeFakeGH(t, "https://github.com/org/demo/pull/42")
	pushedBranch := ""

	del, err := Deliver(ctx, DeliverRequest{
		RepoDir:                  repo,
		WorktreeDir:              wtPath,
		Project:                  "demo",
		BaseBranch:               "main",
		BranchName:               "feat/bitrail-demo-v2",
		Strategy:                 "commit_push_pr",
		SplitMemoryCommit:        true,
		CodeCommitMessage:        "feat(demo): add v2 greeting",
		MemoryCommitMessage:      "docs(bitrail): update as-built spec",
		PRProvider:               "gh",
		PRTitle:                  "feat: add v2 greeting",
		PRBody:                   "## Objetivo\nAdd v2 greeting\n",
		CleanupWorktreeOnSuccess: true,
		GHBinary:                 fakeGH,
		PushFunc: func(_ context.Context, _ string, branch string) error {
			pushedBranch = branch
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if pushedBranch != "feat/bitrail-demo-v2" {
		t.Fatalf("expected pushed branch feat/bitrail-demo-v2, got %q", pushedBranch)
	}

	if del.Branch != "feat/bitrail-demo-v2" {
		t.Fatalf("unexpected branch: %q", del.Branch)
	}
	if len(del.Commits) != 2 {
		t.Fatalf("expected 2 split commits (code + docs(bitrail)), got %d: %+v", len(del.Commits), del.Commits)
	}
	if del.Commits[0].Message != "feat(demo): add v2 greeting" || del.Commits[1].Message != "docs(bitrail): update as-built spec" {
		t.Fatalf("unexpected commit messages: %+v", del.Commits)
	}
	if !del.Pushed {
		t.Fatalf("expected Pushed=true")
	}
	if del.PRURL != "https://github.com/org/demo/pull/42" {
		t.Fatalf("unexpected PRURL: %q", del.PRURL)
	}
	if !del.WorktreeCleaned {
		t.Fatalf("expected WorktreeCleaned=true")
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree to be cleaned up")
	}
}

func TestDeliverDiscard(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wtPath := filepath.Join(t.TempDir(), "worktrees", "run-discard", "demo")
	if err := CreateWorktree(ctx, repo, wtPath, "main"); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	del, err := Deliver(ctx, DeliverRequest{
		RepoDir:     repo,
		WorktreeDir: wtPath,
		Project:     "demo",
		BaseBranch:  "main",
		Strategy:    "discard",
	})
	if err != nil {
		t.Fatalf("Deliver discard: %v", err)
	}
	if !del.WorktreeCleaned {
		t.Fatalf("expected WorktreeCleaned=true on discard")
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree removed on discard")
	}
}

// writeFakeTea writes a unix fake `tea` that logs argv (one per line) to logPath and prints stdout.
func writeFakeTea(t *testing.T, logPath, stdout string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tea")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> '" + logPath + "'; done\nprintf '%s\\n' '" + stdout + "'\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake tea: %v", err)
	}
	return p
}

func TestDeliverTeaPR(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake tea is a sh script")
	}
	for _, draft := range []bool{false, true} {
		ctx := context.Background()
		repo := initTestRepo(t)
		wtPath := filepath.Join(t.TempDir(), "worktrees", "run-tea", "demo")
		if err := CreateWorktree(ctx, repo, wtPath, "main"); err != nil {
			t.Fatalf("CreateWorktree: %v", err)
		}
		if err := os.WriteFile(filepath.Join(wtPath, "main.go"), []byte("package main\n\nfunc main() { println(\"t\") }\n"), 0o644); err != nil {
			t.Fatalf("write main.go: %v", err)
		}
		logPath := filepath.Join(t.TempDir(), "argv.log")
		fakeTea := writeFakeTea(t, logPath, "Creating pull request...\nhttps://gitea.example.com/org/demo/pulls/7")

		del, err := Deliver(ctx, DeliverRequest{
			RepoDir:           repo,
			WorktreeDir:       wtPath,
			Project:           "demo",
			BaseBranch:        "main",
			BranchName:        "feat/bitrail-tea",
			Strategy:          "commit_push_pr",
			CodeCommitMessage: "feat(demo): tea",
			PRProvider:        "tea",
			PRTitle:           "feat: tea",
			PRBody:            "line1\n\"quoted\"\n",
			PRDraft:           draft,
			TeaBinary:         fakeTea,
			PushFunc:          func(context.Context, string, string) error { return nil },
		})
		if err != nil {
			t.Fatalf("Deliver: %v", err)
		}
		if del.PRURL != "https://gitea.example.com/org/demo/pulls/7" {
			t.Fatalf("unexpected PRURL %q", del.PRURL)
		}
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read argv log: %v", err)
		}
		argv := string(raw)
		wantTitle := "feat: tea"
		if draft {
			wantTitle = "WIP: feat: tea"
		}
		for _, want := range []string{"pr\ncreate\n", "--head\nfeat/bitrail-tea\n", "--title\n" + wantTitle + "\n", "--description\nline1\n\"quoted\"\n", "--base\nmain\n"} {
			if !strings.Contains(argv, want) {
				t.Fatalf("draft=%v: argv missing %q:\n%s", draft, want, argv)
			}
		}
	}
}

func TestDeliverMissingCLIFailsBeforeCommit(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wtPath := filepath.Join(t.TempDir(), "worktrees", "run-missing", "demo")
	if err := CreateWorktree(ctx, repo, wtPath, "main"); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wtPath, "main.go"), []byte("package main\n\nfunc main() { println(\"m\") }\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	before := strings.TrimSpace(mustGit(t, wtPath, "rev-parse", "HEAD"))

	_, err := Deliver(ctx, DeliverRequest{
		RepoDir:           repo,
		WorktreeDir:       wtPath,
		Project:           "demo",
		BaseBranch:        "main",
		BranchName:        "feat/bitrail-missing",
		Strategy:          "commit_push_pr",
		CodeCommitMessage: "feat(demo): x",
		PRProvider:        "tea",
		TeaBinary:         "bitrail-definitely-missing-binary",
	})
	if err == nil || !strings.Contains(err.Error(), "delivery.tea_binary") {
		t.Fatalf("expected missing CLI error, got %v", err)
	}
	if after := strings.TrimSpace(mustGit(t, wtPath, "rev-parse", "HEAD")); after != before {
		t.Fatalf("a commit was created despite missing CLI")
	}

	_, err = Deliver(ctx, DeliverRequest{
		RepoDir: repo, WorktreeDir: wtPath, Project: "demo", BranchName: "feat/bitrail-bad",
		Strategy: "commit_push_pr", PRProvider: "auto",
	})
	if err == nil {
		t.Fatalf("expected error for unresolved provider auto")
	}
}

func writeFakeGH(t *testing.T, prURL string) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		p := filepath.Join(dir, "gh.cmd")
		script := "@echo off\r\necho " + prURL + "\r\n"
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake gh.cmd: %v", err)
		}
		return p
	}
	p := filepath.Join(dir, "gh")
	script := "#!/bin/sh\necho '" + prURL + "'\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}
	return p
}
