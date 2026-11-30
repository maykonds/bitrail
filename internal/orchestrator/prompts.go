package orchestrator

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"koda/internal/contracts"
)

func buildDiscoveryPrompt(skillsMD, runID, contextMD string) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	fmt.Fprintf(&b, "\n\n---\n\n# RUN ID: `%s`\n\n# 01-context.md\n\n", runID)
	b.WriteString(contextMD)
	fmt.Fprintf(&b, "\n\nRespond with concise technical discovery notes in Markdown followed by the Contract B JSON (with \"run_id\": %q) wrapped in <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>.\n", runID)
	return b.String()
}

func buildSpecPrompt(skillsMD, runID, contextMD, discoveryMD string, questions *contracts.QuestionsReport, answers *contracts.AnswersReport, feedback string) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	fmt.Fprintf(&b, "\n\n---\n\n# RUN ID: `%s`\n\n# 01-context.md\n\n", runID)
	b.WriteString(contextMD)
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
func buildExecutePrompt(skillsMD, specMD string, plan contracts.ProjectChangePlan, fix *projectFailures, isResumeDirty bool) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	b.WriteString("\n\n---\n\n# 05-spec.md\n\n")
	b.WriteString(specMD)
	fmt.Fprintf(&b, "\n\n---\n\n# TARGET PROJECT: `@%s`\n\nAllowed files in ChangePlan:\n", plan.Project)
	for _, f := range plan.Files {
		fmt.Fprintf(&b, "- `%s` `%s` — %s\n", f.Action, f.Path, f.Intent)
	}
	if isResumeDirty && fix == nil {
		b.WriteString("\n\n---\n\n# MODE: RESUME\nThis worktree already contains partial or completed changes from an earlier interrupted execution pass. Inspect `git status` and existing files first, preserve valid completed work, finish any remaining ChangePlan items, and run all verification commands.\n")
	}
	if fix != nil {
		fmt.Fprintf(&b, "\n\n---\n\n# MODE: FIX_PASS (1/1)\nFix ONLY the Gate 1 failures and Blind Critic defects below for `@%s`:\n", plan.Project)
		writeFixFailures(&b, fix)
	}
	return b.String()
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
func buildBlindCriticPrompt(criticSkills string, pass int, specMD, consolidatedDiff string, gate1 *contracts.Gate1Report) string {
	var b strings.Builder
	b.WriteString(criticSkills)
	fmt.Fprintf(&b, "\n\n---\n\n# REVIEW PASS: %d\n\n# 05-spec.md\n\n", pass)
	b.WriteString(specMD)
	b.WriteString("\n\n---\n\n# REAL GIT DIFF\n```diff\n")
	b.WriteString(consolidatedDiff)
	b.WriteString("\n```\n")
	if gate1 != nil {
		if gJSON, err := json.MarshalIndent(gate1, "", "  "); err == nil {
			b.WriteString("\n---\n\n# 06-gate1.json\n```json\n")
			b.Write(gJSON)
			b.WriteString("\n```\n")
		}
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
		if gJSON, err := json.MarshalIndent(gate1, "", "  "); err == nil {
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
