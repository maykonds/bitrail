package orchestrator

import (
	"fmt"
	"strings"
	"time"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/gitops"
	"bitrail/internal/store"
)

// buildFastSpec deterministically synthesizes a minimal Contract C Spec (0 tokens) for
// FAST-profile runs so Gate 1, Delivery, and Resume operate on the exact same contracts
// without running Discovery or Spec LLM phases.
func buildFastSpec(runID, prompt string, projects []string, pf *config.ProjectsFile) *contracts.Spec {
	slug := store.Slugify(prompt)
	title := strings.TrimSpace(prompt)
	if len(title) > 72 {
		title = strings.TrimSpace(title[:72])
	}
	if title == "" {
		title = slug
	}

	changePlan := make([]contracts.ProjectChangePlan, 0, len(projects))
	for _, projID := range projects {
		var cmds []string
		if pf != nil {
			if pc, ok := pf.Projects[projID]; ok {
				cmds = sortedCheckCommands(pc.Checks)
			}
		}
		changePlan = append(changePlan, contracts.ProjectChangePlan{
			Project:              projID,
			Files:                []contracts.FileChange{},
			VerificationCommands: cmds,
		})
	}

	return &contracts.Spec{
		SchemaVersion:  1,
		RunID:          runID,
		Title:          title,
		CommitType:     "chore",
		BranchSlug:     slug,
		Objective:      strings.TrimSpace(prompt),
		Priorities:     []string{"Minimal surgical change", "Keep existing checks green"},
		Constraints:    []string{"Do not modify .bitrail/ or AGENTS.md", "Keep changes minimal and scoped to the demand"},
		ExecutionOrder: append([]string(nil), projects...),
		ChangePlan:     changePlan,
	}
}

// inspectReadOnlyCommands are the shell command prefixes pre-authorized for the INSPECT
// profile (the same default every read-only call gets; listed in the prompt as well).
var inspectReadOnlyCommands = agents.ReadOnlyCommands

// buildInspectPrompt builds the single-shot read-only prompt for the INSPECT profile.
// allowedCmds is listed explicitly because some agents (agy) receive allow-rules via
// --settings and are otherwise unaware which shell commands will be denied.
func buildInspectPrompt(skillsMD, runID, contextMD string, allowedCmds []string) string {
	var b strings.Builder
	if strings.TrimSpace(skillsMD) != "" {
		b.WriteString(skillsMD)
		b.WriteString("\n\n---\n\n")
	}
	fmt.Fprintf(&b, "# MODE: INSPECT (Read-Only)\nRun ID: `%s`\n\n", runID)
	b.WriteString("Answer the user's demand accurately and concisely using direct evidence from the repository (file paths, symbols, line numbers). Do NOT modify any files.\n\n")
	if len(allowedCmds) > 0 {
		b.WriteString("## Allowed shell commands (headless, non-interactive)\n")
		b.WriteString("Only these command prefixes are pre-approved; any other shell command is auto-denied and wastes the turn. Run ONE command per shell call: some agents (agy) auto-deny pipes, `;` and `&&` even when every segment is listed. Prefer your built-in read/search tools when available.\n")
		for _, c := range allowedCmds {
			fmt.Fprintf(&b, "- `%s`\n", c)
		}
		b.WriteString("Use `git ls-files` / `git grep` instead of `find`; never use `find`, `sed`, `awk`, `xargs` or redirections (`>`).\n\n")
	}
	b.WriteString("---\n\n# 01-context.md\n\n")
	b.WriteString(contextMD)
	return b.String()
}

// buildFastExecutePrompt builds the single-call Executor prompt for the FAST profile (Option 2).
func buildFastExecutePrompt(skillsMD, contextMD, projID string, fix *projectFailures, rb *resumeBrief, operatorNotes string, verifyCmds []string, maxFiles int) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	b.WriteString("\n\n---\n\n# MODE: FAST EXECUTE\n")
	fmt.Fprintf(&b, "Target project: `@%s`\n", projID)
	fmt.Fprintf(&b, "Apply the minimal surgical change required by the demand below.\n")
	fmt.Fprintf(&b, "- Keep modifications minimal (at most %d files; exceeding this or touching high-risk paths automatically promotes the run to Blind Critic review).\n", maxFiles)
	b.WriteString("- NEVER modify `.bitrail/` or `AGENTS.md`.\n")
	b.WriteString("\n---\n\n# 01-context.md\n\n")
	b.WriteString(contextMD)

	if rb != nil && fix == nil {
		if rb.dirty {
			b.WriteString("\n\n---\n\n# MODE: RESUME\nThis worktree already contains changes from an earlier interrupted attempt. Inspect `git status` first, preserve valid work, and finish.\n")
		}
		if !rb.prior.empty() {
			b.WriteString("\n\n---\n\n# PREVIOUS ATTEMPT FAILURES\nResolve the failures below:\n")
			writeFixFailures(&b, rb.prior)
		}
	}
	if notes := strings.TrimSpace(operatorNotes); notes != "" {
		b.WriteString("\n\n---\n\n# OPERATOR INSTRUCTIONS (resume)\n")
		b.WriteString(notes)
		b.WriteByte('\n')
	}
	if fix != nil {
		fmt.Fprintf(&b, "\n\n---\n\n# MODE: FIX_PASS (1/1)\nFix ONLY the Gate 1 / Blind Critic failures below for `@%s`.\n", projID)
		writeFixFailures(&b, fix)
	}
	writeSelfVerify(&b, verifyCmds, fix != nil)
	return b.String()
}

// evaluateFastPromotion deterministically checks whether a FAST run exceeded its low-risk
// boundaries and must be promoted to STANDARD (Blind Critic mandatory).
func evaluateFastPromotion(execOrder []string, changedByProj map[string][]gitops.ChangedFile, pf *config.ProjectsFile, maxFiles int) (bool, []string) {
	var reasons []string
	if len(execOrder) > 1 {
		reasons = append(reasons, fmt.Sprintf("multi-project demand (%d projects)", len(execOrder)))
	}
	totalFiles := 0
	for _, projID := range execOrder {
		files := changedByProj[projID]
		totalFiles += len(files)
		var riskGlobs []string
		if pf != nil {
			if pc, ok := pf.Projects[projID]; ok {
				riskGlobs = pc.EffectiveHighRiskGlobs()
			}
		} else {
			riskGlobs = config.DefaultHighRiskGlobs
		}
		for _, ch := range files {
			if g := gitops.MatchGlob(ch.Path, riskGlobs); g != "" {
				reasons = append(reasons, fmt.Sprintf("@%s:%s matches high-risk glob %q", projID, ch.Path, g))
			}
		}
	}
	if maxFiles > 0 && totalFiles > maxFiles {
		reasons = append(reasons, fmt.Sprintf("changed %d files (FAST cap: %d)", totalFiles, maxFiles))
	}
	return len(reasons) > 0, reasons
}

// buildDeterministicConsolidation generates Contract E (08-consolidation.json) in Go with 0
// LLM tokens. When includeAsBuilt is false (unpromoted FAST runs), AsBuiltSpecs is left empty
// so neither .bitrail/specs/<run_id>.md nor a row in .bitrail/specs/INDEX.md is produced.
func buildDeterministicConsolidation(runID string, spec *contracts.Spec, gate1 *contracts.Gate1Report, changedByProj map[string][]gitops.ChangedFile, includeAsBuilt bool) *contracts.ConsolidationReport {
	if !includeAsBuilt {
		return &contracts.ConsolidationReport{
			SchemaVersion: 1,
			RunID:         runID,
			AsBuiltSpecs:  []contracts.AsBuiltSpec{},
			MemoryUpdates: []contracts.MemoryUpdate{},
		}
	}

	date := time.Now().UTC().Format("2006-01-02")
	if len(runID) >= 10 {
		date = runID[:10]
	}

	asBuilt := make([]contracts.AsBuiltSpec, 0, len(spec.ExecutionOrder))
	for _, projID := range spec.ExecutionOrder {
		var files []string
		for _, ch := range changedByProj[projID] {
			files = append(files, ch.Path)
		}
		keyFiles := strings.Join(files, ", ")
		if keyFiles == "" {
			keyFiles = "(none)"
		}
		summary := strings.ReplaceAll(spec.Title, "|", "/")
		filename := fmt.Sprintf(".bitrail/specs/%s.md", runID)
		indexEntry := fmt.Sprintf("| %s | `%s` | %s | `%s` | [spec](%s.md) |", date, runID, summary, keyFiles, runID)

		var verified []string
		if gate1 != nil {
			for _, c := range gate1.ProjectChecks {
				if c.Project == projID && c.ExitCode == 0 {
					verified = append(verified, fmt.Sprintf("`%s` (exit 0)", c.Command))
				}
			}
		}
		asBuilt = append(asBuilt, contracts.AsBuiltSpec{
			Project:            projID,
			Filename:           filename,
			IndexEntry:         indexEntry,
			DeviationsFromPlan: []string{},
			VerifiedContracts:  verified,
			KnownFollowups:     []string{},
		})
	}

	return &contracts.ConsolidationReport{
		SchemaVersion: 1,
		RunID:         runID,
		AsBuiltSpecs:  asBuilt,
		MemoryUpdates: []contracts.MemoryUpdate{},
	}
}

// needsLLMConsolidation returns true when a run exhibits architectural/structural signals
// that warrant semantic .bitrail/ memory updates (multi-repo, Critic scope extensions, high-risk
// paths, or >= 3 newly created files).
func needsLLMConsolidation(spec *contracts.Spec, scopeExt []contracts.ScopeExtension, changedByProj map[string][]gitops.ChangedFile, pf *config.ProjectsFile) (bool, string) {
	if len(scopeExt) > 0 {
		return true, fmt.Sprintf("%d critic scope extension(s)", len(scopeExt))
	}
	if spec != nil && len(spec.ExecutionOrder) > 1 {
		return true, fmt.Sprintf("multi-repo demand (%d projects)", len(spec.ExecutionOrder))
	}
	newFiles := 0
	for projID, files := range changedByProj {
		riskGlobs := config.DefaultHighRiskGlobs
		if pf != nil {
			if pc, ok := pf.Projects[projID]; ok {
				riskGlobs = pc.EffectiveHighRiskGlobs()
			}
		}
		for _, ch := range files {
			if ch.Status == "??" || ch.Status == "A" {
				newFiles++
			}
			if g := gitops.MatchGlob(ch.Path, riskGlobs); g != "" {
				return true, fmt.Sprintf("@%s:%s matches high-risk glob %q", projID, ch.Path, g)
			}
		}
	}
	if newFiles >= 3 {
		return true, fmt.Sprintf("%d newly created files", newFiles)
	}
	return false, ""
}
