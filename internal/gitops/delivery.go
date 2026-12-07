package gitops

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"text/template"

	"bitrail/internal/contracts"
	"bitrail/templates"
)

var branchSlugSanitizer = regexp.MustCompile(`[^a-z0-9-]+`)

// PRTemplateData populates templates/repo-bitrail/PR_TEMPLATE.md deterministically (0 tokens).
type PRTemplateData struct {
	RunID        string
	Project      string
	Objective    string
	Files        []contracts.FileChange
	Deviations   []string
	DoneWhen     []string
	QAScenarios  []string
	EdgeCases    []string
	Risks        []string
	Gate1Summary string
	Gate2Summary string
	RelatedPRs   []RelatedPR
	Followups    []string
}

// RelatedPR links sibling pull requests in multi-repo deliveries.
type RelatedPR struct {
	Project string
	URL     string
}

// DeliverRequest configures deterministic Git/PR delivery for a single project repository.
type DeliverRequest struct {
	RepoDir                  string
	WorktreeDir              string
	Project                  string
	BaseBranch               string
	BranchName               string
	Strategy                 string // commit_push_pr | commit_push | commit_only | discard
	SplitMemoryCommit        bool
	CodeCommitMessage        string
	MemoryCommitMessage      string
	PRProvider               string // gh | tea | none (already resolved, never auto)
	PRTitle                  string
	PRBody                   string
	PRDraft                  bool
	CleanupWorktreeOnSuccess bool
	GHBinary                 string // defaults to "gh"
	TeaBinary                string // defaults to "tea"
	// ScopeExempt globs (projects.yaml scope_exempt + worktree_links paths): matching changes
	// are toolchain side effects and are never staged or committed.
	ScopeExempt []string
	// ExpectedBranchTip (follow-up update_branch, M23): BranchName must already exist at exactly
	// this SHA before `checkout -B`, so the reset never drops commits made after the parent run.
	ExpectedBranchTip string
	// ExistingPRURL (follow-up update_branch): the branch already has a PR; pushing updates it
	// and no new PR is created.
	ExistingPRURL string
	// PushFunc optionally overrides `git push -u origin <branch>` (for offline/sandboxed unit tests).
	PushFunc func(ctx context.Context, workDir, branch string) error
}

// BranchName constructs `<commit_type>/<prefix>-<slug>` deterministically.
func BranchName(commitType, prefix, slug string) string {
	ct := strings.TrimSpace(strings.ToLower(commitType))
	if ct == "" {
		ct = "chore"
	}
	cleanSlug := strings.ToLower(strings.TrimSpace(slug))
	cleanSlug = branchSlugSanitizer.ReplaceAllString(cleanSlug, "-")
	cleanSlug = strings.Trim(cleanSlug, "-")
	if cleanSlug == "" {
		cleanSlug = "change"
	}
	p := strings.ToLower(strings.TrimSpace(prefix))
	p = strings.Trim(p, "/-")
	if p == "" {
		return fmt.Sprintf("%s/%s", ct, cleanSlug)
	}
	return fmt.Sprintf("%s/%s-%s", ct, p, cleanSlug)
}

// RenderPRBody renders PR_TEMPLATE.md using Go text/template (0 tokens).
// If templateContent is empty, the embedded default templates/repo-bitrail/PR_TEMPLATE.md is used.
func RenderPRBody(templateContent string, data PRTemplateData) (string, error) {
	src := templateContent
	if strings.TrimSpace(src) == "" {
		raw, err := templates.FS.ReadFile("repo-bitrail/PR_TEMPLATE.md")
		if err != nil {
			return "", fmt.Errorf("read embedded PR_TEMPLATE.md: %w", err)
		}
		src = string(raw)
	}

	tmpl, err := template.New("pr_body").Parse(src)
	if err != nil {
		return "", fmt.Errorf("parse PR template: %w", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("render PR template: %w", err)
	}
	return strings.TrimSpace(buf.String()) + "\n", nil
}

// Deliver executes deterministic Git branch creation, atomic commits (code + optional docs(bitrail)),
// optional git push, optional `gh pr create`, and optional worktree cleanup.
func Deliver(ctx context.Context, req DeliverRequest) (contracts.RepoDelivery, error) {
	result := contracts.RepoDelivery{
		Project:    req.Project,
		Branch:     req.BranchName,
		BaseBranch: req.BaseBranch,
	}

	workDir := strings.TrimSpace(req.WorktreeDir)
	if workDir == "" {
		workDir = req.RepoDir
	}

	if req.Strategy == "discard" {
		if req.WorktreeDir != "" && req.WorktreeDir != req.RepoDir {
			if err := RemoveWorktree(ctx, req.RepoDir, req.WorktreeDir); err != nil {
				return result, err
			}
			result.WorktreeCleaned = true
		}
		result.Branch = ""
		return result, nil
	}

	switch req.Strategy {
	case "commit_only", "commit_push", "commit_push_pr":
	default:
		return result, fmt.Errorf("invalid delivery strategy %q", req.Strategy)
	}

	if strings.TrimSpace(req.BranchName) == "" {
		return result, fmt.Errorf("branch name is required for delivery")
	}

	if req.Strategy == "commit_push_pr" {
		switch req.PRProvider {
		case "gh":
			if _, err := CheckPRBinary("gh", prBinaryOrDefault(req.GHBinary, "gh")); err != nil {
				return result, err
			}
		case "tea":
			if _, err := CheckPRBinary("tea", prBinaryOrDefault(req.TeaBinary, "tea")); err != nil {
				return result, err
			}
		case "none":
		default:
			return result, fmt.Errorf("invalid pr provider %q (want gh|tea|none)", req.PRProvider)
		}
	}

	if tip := strings.TrimSpace(req.ExpectedBranchTip); tip != "" {
		cur, err := RefSHA(ctx, req.RepoDir, "refs/heads/"+req.BranchName)
		if err != nil {
			return result, fmt.Errorf("follow-up branch %s: %w", req.BranchName, err)
		}
		if cur != tip {
			return result, fmt.Errorf("follow-up branch %s moved since triage (%s, expected %s): update aborted before any commit", req.BranchName, shortSHA(cur), shortSHA(tip))
		}
	}

	if _, err := runGit(ctx, workDir, "checkout", "-B", req.BranchName); err != nil {
		return result, fmt.Errorf("create delivery branch %s: %w", req.BranchName, err)
	}

	changed, err := ChangedFiles(ctx, workDir)
	if err != nil {
		return result, err
	}
	changed, _ = SplitScopeExempt(changed, req.ScopeExempt)

	var codeFiles, memoryFiles []string
	for _, ch := range changed {
		if IsMemoryFile(ch.Path) {
			memoryFiles = append(memoryFiles, ch.Path)
		} else {
			codeFiles = append(codeFiles, ch.Path)
		}
	}

	codeMsg := strings.TrimSpace(req.CodeCommitMessage)
	if codeMsg == "" {
		codeMsg = fmt.Sprintf("chore(%s): apply bitrail spec", req.Project)
	}
	memMsg := strings.TrimSpace(req.MemoryCommitMessage)
	if memMsg == "" {
		memMsg = "docs(bitrail): update architectural memory and as-built spec"
	}

	if req.SplitMemoryCommit {
		if len(codeFiles) > 0 {
			ci, err := stageAndCommit(ctx, workDir, codeFiles, codeMsg)
			if err != nil {
				return result, fmt.Errorf("code commit: %w", err)
			}
			result.Commits = append(result.Commits, ci)
		}
		if len(memoryFiles) > 0 {
			ci, err := stageAndCommit(ctx, workDir, memoryFiles, memMsg)
			if err != nil {
				return result, fmt.Errorf("memory commit: %w", err)
			}
			result.Commits = append(result.Commits, ci)
		}
	} else if len(changed) > 0 {
		allFiles := make([]string, 0, len(changed))
		for _, ch := range changed {
			allFiles = append(allFiles, ch.Path)
		}
		ci, err := stageAndCommit(ctx, workDir, allFiles, codeMsg)
		if err != nil {
			return result, fmt.Errorf("commit changes: %w", err)
		}
		result.Commits = append(result.Commits, ci)
	}

	if req.Strategy == "commit_push" || req.Strategy == "commit_push_pr" {
		if req.PushFunc != nil {
			if err := req.PushFunc(ctx, workDir, req.BranchName); err != nil {
				return result, fmt.Errorf("git push: %w", err)
			}
		} else {
			if _, err := runGit(ctx, workDir, "push", "-u", "origin", req.BranchName); err != nil {
				return result, fmt.Errorf("git push: %w", err)
			}
		}
		result.Pushed = true
	}

	if req.Strategy == "commit_push_pr" && strings.TrimSpace(req.ExistingPRURL) != "" {
		result.PRURL = strings.TrimSpace(req.ExistingPRURL) // push above updated the open PR
	} else if req.Strategy == "commit_push_pr" && (req.PRProvider == "gh" || req.PRProvider == "tea") {
		var prURL string
		var err error
		if req.PRProvider == "tea" {
			prURL, err = createPullRequestTea(ctx, workDir, req)
		} else {
			prURL, err = createPullRequestGH(ctx, workDir, req)
		}
		if err != nil {
			return result, err
		}
		result.PRURL = prURL
	}

	if req.CleanupWorktreeOnSuccess && req.WorktreeDir != "" && req.WorktreeDir != req.RepoDir {
		if err := RemoveWorktree(ctx, req.RepoDir, req.WorktreeDir); err != nil {
			return result, err
		}
		result.WorktreeCleaned = true
	}

	return result, nil
}

func stageAndCommit(ctx context.Context, workDir string, paths []string, message string) (contracts.CommitInfo, error) {
	args := append([]string{"add", "-A", "--"}, paths...)
	if _, err := runGit(ctx, workDir, args...); err != nil {
		return contracts.CommitInfo{}, err
	}
	if _, err := runGit(ctx, workDir, "commit", "-m", message); err != nil {
		return contracts.CommitInfo{}, err
	}
	sha, err := runGit(ctx, workDir, "rev-parse", "HEAD")
	if err != nil {
		return contracts.CommitInfo{}, err
	}
	return contracts.CommitInfo{
		SHA:     strings.TrimSpace(sha),
		Message: message,
	}, nil
}

func createPullRequestGH(ctx context.Context, workDir string, req DeliverRequest) (string, error) {
	ghBin := strings.TrimSpace(req.GHBinary)
	if ghBin == "" {
		ghBin = "gh"
	}

	tmpFile, err := os.CreateTemp("", "bitrail-pr-body-*.md")
	if err != nil {
		return "", fmt.Errorf("create temp PR body file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.WriteString(req.PRBody); err != nil {
		_ = tmpFile.Close()
		return "", fmt.Errorf("write temp PR body: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return "", fmt.Errorf("close temp PR body: %w", err)
	}

	title := strings.TrimSpace(req.PRTitle)
	if title == "" {
		title = req.CodeCommitMessage
	}

	args := []string{
		"pr", "create",
		"--head", req.BranchName,
		"--title", title,
		"--body-file", tmpPath,
	}
	if strings.TrimSpace(req.BaseBranch) != "" {
		args = append(args, "--base", req.BaseBranch)
	}
	if req.PRDraft {
		args = append(args, "--draft")
	}

	cmd := exec.CommandContext(ctx, ghBin, args...)
	cmd.Dir = workDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("gh pr create: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) == 0 {
		return "", nil
	}
	return strings.TrimSpace(lines[len(lines)-1]), nil
}

func prBinaryOrDefault(bin, def string) string {
	if b := strings.TrimSpace(bin); b != "" {
		return b
	}
	return def
}

func createPullRequestTea(ctx context.Context, workDir string, req DeliverRequest) (string, error) {
	teaBin := prBinaryOrDefault(req.TeaBinary, "tea")

	title := strings.TrimSpace(req.PRTitle)
	if title == "" {
		title = req.CodeCommitMessage
	}
	if req.PRDraft && !strings.HasPrefix(title, "WIP:") {
		title = "WIP: " + title
	}

	args := []string{
		"pr", "create",
		"--head", req.BranchName,
		"--title", title,
		"--description", req.PRBody,
	}
	if strings.TrimSpace(req.BaseBranch) != "" {
		args = append(args, "--base", req.BaseBranch)
	}

	cmd := exec.CommandContext(ctx, teaBin, args...)
	cmd.Dir = workDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("tea pr create: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return lastURL(stdout.String()), nil
}

// lastURL returns the last http(s):// token in out (scanning lines from the end), or "".
func lastURL(out string) string {
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		fields := strings.Fields(lines[i])
		for j := len(fields) - 1; j >= 0; j-- {
			f := fields[j]
			idx := strings.Index(f, "http://")
			if k := strings.Index(f, "https://"); k >= 0 && (idx < 0 || k < idx) {
				idx = k
			}
			if idx < 0 {
				continue
			}
			return strings.TrimRight(f[idx:], ".,;:)]}>\"'")
		}
	}
	return ""
}

func shortSHA(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}
