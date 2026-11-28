package contracts

import (
	"fmt"
	"path/filepath"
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
	".koda/context.md":     {},
	".koda/rules.md":       {},
	".koda/decisions.md":   {},
	".koda/specs/INDEX.md": {},
}

// Validate enforces InitRepoReport invariants and restricts output paths to the .koda/ baseline whitelist.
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
	".koda/context.md":   {},
	".koda/rules.md":     {},
	".koda/decisions.md": {},
}

// Validate enforces CompactionReport invariants.
func (r *CompactionReport) Validate() error {
	if r.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", r.SchemaVersion)
	}
	if len(r.Files) == 0 {
		return fmt.Errorf("files must not be empty")
	}
	for rawPath, content := range r.Files {
		clean := filepath.ToSlash(filepath.Clean(rawPath))
		if _, ok := allowedCompactionFiles[clean]; !ok {
			return fmt.Errorf("disallowed compaction target file %q", rawPath)
		}
		if strings.TrimSpace(content) == "" {
			return fmt.Errorf("file %q content must not be empty", rawPath)
		}
	}
	return nil
}
