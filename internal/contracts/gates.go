package contracts

import (
	"fmt"
	"strings"
)

// Gate1Report is Contract D (06-gate1.json), produced deterministically in Go.
type Gate1Report struct {
	SchemaVersion   int              `json:"schema_version"`
	Pass            int              `json:"pass"`
	Passed          bool             `json:"passed"`
	ScopeViolations []ScopeViolation `json:"scope_violations"`
	ProjectChecks   []ProjectCheck   `json:"project_checks"`
	// ScopeExtensions are the out-of-plan files the Diff Scope Guard accepted in this pass
	// because a Blind Critic defect required them (see 07-scope-extensions.json).
	ScopeExtensions []ScopeExtension `json:"scope_extensions,omitempty"`
	// Characterization records base_sha vs result characterization test runs (M25).
	Characterization []CharacterizationResult `json:"characterization,omitempty"`
}

// CharacterizationResult records a characterization test executed on base_sha and on the
// Executor's resulting worktree (M25, persisted in 06-gate1.json.characterization).
type CharacterizationResult struct {
	Project                string   `json:"project"`
	TestPath               string   `json:"test_path"`
	Command                string   `json:"command"`
	BaseSHA                string   `json:"base_sha"`
	BaseExitCode           int      `json:"base_exit_code"`
	BaseOutputTail         string   `json:"base_output_tail,omitempty"`
	ResultExitCode         int      `json:"result_exit_code"`
	ResultOutputTail       string   `json:"result_output_tail,omitempty"`
	ExpectedBehaviorChange []string `json:"expected_behavior_change,omitempty"`
	Passed                 bool     `json:"passed"`
	Reason                 string   `json:"reason,omitempty"`
}

// ScopeExtension is one file outside the approved ChangePlan unlocked by a Blind Critic
// defect whose fix requires editing it.
type ScopeExtension struct {
	Project  string `json:"project"`
	File     string `json:"file"`
	DefectID string `json:"defect_id"`
	Pass     int    `json:"pass"` // review pass that granted it
}

// ScopeExtensionsReport is 07-scope-extensions.json: every extension granted in the run
// (cumulative, so a resumed run keeps honoring them).
type ScopeExtensionsReport struct {
	SchemaVersion int              `json:"schema_version"`
	Extensions    []ScopeExtension `json:"extensions"`
}

// ScopeViolation records a modified file outside the approved ChangePlan.
type ScopeViolation struct {
	Project string `json:"project"`
	File    string `json:"file"`
	Status  string `json:"status"`
}

// ProjectCheck records the result of a deterministic verification command.
type ProjectCheck struct {
	Project    string `json:"project"`
	Command    string `json:"command"`
	ExitCode   int    `json:"exit_code"`
	DurationMs int64  `json:"duration_ms"`
	OutputTail string `json:"output_tail"`
}

// ReviewReport is Contract D (07-review.json), produced by the Blind Critic.
type ReviewReport struct {
	SchemaVersion  int            `json:"schema_version"`
	Pass           int            `json:"pass"`
	Verdict        string         `json:"verdict"`
	SpecCompliance SpecCompliance `json:"spec_compliance"`
	Defects        []Defect       `json:"defects"`
}

// SpecCompliance summarizes whether the diff honored the spec's constraints and edge cases.
type SpecCompliance struct {
	PrioritiesRespected bool     `json:"priorities_respected"`
	ConstraintsViolated []string `json:"constraints_violated"`
	MissingEdgeCases    []string `json:"missing_edge_cases"`
}

// Defect represents a concrete issue identified by the Blind Critic.
type Defect struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Project  string `json:"project"`
	File     string `json:"file"`
	LineHint string `json:"line_hint"`
	Issue    string `json:"issue"`
	Expected string `json:"expected"`
	// ScopeExtension lists project-relative files OUTSIDE the ChangePlan that the fix of
	// this defect must edit (e.g. the only caller that wires the feature). Honored by BitRail
	// only for blocker/major defects; empty = the fix stays inside the ChangePlan.
	ScopeExtension []string `json:"scope_extension,omitempty"`
}

// Validate enforces ReviewReport invariants and deterministically forces verdict="reject"
// whenever any defect has severity "blocker" or "major".
func (r *ReviewReport) Validate() error {
	if r.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", r.SchemaVersion)
	}
	if r.Pass < 1 {
		return fmt.Errorf("pass must be >= 1, got %d", r.Pass)
	}
	switch r.Verdict {
	case "approve", "reject":
	default:
		return fmt.Errorf("invalid verdict %q: expected 'approve' or 'reject'", r.Verdict)
	}

	hasBlockingDefect := false
	for i, d := range r.Defects {
		if strings.TrimSpace(d.ID) == "" {
			return fmt.Errorf("defects[%d]: id is required", i)
		}
		switch d.Severity {
		case "blocker", "major":
			hasBlockingDefect = true
		case "minor":
		default:
			return fmt.Errorf("defects[%d] (%s): invalid severity %q", i, d.ID, d.Severity)
		}
		if strings.TrimSpace(d.Issue) == "" {
			return fmt.Errorf("defects[%d] (%s): issue is required", i, d.ID)
		}
	}

	// Invariant: Go forces verdict="reject" if any blocker/major defect exists.
	if hasBlockingDefect {
		r.Verdict = "reject"
	}
	return nil
}

// ConsolidationReport is Contract E (08-consolidation.json).
type ConsolidationReport struct {
	SchemaVersion int            `json:"schema_version"`
	RunID         string         `json:"run_id"`
	AsBuiltSpecs  []AsBuiltSpec  `json:"as_built_specs"`
	MemoryUpdates []MemoryUpdate `json:"memory_updates"`
}

// AsBuiltSpec captures reconciled post-execution spec details for a project.
type AsBuiltSpec struct {
	Project            string   `json:"project"`
	Filename           string   `json:"filename"`
	IndexEntry         string   `json:"index_entry"`
	DeviationsFromPlan []string `json:"deviations_from_plan"`
	VerifiedContracts  []string `json:"verified_contracts"`
	KnownFollowups     []string `json:"known_followups"`
}

// MemoryUpdate specifies a targeted update to a project's .bitrail/ memory file.
type MemoryUpdate struct {
	Project     string  `json:"project"`
	File        string  `json:"file"`
	Action      string  `json:"action"`
	SectionOrID string  `json:"section_or_id"`
	Supersedes  *string `json:"supersedes"`
	Content     string  `json:"content"`
	Reason      string  `json:"reason"`
	// Paths (area files only, M24): globs written to the frontmatter when the area file is
	// created by append_landmine/upsert_section. Ignored for existing areas.
	Paths []string `json:"paths,omitempty"`
}

// Validate enforces Contract E invariants.
func (c *ConsolidationReport) Validate() error {
	if c.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", c.SchemaVersion)
	}
	if strings.TrimSpace(c.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	for i, u := range c.MemoryUpdates {
		if strings.TrimSpace(u.Project) == "" {
			return fmt.Errorf("memory_updates[%d]: project is required", i)
		}
		if IsAreaFile(u.File) {
			switch u.Action {
			case "upsert_section", "append_landmine", "noop":
			default:
				return fmt.Errorf("memory_updates[%d]: invalid action %q for area file %q", i, u.Action, u.File)
			}
			continue
		}
		switch u.File {
		case ".bitrail/rules.md", ".bitrail/context.md", ".bitrail/decisions.md":
		default:
			return fmt.Errorf("memory_updates[%d]: invalid target file %q", i, u.File)
		}
		switch u.Action {
		case "upsert_section", "append_adr", "supersede_adr", "noop":
		default:
			return fmt.Errorf("memory_updates[%d]: invalid action %q", i, u.Action)
		}
	}
	return nil
}

// DeliveryReport is Contract F (09-delivery.json), produced deterministically in Go.
type DeliveryReport struct {
	SchemaVersion int            `json:"schema_version"`
	RunID         string         `json:"run_id"`
	DeliveredAt   string         `json:"delivered_at"`
	Strategy      string         `json:"strategy"`
	Repositories  []RepoDelivery `json:"repositories"`
}

// RepoDelivery records Git/PR delivery metadata for a single repository.
type RepoDelivery struct {
	Project         string       `json:"project"`
	Branch          string       `json:"branch"`
	BaseBranch      string       `json:"base_branch"`
	Commits         []CommitInfo `json:"commits"`
	Pushed          bool         `json:"pushed"`
	PRURL           string       `json:"pr_url"`
	WorktreeCleaned bool         `json:"worktree_cleaned"`
}

// CommitInfo records a single created git commit.
type CommitInfo struct {
	SHA     string `json:"sha"`
	Message string `json:"message"`
}

// Validate enforces Contract F invariants.
func (d *DeliveryReport) Validate() error {
	if d.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", d.SchemaVersion)
	}
	if strings.TrimSpace(d.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	switch d.Strategy {
	case "commit_push_pr", "commit_push", "commit_only", "discard":
	default:
		return fmt.Errorf("invalid strategy %q", d.Strategy)
	}
	return nil
}
