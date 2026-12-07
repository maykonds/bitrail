package orchestrator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/preflight"
	"bitrail/internal/store"
)

// MaxSpecsIndexEntries caps the number of data rows kept in .bitrail/specs/INDEX.md
// before older entries are rotated into .bitrail/specs/ARCHIVE.md.
const MaxSpecsIndexEntries = 50

const (
	defaultSpecsIndexHeader   = "# Índice de Specs As-Built\n\n| Data | Run ID | Resumo | Arquivos-chave | Spec |\n| :--- | :--- | :--- | :--- | :--- |\n"
	defaultSpecsArchiveHeader = "# Arquivo de Specs As-Built\n\n| Data | Run ID | Resumo | Arquivos-chave | Spec |\n| :--- | :--- | :--- | :--- | :--- |\n"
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

// CheckMemoryBudgets inspects AGENTS.md and .bitrail/{context,rules,decisions}.md in workDir
// and returns any files exceeding their configured line caps.
func CheckMemoryBudgets(project, workDir string, budgets config.MemoryBudgetsConfig) []BudgetViolation {
	checks := []struct {
		rel string
		max int
	}{
		{"AGENTS.md", budgets.AgentsMDMaxLines},
		{".bitrail/context.md", budgets.ContextMDMaxLines},
		{".bitrail/rules.md", budgets.RulesMDMaxLines},
		{".bitrail/decisions.md", budgets.DecisionsMDMaxLines},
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

	// Per-area memory (M24): every .bitrail/areas/<area>.md has its own cap.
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

// ApplyConsolidation writes As-Built specs, updates .bitrail/specs/INDEX.md, and applies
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
			filename = fmt.Sprintf(".bitrail/specs/%s.md", report.RunID)
		}
		cleanRel := filepath.ToSlash(filepath.Clean(filename))
		if !strings.HasPrefix(cleanRel, ".bitrail/specs/") || strings.Contains(cleanRel, "..") {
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
	trimmedEntry := strings.TrimSpace(entry)
	if trimmedEntry == "" {
		return nil
	}
	indexPath := filepath.Join(workDir, ".bitrail", "specs", "INDEX.md")
	existing, err := os.ReadFile(indexPath)
	var content string
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		content = defaultSpecsIndexHeader
	} else {
		content = string(existing)
	}

	headerLines, dataRows := splitSpecsTable(content)
	if len(headerLines) == 0 {
		headerLines, _ = splitSpecsTable(defaultSpecsIndexHeader)
	}

	// Avoid duplicating the same runID row (in INDEX.md or already archived in ARCHIVE.md).
	for _, row := range dataRows {
		if rowHasRunID(row, runID) {
			return nil
		}
	}
	archivePath := filepath.Join(workDir, ".bitrail", "specs", "ARCHIVE.md")
	if archiveBytes, aerr := os.ReadFile(archivePath); aerr == nil {
		_, archiveRows := splitSpecsTable(string(archiveBytes))
		for _, row := range archiveRows {
			if rowHasRunID(row, runID) {
				return nil
			}
		}
	}

	dataRows = append(dataRows, trimmedEntry)
	if len(dataRows) > MaxSpecsIndexEntries {
		overflow := len(dataRows) - MaxSpecsIndexEntries
		if err := appendSpecsArchive(archivePath, dataRows[:overflow]); err != nil {
			return err
		}
		dataRows = dataRows[overflow:]
	}

	return store.WriteFileAtomic(indexPath, []byte(renderSpecsTable(headerLines, dataRows)), 0o644)
}

func appendSpecsArchive(archivePath string, overflowRows []string) error {
	if len(overflowRows) == 0 {
		return nil
	}
	existing, err := os.ReadFile(archivePath)
	var content string
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		content = defaultSpecsArchiveHeader
	} else {
		content = string(existing)
	}

	headerLines, archiveRows := splitSpecsTable(content)
	if len(headerLines) == 0 {
		headerLines, _ = splitSpecsTable(defaultSpecsArchiveHeader)
	}

	seenIDs := make(map[string]bool, len(archiveRows))
	seenRows := make(map[string]bool, len(archiveRows))
	for _, r := range archiveRows {
		seenRows[r] = true
		if id := extractRowRunID(r); id != "" {
			seenIDs[id] = true
		}
	}

	for _, r := range overflowRows {
		trimmed := strings.TrimSpace(r)
		if trimmed == "" || seenRows[trimmed] {
			continue
		}
		id := extractRowRunID(trimmed)
		if id != "" && seenIDs[id] {
			continue
		}
		seenRows[trimmed] = true
		if id != "" {
			seenIDs[id] = true
		}
		archiveRows = append(archiveRows, trimmed)
	}

	return store.WriteFileAtomic(archivePath, []byte(renderSpecsTable(headerLines, archiveRows)), 0o644)
}

func splitSpecsTable(content string) (headerLines, dataRows []string) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	rawLines := strings.Split(strings.TrimRight(normalized, "\n"), "\n")

	sepIdx := -1
	for i, line := range rawLines {
		if isTableSeparator(line) {
			sepIdx = i
			break
		}
	}

	if sepIdx >= 0 {
		headerLines = append(headerLines, rawLines[:sepIdx+1]...)
		for _, line := range rawLines[sepIdx+1:] {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "|") {
				dataRows = append(dataRows, trimmed)
			}
		}
		return headerLines, dataRows
	}

	sawHeaderRow := false
	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "|") {
			if !sawHeaderRow {
				headerLines = append(headerLines, trimmed)
				sawHeaderRow = true
				continue
			}
			dataRows = append(dataRows, trimmed)
			continue
		}
		if !sawHeaderRow {
			headerLines = append(headerLines, line)
		}
	}
	return headerLines, dataRows
}

func renderSpecsTable(headerLines, dataRows []string) string {
	var b strings.Builder
	for _, h := range headerLines {
		b.WriteString(h)
		b.WriteByte('\n')
	}
	for _, r := range dataRows {
		b.WriteString(strings.TrimSpace(r))
		b.WriteByte('\n')
	}
	return b.String()
}

func isTableSeparator(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "|") {
		return false
	}
	cells := strings.Split(strings.Trim(trimmed, "|"), "|")
	hasDash := false
	for _, cell := range cells {
		c := strings.TrimSpace(cell)
		if c == "" {
			continue
		}
		for _, r := range c {
			if r != '-' && r != ':' && r != ' ' {
				return false
			}
			if r == '-' {
				hasDash = true
			}
		}
	}
	return hasDash
}

func extractRowRunID(row string) string {
	trimmed := strings.TrimSpace(row)
	if !strings.HasPrefix(trimmed, "|") {
		return ""
	}
	parts := strings.Split(strings.Trim(trimmed, "|"), "|")
	if len(parts) < 2 {
		return ""
	}
	return strings.Trim(strings.TrimSpace(parts[1]), "`")
}

func rowHasRunID(row, runID string) bool {
	if runID == "" {
		return false
	}
	if id := extractRowRunID(row); id != "" {
		return id == runID
	}
	return strings.Contains(row, runID)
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
