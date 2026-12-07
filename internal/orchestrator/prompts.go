package orchestrator

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bitrail/internal/contracts"
	"bitrail/internal/preflight"
)

func buildDiscoveryPrompt(skillsMD, runID, contextMD, intentProjection string, strict bool, legacyProjects ...string) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	if strings.TrimSpace(intentProjection) != "" {
		b.WriteString("\n\n---\n\n")
		b.WriteString(strings.TrimSpace(intentProjection))
	}
	if strict && len(legacyProjects) == 0 {
		b.WriteString("\n\n---\n\n# PERFIL STRICT (ARQUITETURAL)\n")
		b.WriteString("- Preencha obrigatoriamente `impact_map` (`entry_points`, `callers`, `data_writes`, `side_effects`, `contracts_touched`, `unknowns`) no Contrato B v2.\n")
	}
	if len(legacyProjects) > 0 {
		b.WriteString("\n\n---\n\n# POLÍTICA LEGADO ATIVA (`maturity: legacy`: @" + strings.Join(legacyProjects, ", @") + ")\n")
		b.WriteString("- Preencha obrigatoriamente `impact_map` (`entry_points`, `callers`, `data_writes`, `side_effects`, `contracts_touched`, `unknowns`) no Contrato B v2.\n")
		b.WriteString("- Declare premissas em `assumptions[]` como objetos `{\"id\": \"A1\", \"text\": \"...\", \"confidence\": \"high|medium|low\", \"evidence\": \"...\"}`. Qualquer premissa `low` sem pergunta correspondente pausa automaticamente para confirmação humana.\n")
	}
	fmt.Fprintf(&b, "\n\n---\n\n# RUN ID: `%s`\n\n# 01-context.md\n\n", runID)
	b.WriteString(contextMD)
	fmt.Fprintf(&b, "\n\nRespond with concise technical discovery notes in Markdown followed by the Contract B JSON (with \"run_id\": %q) wrapped in <<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>.\n", runID)
	return b.String()
}

// buildDiscoveryRound2Prompt builds the bounded Round 2 Discovery prompt (M25): it receives
// ONLY Round 1 answers (including rejected assumptions) and the remaining unknowns — never
// re-sending 01-context.md.
func buildDiscoveryRound2Prompt(skillsMD, runID string, round1Questions *contracts.QuestionsReport, round1Answers *contracts.AnswersReport, unknowns []string, legacyProjects []string) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	fmt.Fprintf(&b, "\n\n---\n\n# DISCOVERY ROUND 2/2 — RUN ID: `%s`\n", runID)
	b.WriteString("Esta é a 2ª e última rodada de Discovery. Você recebe APENAS as respostas da 1ª rodada e os `unknowns` restantes. Resolva o que for legível no código e formule no máximo 5 perguntas apenas se ainda restar ambiguidade bloqueante; caso contrário retorne `status: \"ready_for_spec\"` com `questions: []`.\n")
	b.WriteString("Use IDs novos para perguntas e premissas desta rodada, com prefixo `R2-`. Preserve as decisões humanas da rodada anterior.\n")
	if len(legacyProjects) > 0 {
		fmt.Fprintf(&b, "- Política legado ativa para: @%s.\n", strings.Join(legacyProjects, ", @"))
	}

	b.WriteString("\n## Unknowns Restantes da Rodada 1\n")
	for _, u := range unknowns {
		fmt.Fprintf(&b, "- %s\n", u)
	}

	if falseAssump := round1Answers.FalseAssumptions(round1Questions); len(falseAssump) > 0 {
		b.WriteString("\n## Premissas Falsas (rejeitadas pelo humano na Rodada 1)\n")
		for _, a := range falseAssump {
			fmt.Fprintf(&b, "- [%s] %s — PREMISSA FALSA\n", a.ID, a.Text)
		}
	}

	if round1Answers != nil {
		if aJSON, err := json.MarshalIndent(round1Answers, "", "  "); err == nil {
			b.WriteString("\n## Respostas da Rodada 1 (`04-answers.json`)\n```json\n")
			b.Write(aJSON)
			b.WriteString("\n```\n")
		}
	}
	fmt.Fprintf(&b, "\nRespond with concise Round 2 discovery notes in Markdown followed by the Contract B JSON (with \"run_id\": %q, <= 5 questions) wrapped in <<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>.\n", runID)
	return b.String()
}

type legacySpecHint struct {
	LegacyProjects []string
	MaxPlanFiles   int
	MaxAreas       int
	UncoveredHints []string
}

func buildSpecPrompt(skillsMD, runID, contextMD, intentProjection, discoveryMD string, questions *contracts.QuestionsReport, answers *contracts.AnswersReport, feedback string, strict bool, legacy ...legacySpecHint) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	if strings.TrimSpace(intentProjection) != "" {
		b.WriteString("\n\n---\n\n")
		b.WriteString(strings.TrimSpace(intentProjection))
	}
	if strict {
		b.WriteString("\n\n---\n\n# PERFIL STRICT (ARQUITETURAL)\n")
		b.WriteString("- `contracts_and_behavior.edge_cases` é obrigatório (declare ao menos 1 edge case concreto).\n")
		b.WriteString("- Preencha `qa_scenarios` (`[{\"flow\": ..., \"expected\": ..., \"type\": \"automated|manual|device\"}]`) quando aplicável.\n")
	}
	if len(legacy) > 0 && len(legacy[0].LegacyProjects) > 0 {
		lh := legacy[0]
		fmt.Fprintf(&b, "\n\n---\n\n# POLÍTICA LEGADO ATIVA (`maturity: legacy`: @%s)\n", strings.Join(lh.LegacyProjects, ", @"))
		fmt.Fprintf(&b, "- **Fatias:** mantenha o plano em até `%d` arquivos de produção (`legacy.max_plan_files`) e até `%d` áreas (`legacy.max_areas`). Se a demanda for maior, divida em etapas e deixe as seguintes em `non_goals`.\n", lh.MaxPlanFiles, lh.MaxAreas)
		b.WriteString("- **Testes de caracterização obrigatórios (`characterization[]`):** para TODO arquivo modificado (`action: \"modify\"`) em projeto `legacy` que não possua teste convencional (`01-impact.json`), declare uma entrada em `characterization: [{\"project\": \"...\", \"test_path\": \"...\", \"covers\": [\"...\"], \"expected_behavior_change\": []}]` e inclua `test_path` no `change_plan`.\n")
		if len(lh.UncoveredHints) > 0 {
			b.WriteString("- Arquivos sem teste detectados no Mapa de Impacto (`01-impact.json`): " + strings.Join(lh.UncoveredHints, ", ") + "\n")
		}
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
		if falseAssump := answers.FalseAssumptions(questions); len(falseAssump) > 0 {
			b.WriteString("\n\n---\n\n# PREMISSAS FALSAS (rejeitadas pelo operador — NÃO assumir como verdadeiras)\n")
			for _, a := range falseAssump {
				fmt.Fprintf(&b, "- **Premissa falsa [%s]:** %s\n", a.ID, a.Text)
			}
		}
	}
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\n\n---\n\n# HUMAN REVISION FEEDBACK\n\n")
		b.WriteString(feedback)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\nReturn ONLY the Contract C JSON (05-spec.json, with \"run_id\": %q) wrapped in <<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>.\n", runID)
	return b.String()
}

// maxMinorDefectBytes bounds how much of the fix prompt minor Critic defects may use.
const maxMinorDefectBytes = 2048

// resumeBrief is the RESUME-mode context of the first pass of a resumed run.
type resumeBrief struct {
	dirty bool             // the worktree already has changes from the interrupted attempt
	prior *projectFailures // why the previous attempt stopped (nil = unknown / none)
}

// buildExecutePrompt builds the executor prompt. operatorNotes are the human's resume
// instructions ("" = none) and apply to every pass of the resumed session. verifyCmds are
// the Gate 1 commands, pre-authorized for the Executor so it can verify its own work.
func buildExecutePrompt(skillsMD, specMD string, plan contracts.ProjectChangePlan, fix *projectFailures, rb *resumeBrief, operatorNotes string, verifyCmds []string, chars ...contracts.CharacterizationSpec) string {
	var b strings.Builder
	b.WriteString(skillsMD)
	b.WriteString("\n\n---\n\n# 05-spec.md\n\n")
	b.WriteString(specMD)
	fmt.Fprintf(&b, "\n\n---\n\n# TARGET PROJECT: `@%s`\n\nAllowed files in ChangePlan:\n", plan.Project)
	for _, f := range plan.Files {
		fmt.Fprintf(&b, "- `%s` `%s` — %s\n", f.Action, f.Path, f.Intent)
	}
	if len(chars) > 0 && fix == nil {
		b.WriteString("\n## CHARACTERIZATION TESTS (WRITE FIRST — M25)\n")
		b.WriteString("Write these characterization test file(s) FIRST to capture existing behavior BEFORE modifying production code. Gate 1 copies ONLY each `test_path` onto a clean worktree at `base_sha` and runs the test command: both `base_sha` and your final worktree MUST pass (except tests explicitly listed in `expected_behavior_change`).\n")
		for _, ch := range chars {
			fmt.Fprintf(&b, "- `%s` (covers: `%s`)", ch.TestPath, strings.Join(ch.Covers, "`, `"))
			if len(ch.ExpectedBehaviorChange) > 0 {
				fmt.Fprintf(&b, " — expected_behavior_change: `%s`", strings.Join(ch.ExpectedBehaviorChange, "`, `"))
			}
			b.WriteByte('\n')
		}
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
	if len(fix.Characterization) > 0 {
		b.WriteString("\n## Failed Characterization tests (must pass on base_sha AND on result, except expected_behavior_change)\n")
		for _, ch := range fix.Characterization {
			fmt.Fprintf(b, "\n### `%s` (`%s`) — %s (base_exit=%d, result_exit=%d)\n", ch.TestPath, ch.Command, ch.Reason, ch.BaseExitCode, ch.ResultExitCode)
			if strings.TrimSpace(ch.BaseOutputTail) != "" {
				fmt.Fprintf(b, "base_sha output:\n```text\n%s\n```\n", strings.TrimSpace(ch.BaseOutputTail))
			}
			if strings.TrimSpace(ch.ResultOutputTail) != "" {
				fmt.Fprintf(b, "result output:\n```text\n%s\n```\n", strings.TrimSpace(ch.ResultOutputTail))
			}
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

// buildBlindCriticPrompt strictly enforces ADR-003: ONLY critic skill, 05-spec.md, git diff,
// 06-gate1.json, deterministic codebase impact checklist, and Spec's manual done_when checklist.
func buildBlindCriticPrompt(criticSkills string, pass int, specMD, consolidatedDiff string, gate1 *contracts.Gate1Report, impactChecklist string, manualDoneWhen ...string) string {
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
	if len(manualDoneWhen) > 0 {
		b.WriteString("\n---\n\n# MANUAL DONE_WHEN CHECKLIST (critérios manuais sem comando no Gate 1)\n")
		b.WriteString("Verifique cada critério manual abaixo contra o diff real; reprove (`major`) se qualquer um tiver sido violado ou omitido:\n")
		for _, crit := range manualDoneWhen {
			fmt.Fprintf(&b, "- [ ] %s\n", crit)
		}
	}
	if c := strings.TrimSpace(impactChecklist); c != "" {
		b.WriteString("\n---\n\n")
		b.WriteString(c)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "\nReturn ONLY the Contract D JSON (07-review.json, with \"pass\": %d) wrapped in <<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>.\n", pass)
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
	b.WriteString("\n# CURRENT .bitrail/ MEMORY FILES\n")
	for _, projID := range execOrder {
		workDir := workDirs[projID]
		for _, rel := range []string{".bitrail/context.md", ".bitrail/rules.md", ".bitrail/decisions.md", ".bitrail/specs/INDEX.md"} {
			if data, err := os.ReadFile(filepath.Join(workDir, filepath.FromSlash(rel))); err == nil {
				fmt.Fprintf(&b, "\n## @%s — `%s`\n%s\n", projID, rel, strings.TrimSpace(string(data)))
			}
		}
	}
	b.WriteString("\nReturn ONLY the Contract E JSON (08-consolidation.json) wrapped in <<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>.\n")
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
	if len(g.Characterization) > 0 {
		cp.Characterization = make([]contracts.CharacterizationResult, len(g.Characterization))
		for i, ch := range g.Characterization {
			if ch.Passed {
				ch.BaseOutputTail = ""
				ch.ResultOutputTail = ""
			}
			cp.Characterization[i] = ch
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
	b.WriteString("Return ONLY JSON wrapped in <<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>> with schema: {\"schema_version\": 1, \"files\": {\"@<project>/<relpath>\": \"<compacted markdown>\"}}, using exactly the `@<project>/<relpath>` keys listed above.\n")
	return b.String()
}
