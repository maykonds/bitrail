package orchestrator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"koda/internal/config"
	"koda/internal/contracts"
	"koda/internal/preflight"
	"koda/internal/store"
)

// BudgetViolation records a living-memory file exceeding its configured line budget.
type BudgetViolation struct {
	Project  string
	File     string
	Lines    int
	MaxLines int
}

// CountLines returns the number of lines in text (0 for empty string).
func CountLines(text string) int {
	trimmed := strings.TrimRight(text, "\r\n")
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "\n") + 1
}

// CheckMemoryBudgets inspects AGENTS.md and .koda/{context,rules,decisions}.md in workDir
// and returns any files exceeding their configured line caps.
func CheckMemoryBudgets(project, workDir string, budgets config.MemoryBudgetsConfig) []BudgetViolation {
	checks := []struct {
		rel string
		max int
	}{
		{"AGENTS.md", budgets.AgentsMDMaxLines},
		{".koda/context.md", budgets.ContextMDMaxLines},
		{".koda/rules.md", budgets.RulesMDMaxLines},
		{".koda/decisions.md", budgets.DecisionsMDMaxLines},
	}

	var violations []BudgetViolation
	for _, c := range checks {
		if c.max <= 0 {
			continue
		}
		full := filepath.Join(workDir, filepath.FromSlash(c.rel))
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		lines := CountLines(string(data))
		if lines > c.max {
			violations = append(violations, BudgetViolation{
				Project:  project,
				File:     c.rel,
				Lines:    lines,
				MaxLines: c.max,
			})
		}
	}

	// Per-area memory (M24): every .koda/areas/<area>.md has its own cap.
	areaMax := budgets.EffectiveAreaMDMaxLines()
	if entries, err := os.ReadDir(filepath.Join(workDir, filepath.FromSlash(contracts.AreasDir))); err == nil {
		for _, e := range entries {
			rel := contracts.AreasDir + "/" + e.Name()
			if e.IsDir() || !contracts.IsAreaFile(rel) {
				continue
			}
			data, err := os.ReadFile(filepath.Join(workDir, filepath.FromSlash(rel)))
			if err != nil {
				continue
			}
			if lines := CountLines(string(data)); lines > areaMax {
				violations = append(violations, BudgetViolation{Project: project, File: rel, Lines: lines, MaxLines: areaMax})
			}
		}
	}
	return violations
}

// ApplyConsolidation writes As-Built specs, updates .koda/specs/INDEX.md, and applies
// MemoryUpdates deterministically to each project's worktree.
func ApplyConsolidation(
	report *contracts.ConsolidationReport,
	specMarkdown string,
	workDirs map[string]string,
) error {
	if report == nil {
		return nil
	}

	for _, ab := range report.AsBuiltSpecs {
		workDir, ok := workDirs[ab.Project]
		if !ok {
			continue
		}
		filename := strings.TrimSpace(ab.Filename)
		if filename == "" {
			filename = fmt.Sprintf(".koda/specs/%s.md", report.RunID)
		}
		cleanRel := filepath.ToSlash(filepath.Clean(filename))
		if !strings.HasPrefix(cleanRel, ".koda/specs/") || strings.Contains(cleanRel, "..") {
			return fmt.Errorf("invalid as-built spec path %q for @%s", filename, ab.Project)
		}

		asBuiltBody := renderAsBuiltSpec(report.RunID, specMarkdown, ab)
		fullSpecPath := filepath.Join(workDir, filepath.FromSlash(cleanRel))
		if err := store.WriteFileAtomic(fullSpecPath, []byte(asBuiltBody), 0o644); err != nil {
			return fmt.Errorf("write as-built spec for @%s: %w", ab.Project, err)
		}

		if strings.TrimSpace(ab.IndexEntry) != "" {
			if err := upsertSpecsIndex(workDir, report.RunID, ab.IndexEntry); err != nil {
				return fmt.Errorf("update specs INDEX for @%s: %w", ab.Project, err)
			}
		}
	}

	for _, upd := range report.MemoryUpdates {
		if upd.Action == "noop" {
			continue
		}
		workDir, ok := workDirs[upd.Project]
		if !ok {
			continue
		}
		if err := applyMemoryUpdate(workDir, report.RunID, upd); err != nil {
			return fmt.Errorf("apply memory update (%s %s) for @%s: %w", upd.Action, upd.File, upd.Project, err)
		}
	}
	return nil
}

func renderAsBuiltSpec(runID, specMarkdown string, ab contracts.AsBuiltSpec) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(specMarkdown))
	b.WriteString("\n\n---\n\n")
	fmt.Fprintf(&b, "## AS-BUILT RECONCILIATION (`%s` — `@%s`)\n\n", runID, ab.Project)

	b.WriteString("### Deviations from Plan\n")
	if len(ab.DeviationsFromPlan) == 0 {
		b.WriteString("- None\n")
	} else {
		for _, d := range ab.DeviationsFromPlan {
			fmt.Fprintf(&b, "- %s\n", d)
		}
	}
	b.WriteByte('\n')

	b.WriteString("### Verified Contracts\n")
	if len(ab.VerifiedContracts) == 0 {
		b.WriteString("- None recorded\n")
	} else {
		for _, c := range ab.VerifiedContracts {
			fmt.Fprintf(&b, "- %s\n", c)
		}
	}
	b.WriteByte('\n')

	if len(ab.KnownFollowups) > 0 {
		b.WriteString("### Known Follow-ups\n")
		for _, f := range ab.KnownFollowups {
			fmt.Fprintf(&b, "- %s\n", f)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func upsertSpecsIndex(workDir, runID, entry string) error {
	indexPath := filepath.Join(workDir, ".koda", "specs", "INDEX.md")
	existing, err := os.ReadFile(indexPath)
	var content string
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		content = "# Índice de Specs As-Built\n\n| Data | Run ID | Resumo | Arquivos-chave | Spec |\n| :--- | :--- | :--- | :--- | :--- |\n"
	} else {
		content = string(existing)
	}

	// Avoid duplicating the same runID row.
	if strings.Contains(content, runID) {
		return nil
	}

	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += strings.TrimSpace(entry) + "\n"
	return store.WriteFileAtomic(indexPath, []byte(content), 0o644)
}

func applyMemoryUpdate(workDir, runID string, upd contracts.MemoryUpdate) error {
	fullPath := filepath.Join(workDir, filepath.FromSlash(upd.File))
	existingBytes, err := os.ReadFile(fullPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	existing := string(existingBytes)
	newContent := strings.TrimSpace(upd.Content)
	if newContent == "" {
		return nil
	}
	if strings.TrimSpace(runID) != "" && !strings.Contains(newContent, "<!-- source:") {
		newContent = newContent + "\n<!-- source: " + strings.TrimSpace(runID) + " -->"
	}

	if contracts.IsAreaFile(upd.File) {
		updated, ok := applyAreaUpdate(existing, upd, newContent)
		if !ok {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			return err
		}
		return store.WriteFileAtomic(fullPath, []byte(strings.TrimRight(updated, "\n")+"\n"), 0o644)
	}

	var updated string
	switch upd.Action {
	case "upsert_section":
		updated = upsertMarkdownSection(existing, upd.SectionOrID, newContent)
	case "append_adr":
		updated = appendBlock(existing, newContent)
	case "supersede_adr":
		base := existing
		if upd.Supersedes != nil && strings.TrimSpace(*upd.Supersedes) != "" {
			base = markADRSuperseded(base, strings.TrimSpace(*upd.Supersedes), upd.SectionOrID)
		}
		updated = appendBlock(base, newContent)
	default:
		return nil
	}

	return store.WriteFileAtomic(fullPath, []byte(strings.TrimRight(updated, "\n")+"\n"), 0o644)
}

func upsertMarkdownSection(doc, sectionHeading, body string) string {
	heading := strings.TrimSpace(sectionHeading)
	if heading == "" {
		return appendBlock(doc, body)
	}
	if !strings.HasPrefix(heading, "#") {
		heading = "## " + heading
	}

	replacement := body
	if !strings.HasPrefix(strings.TrimSpace(body), "#") {
		replacement = heading + "\n" + body
	}

	lines := strings.Split(doc, "\n")
	startIdx := -1
	endIdx := len(lines)
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if startIdx == -1 {
			if strings.EqualFold(trimmed, heading) || strings.HasPrefix(trimmed, heading+":") {
				startIdx = i
			}
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			endIdx = i
			break
		}
	}

	if startIdx == -1 {
		return appendBlock(doc, replacement)
	}

	var out []string
	out = append(out, lines[:startIdx]...)
	out = append(out, strings.Split(replacement, "\n")...)
	if endIdx < len(lines) {
		out = append(out, "")
		out = append(out, lines[endIdx:]...)
	}
	return strings.Join(out, "\n")
}

func markADRSuperseded(doc, oldID, newID string) string {
	lines := strings.Split(doc, "\n")
	inTarget := false
	replaced := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			inTarget = strings.Contains(trimmed, oldID)
			continue
		}
		if inTarget && strings.Contains(trimmed, "**Status:**") {
			lines[i] = fmt.Sprintf("- **Status:** Superseded by `%s`", newID)
			replaced = true
			inTarget = false
		}
	}
	if !replaced {
		return doc
	}
	return strings.Join(lines, "\n")
}

func appendBlock(doc, block string) string {
	trimmed := strings.TrimRight(doc, "\n")
	if trimmed == "" {
		return block + "\n"
	}
	return trimmed + "\n\n" + block + "\n"
}

// applyAreaUpdate updates an area memory file (M24). A missing area is created only when the
// update carries `paths` globs (an area without globs would never load); the frontmatter of
// an existing area is preserved verbatim.
func applyAreaUpdate(existing string, upd contracts.MemoryUpdate, content string) (string, bool) {
	if strings.TrimSpace(existing) == "" {
		if len(upd.Paths) == 0 {
			return "", false
		}
		existing = preflight.RenderArea(upd.Paths, "# Área: "+contracts.AreaName(upd.File)+"\n\n"+contracts.LandmineHeading)
	}
	switch upd.Action {
	case "append_landmine":
		return appendToSection(existing, contracts.LandmineHeading, content), true
	case "upsert_section":
		return upsertMarkdownSection(existing, upd.SectionOrID, content), true
	}
	return "", false
}

// appendToSection appends item at the end of section heading (created at the end when absent).
func appendToSection(doc, heading, item string) string {
	lines := strings.Split(strings.TrimRight(doc, "\n"), "\n")
	start := -1
	for i, l := range lines {
		if strings.EqualFold(strings.TrimSpace(l), heading) {
			start = i
			break
		}
	}
	if start < 0 {
		return appendBlock(doc, heading+"\n"+item)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "## ") {
			end = i
			break
		}
	}
	// Insert after the last non-blank line of the section.
	at := end
	for at > start+1 && strings.TrimSpace(lines[at-1]) == "" {
		at--
	}
	out := append([]string{}, lines[:at]...)
	out = append(out, strings.Split(item, "\n")...)
	if at < len(lines) {
		if end < len(lines) && at == end {
			out = append(out, "")
		}
		out = append(out, lines[at:]...)
	}
	return strings.Join(out, "\n") + "\n"
}
