package orchestrator

import (
	"path/filepath"
	"strings"

	"bitrail/internal/contracts"
)

// projectFailures are the Gate 1 / Blind Critic failures attributed to one project; they
// drive which projects a FIX_PASS re-executes and what each fix prompt contains.
type projectFailures struct {
	Checks           []contracts.ProjectCheck
	Characterization []contracts.CharacterizationResult
	Scope            []contracts.ScopeViolation
	Defects          []contracts.Defect
}

func (f *projectFailures) empty() bool {
	return f == nil || (len(f.Checks) == 0 && len(f.Characterization) == 0 && len(f.Scope) == 0 && len(f.Defects) == 0)
}

// fixPlan is the outcome of attributing failures to projects.
type fixPlan struct {
	byProject map[string]*projectFailures
	// unattributed defects could not be mapped to a single project: every project is
	// re-executed (safe fallback) and receives them.
	unattributed []contracts.Defect
	// all forces re-executing every project when no failure could be attributed at all.
	all bool
}

func (p *fixPlan) runAll() bool { return p.all || len(p.unattributed) > 0 }

// failuresFor returns what the fix prompt of project must contain (nil = skip project).
func (p *fixPlan) failuresFor(project string) *projectFailures {
	f := p.byProject[project]
	if !p.runAll() {
		if f.empty() {
			return nil
		}
		return f
	}
	out := &projectFailures{}
	if f != nil {
		*out = *f
	}
	out.Defects = append(append([]contracts.Defect(nil), out.Defects...), p.unattributed...)
	return out
}

// buildFixPlan attributes failed checks, scope violations and Critic defects to projects.
// review may be nil (Gate 1 failure: the Critic did not run in this pass).
func buildFixPlan(gate1 *contracts.Gate1Report, review *contracts.ReviewReport, spec *contracts.Spec, execOrder []string) *fixPlan {
	plan := &fixPlan{byProject: make(map[string]*projectFailures, len(execOrder))}
	get := func(project string) *projectFailures {
		f, ok := plan.byProject[project]
		if !ok {
			f = &projectFailures{}
			plan.byProject[project] = f
		}
		return f
	}
	known := make(map[string]bool, len(execOrder))
	for _, p := range execOrder {
		known[p] = true
	}

	if gate1 != nil {
		for _, c := range gate1.ProjectChecks {
			if c.ExitCode != 0 {
				get(c.Project).Checks = append(get(c.Project).Checks, c)
			}
		}
		for _, ch := range gate1.Characterization {
			if !ch.Passed {
				get(ch.Project).Characterization = append(get(ch.Project).Characterization, ch)
			}
		}
		for _, v := range gate1.ScopeViolations {
			get(v.Project).Scope = append(get(v.Project).Scope, v)
		}
	}
	if review != nil && review.Verdict == "reject" {
		for _, d := range review.Defects {
			if proj := attributeDefect(d, spec, known); proj != "" {
				get(proj).Defects = append(get(proj).Defects, d)
			} else {
				plan.unattributed = append(plan.unattributed, d)
			}
		}
	}
	plan.all = true
	for _, f := range plan.byProject {
		if !f.empty() {
			plan.all = false
			break
		}
	}
	return plan
}

// attributeDefect maps a defect to a project: explicit project field, then an "@proj/" or
// "proj/" path prefix, then a unique match against the ChangePlan files. "" = unknown.
func attributeDefect(d contracts.Defect, spec *contracts.Spec, known map[string]bool) string {
	if p := strings.TrimPrefix(strings.TrimSpace(d.Project), "@"); known[p] {
		return p
	}
	file := filepath.ToSlash(strings.TrimSpace(d.File))
	if file == "" {
		return ""
	}
	if first, rest, ok := strings.Cut(strings.TrimPrefix(file, "@"), "/"); ok && known[first] && rest != "" {
		return first
	}
	if spec == nil {
		return ""
	}
	norm := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(file)), "./")
	match := ""
	for _, cp := range spec.ChangePlan {
		if !known[cp.Project] {
			continue
		}
		for _, fc := range cp.Files {
			if strings.TrimPrefix(filepath.ToSlash(filepath.Clean(fc.Path)), "./") == norm {
				if match != "" && match != cp.Project {
					return "" // ambiguous across projects
				}
				match = cp.Project
			}
		}
	}
	return match
}
