package contracts

import (
	"fmt"
	"strings"
)

// Spec is Contract C (05-spec.json).
type Spec struct {
	SchemaVersion        int                  `json:"schema_version"`
	RunID                string               `json:"run_id"`
	Title                string               `json:"title"`
	CommitType           string               `json:"commit_type"`
	BranchSlug           string               `json:"branch_slug"`
	Objective            string               `json:"objective"`
	NonGoals             []string             `json:"non_goals"`
	Priorities           []string             `json:"priorities"`
	Constraints          []string             `json:"constraints"`
	Targets              []SpecTarget         `json:"targets"`
	ContractsAndBehavior ContractsAndBehavior `json:"contracts_and_behavior"`
	ExecutionOrder       []string             `json:"execution_order"`
	ChangePlan           []ProjectChangePlan  `json:"change_plan"`
	Risks                []string             `json:"risks"`
	DoneWhen             []string             `json:"done_when"`
}

// SpecTarget specifies runtime and budgets for a target project.
type SpecTarget struct {
	Project string `json:"project"`
	Runtime string `json:"runtime"`
	Budgets string `json:"budgets"`
}

// ContractsAndBehavior captures interfaces and edge cases in the spec.
type ContractsAndBehavior struct {
	Interfaces []string `json:"interfaces"`
	EdgeCases  []string `json:"edge_cases"`
}

// ProjectChangePlan lists surgical file edits and verification commands for one project.
type ProjectChangePlan struct {
	Project              string       `json:"project"`
	Files                []FileChange `json:"files"`
	VerificationCommands []string     `json:"verification_commands"`
}

// FileChange describes a single file action in a project's change plan.
type FileChange struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	Intent string `json:"intent"`
}

// Validate enforces Contract C invariants.
func (s *Spec) Validate() error {
	if s.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", s.SchemaVersion)
	}
	if strings.TrimSpace(s.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	if strings.TrimSpace(s.Title) == "" {
		return fmt.Errorf("title is required")
	}
	switch s.CommitType {
	case "feat", "fix", "refactor", "chore", "perf":
	default:
		return fmt.Errorf("invalid commit_type %q", s.CommitType)
	}
	if strings.TrimSpace(s.BranchSlug) == "" {
		return fmt.Errorf("branch_slug is required")
	}
	if strings.TrimSpace(s.Objective) == "" {
		return fmt.Errorf("objective is required")
	}
	if len(s.ExecutionOrder) == 0 {
		return fmt.Errorf("execution_order must not be empty")
	}
	if len(s.ChangePlan) == 0 {
		return fmt.Errorf("change_plan must not be empty")
	}
	for i, cp := range s.ChangePlan {
		if strings.TrimSpace(cp.Project) == "" {
			return fmt.Errorf("change_plan[%d]: project is required", i)
		}
		if len(cp.Files) == 0 {
			return fmt.Errorf("change_plan[%d] (%s): files must not be empty", i, cp.Project)
		}
		for j, f := range cp.Files {
			if strings.TrimSpace(f.Path) == "" {
				return fmt.Errorf("change_plan[%d].files[%d]: path is required", i, j)
			}
			switch f.Action {
			case "create", "modify", "delete":
			default:
				return fmt.Errorf("change_plan[%d].files[%d] (%s): invalid action %q", i, j, f.Path, f.Action)
			}
			if strings.TrimSpace(f.Intent) == "" {
				return fmt.Errorf("change_plan[%d].files[%d] (%s): intent is required", i, j, f.Path)
			}
		}
	}
	return nil
}

// RenderMarkdown deterministically renders canonical 05-spec.md from the Spec struct.
func (s *Spec) RenderMarkdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# SPEC — %s (`%s`)\n\n", s.Title, s.RunID)
	fmt.Fprintf(&b, "- **Commit Type:** `%s`\n", s.CommitType)
	fmt.Fprintf(&b, "- **Branch Slug:** `%s`\n", s.BranchSlug)
	fmt.Fprintf(&b, "- **Execution Order:** %s\n\n", strings.Join(s.ExecutionOrder, " -> "))

	b.WriteString("## OBJECTIVE\n")
	b.WriteString(s.Objective + "\n\n")

	writeListSection(&b, "## NON-GOALS", s.NonGoals)
	writeListSection(&b, "## PRIORITIES", s.Priorities)
	writeListSection(&b, "## CONSTRAINTS", s.Constraints)

	if len(s.Targets) > 0 {
		b.WriteString("## TARGETS\n")
		for _, t := range s.Targets {
			fmt.Fprintf(&b, "- **`%s`** — Runtime: %s | Budgets: %s\n", t.Project, t.Runtime, t.Budgets)
		}
		b.WriteByte('\n')
	}

	b.WriteString("## CONTRACTS & BEHAVIOR\n")
	writeSubList(&b, "### Interfaces", s.ContractsAndBehavior.Interfaces)
	writeSubList(&b, "### Edge Cases", s.ContractsAndBehavior.EdgeCases)

	b.WriteString("## CHANGE PLAN\n")
	for _, cp := range s.ChangePlan {
		fmt.Fprintf(&b, "### `@%s`\n", cp.Project)
		for _, f := range cp.Files {
			fmt.Fprintf(&b, "- `%s` `%s` — %s\n", f.Action, f.Path, f.Intent)
		}
		if len(cp.VerificationCommands) > 0 {
			b.WriteString("- **Verification:** ")
			cmds := make([]string, len(cp.VerificationCommands))
			for i, c := range cp.VerificationCommands {
				cmds[i] = "`" + c + "`"
			}
			b.WriteString(strings.Join(cmds, ", ") + "\n")
		}
		b.WriteByte('\n')
	}

	writeListSection(&b, "## RISKS", s.Risks)
	writeListSection(&b, "## DONE WHEN", s.DoneWhen)

	return b.String()
}

func writeListSection(b *strings.Builder, heading string, items []string) {
	if len(items) == 0 {
		return
	}
	b.WriteString(heading + "\n")
	for _, item := range items {
		fmt.Fprintf(b, "- %s\n", item)
	}
	b.WriteByte('\n')
}

func writeSubList(b *strings.Builder, heading string, items []string) {
	if len(items) == 0 {
		return
	}
	b.WriteString(heading + "\n")
	for _, item := range items {
		fmt.Fprintf(b, "- %s\n", item)
	}
	b.WriteByte('\n')
}
