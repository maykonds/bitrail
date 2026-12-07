package contracts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// Spec is Contract C (05-spec.json).
type Spec struct {
	SchemaVersion        int                    `json:"schema_version"`
	RunID                string                 `json:"run_id"`
	Title                string                 `json:"title"`
	CommitType           string                 `json:"commit_type"`
	BranchSlug           string                 `json:"branch_slug"`
	Objective            string                 `json:"objective"`
	NonGoals             []string               `json:"non_goals"`
	Priorities           []string               `json:"priorities"`
	Constraints          []string               `json:"constraints"`
	Targets              []SpecTarget           `json:"targets"`
	ContractsAndBehavior ContractsAndBehavior   `json:"contracts_and_behavior"`
	ExecutionOrder       []string               `json:"execution_order"`
	ChangePlan           []ProjectChangePlan    `json:"change_plan"`
	Characterization     []CharacterizationSpec `json:"characterization,omitempty"`
	QAScenarios          []QAScenario           `json:"qa_scenarios,omitempty"`
	Risks                []string               `json:"risks"`
	DoneWhen             []DoneWhenItem         `json:"done_when"`
}

// QAScenario defines a functional QA scenario (automated, manual, or device) in Contract C.
type QAScenario struct {
	Flow     string `json:"flow"`
	Expected string `json:"expected"`
	Type     string `json:"type,omitempty"` // automated | manual | device
}

// CharacterizationSpec defines a characterization test locking existing behavior on base_sha (M25).
type CharacterizationSpec struct {
	Project                string   `json:"project"`
	TestPath               string   `json:"test_path"`
	Covers                 []string `json:"covers"`
	ExpectedBehaviorChange []string `json:"expected_behavior_change,omitempty"`
	Command                string   `json:"command,omitempty"`
}

// DoneWhenItem is a completion criterion in Contract C (05-spec.json).
// Backward-compatible: legacy JSON strings unmarshal as manual criteria (Verify == ""),
// while objects {"criterion": "...", "verify": "..."} declare a Gate 1 command (M25).
type DoneWhenItem struct {
	Criterion string `json:"criterion"`
	Verify    string `json:"verify,omitempty"`
	Project   string `json:"project,omitempty"`
}

// UnmarshalJSON decodes either a legacy JSON string or a structured {criterion, verify, project} object.
func (d *DoneWhenItem) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return fmt.Errorf("empty done_when item")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*d = DoneWhenItem{Criterion: strings.TrimSpace(s)}
		return nil
	}
	type rawDoneWhen DoneWhenItem
	var raw rawDoneWhen
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	*d = DoneWhenItem(raw)
	return nil
}

// MarshalJSON preserves legacy string encoding for manual-only items and emits objects when verifiable.
func (d DoneWhenItem) MarshalJSON() ([]byte, error) {
	if strings.TrimSpace(d.Verify) == "" && strings.TrimSpace(d.Project) == "" {
		return json.Marshal(d.Criterion)
	}
	type rawDoneWhen DoneWhenItem
	return json.Marshal(rawDoneWhen(d))
}

// String renders a concise human-readable line for logs and summaries.
func (d DoneWhenItem) String() string {
	c := strings.TrimSpace(d.Criterion)
	v := strings.TrimSpace(d.Verify)
	if v == "" {
		return c
	}
	if p := strings.TrimSpace(d.Project); p != "" {
		return fmt.Sprintf("%s — verify (@%s): `%s`", c, strings.TrimPrefix(p, "@"), v)
	}
	return fmt.Sprintf("%s — verify: `%s`", c, v)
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

// ManualDoneWhen returns the criteria of done_when items without an automated verify command.
func (s *Spec) ManualDoneWhen() []string {
	if s == nil {
		return nil
	}
	var out []string
	for _, d := range s.DoneWhen {
		if strings.TrimSpace(d.Verify) == "" {
			if c := strings.TrimSpace(d.Criterion); c != "" {
				out = append(out, c)
			}
		}
	}
	return out
}

// VerifiableDoneWhen returns done_when items that declare an executable Gate 1 verify command.
func (s *Spec) VerifiableDoneWhen() []DoneWhenItem {
	if s == nil {
		return nil
	}
	var out []DoneWhenItem
	for _, d := range s.DoneWhen {
		if strings.TrimSpace(d.Verify) != "" {
			out = append(out, d)
		}
	}
	return out
}

// CharacterizationFor returns characterization specs targeting project.
func (s *Spec) CharacterizationFor(project string) []CharacterizationSpec {
	if s == nil || len(s.Characterization) == 0 {
		return nil
	}
	var out []CharacterizationSpec
	for _, ch := range s.Characterization {
		if strings.TrimPrefix(strings.TrimSpace(ch.Project), "@") == project {
			out = append(out, ch)
		}
	}
	return out
}

// Validate enforces Contract C invariants.
func (s *Spec) Validate() error {
	if s.SchemaVersion != 1 && s.SchemaVersion != 2 {
		return fmt.Errorf("schema_version must be 1 or 2, got %d", s.SchemaVersion)
	}
	if strings.TrimSpace(s.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	if strings.TrimSpace(s.Title) == "" {
		return fmt.Errorf("title is required")
	}
	switch s.CommitType {
	case "feat", "fix", "refactor", "chore", "perf", "docs", "test":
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
	knownProj := make(map[string]bool, len(s.ChangePlan))
	for i, cp := range s.ChangePlan {
		if strings.TrimSpace(cp.Project) == "" {
			return fmt.Errorf("change_plan[%d]: project is required", i)
		}
		knownProj[cp.Project] = true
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
	for i := range s.Characterization {
		ch := &s.Characterization[i]
		ch.Project = strings.TrimPrefix(strings.TrimSpace(ch.Project), "@")
		if ch.Project == "" {
			return fmt.Errorf("characterization[%d]: project is required", i)
		}
		if !knownProj[ch.Project] {
			return fmt.Errorf("characterization[%d]: unknown project %q (not in change_plan)", i, ch.Project)
		}
		if err := validateRelPath(ch.TestPath); err != nil {
			return fmt.Errorf("characterization[%d].test_path: %w", i, err)
		}
		ch.TestPath = path.Clean(strings.ReplaceAll(strings.TrimSpace(ch.TestPath), "\\", "/"))
		if len(ch.Covers) == 0 {
			return fmt.Errorf("characterization[%d] (%s): covers must not be empty", i, ch.TestPath)
		}
		for j, cov := range ch.Covers {
			if err := validateRelPath(cov); err != nil {
				return fmt.Errorf("characterization[%d].covers[%d]: %w", i, j, err)
			}
			ch.Covers[j] = path.Clean(strings.ReplaceAll(strings.TrimSpace(cov), "\\", "/"))
			if ch.Covers[j] == ch.TestPath {
				return fmt.Errorf("characterization[%d].covers[%d]: a test cannot cover its own test_path", i, j)
			}
		}
	}
	if s.SchemaVersion >= 2 && len(s.DoneWhen) == 0 {
		return fmt.Errorf("done_when must contain at least 1 acceptance criterion for schema_version %d", s.SchemaVersion)
	}
	for i, d := range s.DoneWhen {
		if strings.TrimSpace(d.Criterion) == "" {
			return fmt.Errorf("done_when[%d]: criterion is required", i)
		}
		if project := strings.TrimPrefix(strings.TrimSpace(d.Project), "@"); strings.TrimSpace(d.Verify) != "" && strings.TrimSpace(d.Project) != "" && !knownProj[project] {
			return fmt.Errorf("done_when[%d]: unknown project %q (not in change_plan)", i, d.Project)
		}
	}
	for i, qa := range s.QAScenarios {
		if strings.TrimSpace(qa.Flow) == "" {
			return fmt.Errorf("qa_scenarios[%d]: flow is required", i)
		}
		if strings.TrimSpace(qa.Expected) == "" {
			return fmt.Errorf("qa_scenarios[%d]: expected is required", i)
		}
		switch qa.Type {
		case "", "automated", "manual", "device":
		default:
			return fmt.Errorf("qa_scenarios[%d]: invalid type %q (expected automated, manual, or device)", i, qa.Type)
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

	if len(s.Characterization) > 0 {
		b.WriteString("## CHARACTERIZATION TESTS\n")
		for _, ch := range s.Characterization {
			fmt.Fprintf(&b, "- `@%s` `%s` — covers: `%s`", ch.Project, ch.TestPath, strings.Join(ch.Covers, "`, `"))
			if len(ch.ExpectedBehaviorChange) > 0 {
				fmt.Fprintf(&b, " | expected_behavior_change: `%s`", strings.Join(ch.ExpectedBehaviorChange, "`, `"))
			}
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}

	writeListSection(&b, "## RISKS", s.Risks)
	if len(s.DoneWhen) > 0 {
		lines := make([]string, 0, len(s.DoneWhen))
		for _, d := range s.DoneWhen {
			lines = append(lines, d.String())
		}
		writeListSection(&b, "## DONE WHEN", lines)
	}
	if len(s.QAScenarios) > 0 {
		b.WriteString("## QA SCENARIOS\n")
		for _, qa := range s.QAScenarios {
			if t := strings.TrimSpace(qa.Type); t != "" {
				fmt.Fprintf(&b, "- `[%s]` %s — %s\n", t, strings.TrimSpace(qa.Flow), strings.TrimSpace(qa.Expected))
			} else {
				fmt.Fprintf(&b, "- %s — %s\n", strings.TrimSpace(qa.Flow), strings.TrimSpace(qa.Expected))
			}
		}
		b.WriteByte('\n')
	}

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
