package contracts

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// AreasDir holds per-area living memory (M24): .bitrail/areas/<area>.md with `paths:` globs in
// a YAML frontmatter. Areas load only when their globs match the files of a demand.
const AreasDir = ".bitrail/areas"

var areaFileRe = regexp.MustCompile(`^\.bitrail/areas/[a-z0-9][a-z0-9-]{0,62}\.md$`)

// IsAreaFile reports whether rel is a valid area memory file path.
func IsAreaFile(rel string) bool {
	return areaFileRe.MatchString(path.Clean(strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")))
}

// AreaFile returns the memory file of area name (no validation).
func AreaFile(name string) string { return AreasDir + "/" + name + ".md" }

// AreaName returns the area name of an area file path ("" when rel is not an area file).
func AreaName(rel string) string {
	if !IsAreaFile(rel) {
		return ""
	}
	return strings.TrimSuffix(path.Base(rel), ".md")
}

// LandmineHeading is the section of an area file that collects known traps.
const LandmineHeading = "## Armadilhas"

// AreaMapReport is the JSON contract of `bitrail map` (one read-only call per area).
type AreaMapReport struct {
	SchemaVersion int      `json:"schema_version"`
	Project       string   `json:"project"`
	Area          string   `json:"area"`
	Paths         []string `json:"paths"`
	Content       string   `json:"content"`
}

// MaxAreaLines mirrors the default per-area budget (memory_budgets.area_md_max_lines).
const MaxAreaLines = 120

// Validate enforces AreaMapReport invariants.
func (r *AreaMapReport) Validate() error {
	if r.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", r.SchemaVersion)
	}
	if !IsAreaFile(AreaFile(r.Area)) {
		return fmt.Errorf("invalid area name %q (use [a-z0-9-])", r.Area)
	}
	if len(r.Paths) == 0 {
		return fmt.Errorf("paths must not be empty (an area without globs never loads)")
	}
	for i, p := range r.Paths {
		if err := validateRelPath(strings.TrimSuffix(strings.TrimPrefix(p, "**/"), "/**")); err != nil {
			return fmt.Errorf("paths[%d]: %w", i, err)
		}
	}
	content := strings.TrimSpace(r.Content)
	if content == "" {
		return fmt.Errorf("content must not be empty")
	}
	if !strings.Contains(content, LandmineHeading) {
		return fmt.Errorf("content must contain the %q section", LandmineHeading)
	}
	if n := strings.Count(content, "\n") + 1; n > MaxAreaLines-len(r.Paths)-4 {
		return fmt.Errorf("content has %d lines; area files are capped at %d lines including the frontmatter", n, MaxAreaLines)
	}
	return nil
}

// AreaMapJSONSchema is the native structured-output schema of AreaMapReport.
const AreaMapJSONSchema = `{"type":"object","required":["schema_version","project","area","paths","content"],"properties":{"schema_version":{"type":"integer","const":1},"project":{"type":"string"},"area":{"type":"string","pattern":"^[a-z0-9][a-z0-9-]*$"},"paths":{"type":"array","minItems":1,"items":{"type":"string"}},"content":{"type":"string"}}}`
