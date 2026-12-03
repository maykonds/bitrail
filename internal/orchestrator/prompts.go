package orchestrator

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"koda/internal/contracts"
	"koda/internal/preflight"
)

func buildDiscoveryPrompt(skillsMD, runID, contextMD, intentProjection string) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	if strings.TrimSpace(intentProjection) != "" {
		b.WriteString("\n\n---\n\n")
		b.WriteString(strings.TrimSpace(intentProjection))
	}
	fmt.Fprintf(&b, "\n\n---\n\n# RUN ID: `%s`\n\n# 01-context.md\n\n", runID)
	b.WriteString(contextMD)
	fmt.Fprintf(&b, "\n\nRespond with concise technical discovery notes in Markdown followed by the Contract B JSON (with \"run_id\": %q) wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>.\n", runID)
	return b.String()
}

func buildSpecPrompt(skillsMD, runID, contextMD, intentProjection, discoveryMD string, questions *contracts.QuestionsReport, answers *contracts.AnswersReport, feedback string) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	if strings.TrimSpace(intentProjection) != "" {
		b.WriteString("\n\n---\n\n")
		b.WriteString(strings.TrimSpace(intentProjection))
	}
	fmt.Fprintf(&b, "\n\n---\n\n# RUN ID: `%s`\n\n# 01-context.md\n\n", runID)
	if strings.TrimSpace(discoveryMD) != "" {
		b.WriteString(preflight.CompactContextForSpec(contextMD))
	} else {
		b.WriteString(contextMD)
	}
	b.WriteString("\n\n---\n\n# 02-discovery.md\n\n")
	b.WriteString(discoveryMD)
	if questions != nil {
		if qJSON, err := json.MarshalIndent(questions, "", "  "); err == nil {
			b.WriteString("\n\n---\n\n# 03-questions.json\n```json\n")
			b.Write(qJSON)
			b.WriteString("\n```\n")
		}
	}
	if answers != nil {
		if aJSON, err := json.MarshalIndent(answers, "", "  "); err == nil {
			b.WriteString("\n\n---\n\n# 04-answers.json\n```json\n")
			b.Write(aJSON)
			b.WriteString("\n```\n")
		}
	}
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\n\n---\n\n# HUMAN REVISION FEEDBACK\n\n")
		b.WriteString(feedback)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\nReturn ONLY the Contract C JSON (05-spec.json, with \"run_id\": %q) wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>.\n", runID)
	return b.String()
}

// maxMinorDefectBytes bounds how much of the fix prompt minor Critic defects may use.
const maxMinorDefectBytes = 2048

// buildExecutePrompt builds the executor prompt. fix is nil on a normal pass; on a FIX_PASS
// it carries ONLY this project's failures (never the full 06-gate1.json / 07-review.json).
// resumeBrief is the RESUME-mode context of the first pass of a resumed run.
type resumeBrief struct {
	dirty bool             // the worktree already has changes from the interrupted attempt
	prior *projectFailures // why the previous attempt stopped (nil = unknown / none)
}

// buildExecutePrompt builds the executor prompt. operatorNotes are the human's resume
// instructions ("" = none) and apply to every pass of the resumed session. verifyCmds are
// the Gate 1 commands, pre-authorized for the Executor so it can verify its own work.
func buildExecutePrompt(skillsMD, specMD string, plan contracts.ProjectChangePlan, fix *projectFailures, rb *resumeBrief, operatorNotes string, verifyCmds []string) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	b.WriteString("\n\n---\n\n# 05-spec.md\n\n")
	b.WriteString(specMD)
	fmt.Fprintf(&b, "\n\n---\n\n# TARGET PROJECT: `@%s`\n\nAllowed files in ChangePlan:\n", plan.Project)
	for _, f := range plan.Files {
		fmt.Fprintf(&b, "- `%s` `%s` — %s\n", f.Action, f.Path, f.Intent)
	}
	if rb != nil && fix == nil {
		if rb.dirty {
			b.WriteString("\n\n---\n\n# MODE: RESUME\nThis worktree already contains partial or completed changes from an earlier interrupted execution pass. Inspect `git status` and existing files first, preserve valid completed work, finish any remaining ChangePlan items, and run all verification commands.\n")
		}
		if !rb.prior.empty() {
			b.WriteString("\n\n---\n\n# PREVIOUS ATTEMPT FAILURES\nThe previous attempt of this run stopped on the failures below. Resolve them while completing the ChangePlan:\n")
			writeFixFailures(&b, rb.prior)
		}
	}
	if notes := strings.TrimSpace(operatorNotes); notes != "" {
		b.WriteString("\n\n---\n\n# OPERATOR INSTRUCTIONS (resume)\nThe human operator gave these instructions when resuming this run. Follow them; they override conflicting guidance above. Note: files changed outside the ChangePlan are still reported by the Diff Scope Guard.\n\n")
		b.WriteString(notes)
		b.WriteByte('\n')
	}
	if fix != nil {
		fmt.Fprintf(&b, "\n\n---\n\n# MODE: FIX_PASS (1/1)\nFix ONLY the Gate 1 failures and Blind Critic defects below for `@%s`. Edit only the allowed files listed above (ChangePlan + scope extensions granted by the Blind Critic); any other changed file is a Diff Scope violation that escalates the run — if a fix needs one, stop and report it.\n", plan.Project)
		writeFixFailures(&b, fix)
	}
	writeSelfVerify(&b, verifyCmds, fix != nil)
	return b.String()
}

// writeSelfVerify lists the Gate 1 commands the Executor is pre-authorized to run. This is
// the only fix pass: a fix that only clears the first error escalates the run, so the
// Executor must re-run the failing command after each fix until it passes.
func writeSelfVerify(b *strings.Builder, cmds []string, fixMode bool) {
	var clean []string
	for _, c := range cmds {
		if c = strings.TrimSpace(c); c != "" {
			clean = append(clean, c)
		}
	}
	if len(clean) == 0 {
		return
	}
	b.WriteString("\n\n---\n\n# SELF-VERIFICATION (Gate 1)\nThese exact commands run in Gate 1 and are pre-authorized for you (no approval needed). Run them from the project root before finishing:\n")
	for _, c := range clean {
		fmt.Fprintf(b, "- `%s`\n", c)
	}
	if fixMode {
		b.WriteString("\nThis is the ONLY fix pass. After each fix, re-run the failing command: fixing one error often reveals the next one. Repeat until it passes or you hit a real blocker (environment, scope), then stop and report.\n")
	} else {
		b.WriteString("\nIf a command fails because of your change, fix it and re-run it before finishing.\n")
	}
}

func writeFixFailures(b *strings.Builder, fix *projectFailures) {
	if len(fix.Checks) > 0 {
		b.WriteString("\n## Failed Gate 1 checks\n")
		for _, c := range fix.Checks {
			fmt.Fprintf(b, "\n### `%s` (exit %d)\n```text\n%s\n```\n", c.Command, c.ExitCode, strings.TrimSpace(c.OutputTail))
		}
	}
	if len(fix.Scope) > 0 {
		b.WriteString("\n## Diff Scope violations (files changed outside the ChangePlan: revert them)\n")
		for _, v := range fix.Scope {
			fmt.Fprintf(b, "- `%s` (%s)\n", v.File, v.Status)
		}
	}
	var major, minor []contracts.Defect
	for _, d := range fix.Defects {
		switch strings.ToLower(strings.TrimSpace(d.Severity)) {
		case "blocker", "major":
			major = append(major, d)
		default:
			minor = append(minor, d)
		}
	}
	if len(major) == 0 && len(minor) == 0 {
		return
	}
	b.WriteString("\n## Blind Critic defects\n")
	for _, d := range major {
		b.WriteString(formatDefect(d))
	}
	var used int
	for _, d := range minor {
		line := formatDefect(d)
		if used+len(line) > maxMinorDefectBytes {
			fmt.Fprintf(b, "- … %d minor defect(s) omitted\n", len(minor)-countFitting(minor, maxMinorDefectBytes))
			break
		}
		used += len(line)
		b.WriteString(line)
	}
}

func countFitting(ds []contracts.Defect, budget int) int {
	used, n := 0, 0
	for _, d := range ds {
		l := len(formatDefect(d))
		if used+l > budget {
			break
		}
		used += l
		n++
	}
	return n
}

func formatDefect(d contracts.Defect) string {
	loc := d.File
	if d.LineHint != "" {
		loc += ":" + d.LineHint
	}
	line := fmt.Sprintf("- [%s] %s `%s` — %s", d.Severity, d.ID, loc, d.Issue)
	if d.Expected != "" {
		line += " Expected: " + d.Expected
	}
	return line + "\n"
}

// buildBlindCriticPrompt strictly enforces ADR-003: ONLY critic skill, 05-spec.md, git diff, and 06-gate1.json.
func buildBlindCriticPrompt(criticSkills string, pass int, specMD, consolidatedDiff string, gate1 *contracts.Gate1Report, impactChecklist string) string {
	var b strings.Builder
	b.WriteString(criticSkills)
	fmt.Fprintf(&b, "\n\n---\n\n# REVIEW PASS: %d\n\n# 05-spec.md\n\n", pass)
	b.WriteString(specMD)
	b.WriteString("\n\n---\n\n# REAL GIT DIFF\n```diff\n")
	b.WriteString(consolidatedDiff)
	b.WriteString("\n```\n")
	if gate1 != nil {
		if gJSON, err := json.MarshalIndent(compactGate1ForPrompt(gate1), "", "  "); err == nil {
			b.WriteString("\n---\n\n# 06-gate1.json\n```json\n")
			b.Write(gJSON)
			b.WriteString("\n```\n")
		}
	}
	if c := strings.TrimSpace(impactChecklist); c != "" {
		b.WriteString("\n---\n\n")
		b.WriteString(c)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "\nReturn ONLY the Contract D JSON (07-review.json, with \"pass\": %d) wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>.\n", pass)
	return b.String()
}

func buildConsolidatePrompt(
	skillsMD, runID, specMD string,
	answers *contracts.AnswersReport,
	consolidatedDiff string,
	gate1 *contracts.Gate1Report,
	review *contracts.ReviewReport,
	execOrder []string,
	workDirs map[string]string,
) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	fmt.Fprintf(&b, "\n\n---\n\n# RUN ID: `%s`\n\n# 05-spec.md\n\n%s\n", runID, specMD)
	if answers != nil {
		if aJSON, err := json.MarshalIndent(answers, "", "  "); err == nil {
			b.WriteString("\n# 04-answers.json\n```json\n")
			b.Write(aJSON)
			b.WriteString("\n```\n")
		}
	}
	b.WriteString("\n# REAL GIT DIFF\n```diff\n")
	b.WriteString(consolidatedDiff)
	b.WriteString("\n```\n")
	if gate1 != nil {
		if gJSON, err := json.MarshalIndent(compactGate1ForPrompt(gate1), "", "  "); err == nil {
			b.WriteString("\n# 06-gate1.json\n```json\n")
			b.Write(gJSON)
			b.WriteString("\n```\n")
		}
	}
	if review != nil {
		if rJSON, err := json.MarshalIndent(review, "", "  "); err == nil {
			b.WriteString("\n# 07-review.json\n```json\n")
			b.Write(rJSON)
			b.WriteString("\n```\n")
		}
	}
	b.WriteString("\n# CURRENT .koda/ MEMORY FILES\n")
	for _, projID := range execOrder {
		workDir := workDirs[projID]
		for _, rel := range []string{".koda/context.md", ".koda/rules.md", ".koda/decisions.md", ".koda/specs/INDEX.md"} {
			if data, err := os.ReadFile(filepath.Join(workDir, filepath.FromSlash(rel))); err == nil {
				fmt.Fprintf(&b, "\n## @%s — `%s`\n%s\n", projID, rel, strings.TrimSpace(string(data)))
			}
		}
	}
	b.WriteString("\nReturn ONLY the Contract E JSON (08-consolidation.json) wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>.\n")
	return b.String()
}

// compactGate1ForPrompt returns a shallow copy of g with verbose OutputTail stripped from
// passing checks (exit_code == 0), preserving full output only for failing checks.
func compactGate1ForPrompt(g *contracts.Gate1Report) *contracts.Gate1Report {
	if g == nil {
		return nil
	}
	cp := *g
	if len(g.ProjectChecks) > 0 {
		cp.ProjectChecks = make([]contracts.ProjectCheck, len(g.ProjectChecks))
		for i, c := range g.ProjectChecks {
			if c.ExitCode == 0 {
				c.OutputTail = ""
			}
			cp.ProjectChecks[i] = c
		}
	}
	return &cp
}

// buildCompactionPrompt batches every over-budget memory file of every project in ONE prompt.
func buildCompactionPrompt(consolidateSkills string, workDirs map[string]string, violations []BudgetViolation) string {
	var b strings.Builder
	b.WriteString(consolidateSkills)
	b.WriteString("\n\n---\n\n# MODE: COMPACT_REQUIRED\n")
	b.WriteString("The following living-memory files exceeded their line budget. Compact them by removing duplicates and obsolete entries until each file is at least 15% below its max line cap.\n\n")
	for _, v := range violations {
		target := int(float64(v.MaxLines) * 0.85)
		fmt.Fprintf(&b, "## `@%s/%s` (current: %d lines, cap: %d, target: <= %d)\n", v.Project, v.File, v.Lines, v.MaxLines, target)
		if data, err := os.ReadFile(filepath.Join(workDirs[v.Project], filepath.FromSlash(v.File))); err == nil {
			b.WriteString("```markdown\n")
			b.Write(data)
			b.WriteString("\n```\n\n")
		}
	}
	b.WriteString("Return ONLY JSON wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>> with schema: {\"schema_version\": 1, \"files\": {\"@<project>/<relpath>\": \"<compacted markdown>\"}}, using exactly the `@<project>/<relpath>` keys listed above.\n")
	return b.String()
}
