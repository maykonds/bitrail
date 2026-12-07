package contracts

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// InitRepoReport is the structured JSON contract emitted by the init-repo phase.
type InitRepoReport struct {
	SchemaVersion int               `json:"schema_version"`
	Project       string            `json:"project"`
	Files         map[string]string `json:"files"`
}

var allowedInitRepoFiles = map[string]struct{}{
	"AGENTS.md":            {},
	".bitrail/context.md":     {},
	".bitrail/rules.md":       {},
	".bitrail/decisions.md":   {},
	".bitrail/specs/INDEX.md": {},
}

// Validate enforces InitRepoReport invariants and restricts output paths to the .bitrail/ baseline whitelist.
func (r *InitRepoReport) Validate() error {
	if r.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", r.SchemaVersion)
	}
	if strings.TrimSpace(r.Project) == "" {
		return fmt.Errorf("project is required")
	}
	if len(r.Files) == 0 {
		return fmt.Errorf("files must not be empty")
	}
	for rawPath, content := range r.Files {
		clean := filepath.ToSlash(filepath.Clean(rawPath))
		if _, ok := allowedInitRepoFiles[clean]; !ok {
			return fmt.Errorf("disallowed init-repo target file %q", rawPath)
		}
		if strings.TrimSpace(content) == "" {
			return fmt.Errorf("file %q content must not be empty", rawPath)
		}
	}
	return nil
}

// CompactionReport is the structured JSON contract emitted when Budget Guard triggers COMPACT_REQUIRED.
type CompactionReport struct {
	SchemaVersion int               `json:"schema_version"`
	Files         map[string]string `json:"files"`
}

var allowedCompactionFiles = map[string]struct{}{
	"AGENTS.md":          {},
	".bitrail/context.md":   {},
	".bitrail/rules.md":     {},
	".bitrail/decisions.md": {},
}

// SplitCompactionKey parses a CompactionReport.Files key: either a bare memory file
// ("AGENTS.md", ".bitrail/rules.md", ...) or a multi-project key "@<project>/<memory file>".
// project is "" for bare keys. ok is false for any other path (no traversal possible:
// the relative part must be exactly one of the allowed memory files).
func SplitCompactionKey(key string) (project, rel string, ok bool) {
	k := filepath.ToSlash(strings.TrimSpace(key))
	if strings.HasPrefix(k, "@") {
		var found bool
		project, k, found = strings.Cut(k[1:], "/")
		if !found || !projectIDRe.MatchString(project) {
			return "", "", false
		}
	}
	clean := filepath.ToSlash(filepath.Clean(k))
	if _, allowed := allowedCompactionFiles[clean]; !allowed && !IsAreaFile(clean) {
		return "", "", false
	}
	return project, clean, true
}

var projectIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// Validate enforces CompactionReport invariants.
func (r *CompactionReport) Validate() error {
	if r.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", r.SchemaVersion)
	}
	if len(r.Files) == 0 {
		return fmt.Errorf("files must not be empty")
	}
	for rawPath, content := range r.Files {
		if _, _, ok := SplitCompactionKey(rawPath); !ok {
			return fmt.Errorf("disallowed compaction target file %q", rawPath)
		}
		if strings.TrimSpace(content) == "" {
			return fmt.Errorf("file %q content must not be empty", rawPath)
		}
	}
	return nil
}
