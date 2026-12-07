package orchestrator

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"bitrail/internal/contracts"
	"bitrail/internal/gitops"
)

// scopeExtensionsArtifact persists every scope extension granted in a run.
const scopeExtensionsArtifact = "07-scope-extensions.json"

// maxScopeExtensionFiles bounds how many out-of-plan files a run may unlock in total, so a
// Critic defect cannot silently turn the bounded FIX_PASS into an unbounded refactor.
const maxScopeExtensionFiles = 8

// normalizeScopePath cleans a project-relative path; "" = unsafe (absolute, escapes the
// project root, or empty).
func normalizeScopePath(p string) string {
	p = strings.TrimSpace(filepath.ToSlash(p))
	p = strings.TrimPrefix(p, "@")
	if p == "" || strings.HasPrefix(p, "/") || filepath.IsAbs(p) {
		return ""
	}
	p = strings.TrimPrefix(path.Clean(p), "./")
	if p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return ""
	}
	return p
}

// grantScopeExtensions derives, deterministically, which out-of-plan files the rejected
// review unlocks: only blocker/major defects attributed to a known project, safe relative
// paths outside .bitrail/ memory and not already in the ChangePlan. prior extensions are kept
// (cumulative) and the total is capped by maxScopeExtensionFiles. It returns the full
// updated set, the newly granted entries and human-readable refusals.
func grantScopeExtensions(review *contracts.ReviewReport, spec *contracts.Spec, execOrder []string, prior []contracts.ScopeExtension) (all, granted []contracts.ScopeExtension, refused []string) {
	all = append([]contracts.ScopeExtension(nil), prior...)
	if review == nil || review.Verdict != "reject" || spec == nil {
		return all, nil, nil
	}
	known := make(map[string]bool, len(execOrder))
	for _, p := range execOrder {
		known[p] = true
	}
	have := make(map[string]bool, len(all))
	for _, e := range all {
		have[e.Project+"\x00"+e.File] = true
	}
	for _, d := range review.Defects {
		if len(d.ScopeExtension) == 0 {
			continue
		}
		sev := strings.ToLower(strings.TrimSpace(d.Severity))
		if sev != "blocker" && sev != "major" {
			refused = append(refused, fmt.Sprintf("%s: scope_extension ignorado (severidade %q; só blocker/major)", d.ID, d.Severity))
			continue
		}
		proj := attributeDefect(d, spec, known)
		if proj == "" {
			refused = append(refused, fmt.Sprintf("%s: scope_extension ignorado (projeto não identificado)", d.ID))
			continue
		}
		plan, _ := findChangePlan(spec, proj)
		inPlan := make(map[string]bool, len(plan.Files))
		for _, f := range plan.Files {
			inPlan[normalizeScopePath(f.Path)] = true
		}
		for _, raw := range d.ScopeExtension {
			file := normalizeScopePath(raw)
			// Accept an "@proj/" or "proj/" prefix pointing at the defect's own project.
			if first, rest, ok := strings.Cut(file, "/"); ok && first == proj && rest != "" && !inPlan[file] {
				file = rest
			}
			switch {
			case file == "":
				refused = append(refused, fmt.Sprintf("%s: caminho inválido %q", d.ID, raw))
			case gitops.IsMemoryFile(file):
				refused = append(refused, fmt.Sprintf("%s: %s é memória BitRail (não liberável)", d.ID, file))
			case inPlan[file] || have[proj+"\x00"+file]:
				// already allowed
			case len(all) >= maxScopeExtensionFiles:
				refused = append(refused, fmt.Sprintf("%s: @%s %s recusado (limite de %d arquivos extras)", d.ID, proj, file, maxScopeExtensionFiles))
			default:
				ext := contracts.ScopeExtension{Project: proj, File: file, DefectID: d.ID, Pass: review.Pass}
				have[proj+"\x00"+file] = true
				all = append(all, ext)
				granted = append(granted, ext)
			}
		}
	}
	return all, granted, refused
}

// effectivePlan is the project's ChangePlan plus characterization test files and scope extensions.
func effectivePlan(spec *contracts.Spec, project string, exts []contracts.ScopeExtension) (contracts.ProjectChangePlan, bool) {
	plan, ok := findChangePlan(spec, project)
	if !ok {
		return plan, false
	}
	have := make(map[string]bool, len(plan.Files))
	for _, f := range plan.Files {
		have[normalizeScopePath(f.Path)] = true
	}
	var extra []contracts.FileChange
	for _, ch := range spec.CharacterizationFor(project) {
		norm := normalizeScopePath(ch.TestPath)
		if norm != "" && !have[norm] {
			have[norm] = true
			extra = append(extra, contracts.FileChange{
				Path:   norm,
				Action: "create",
				Intent: fmt.Sprintf("characterization test covering %s", strings.Join(ch.Covers, ", ")),
			})
		}
	}
	for _, e := range exts {
		norm := normalizeScopePath(e.File)
		if e.Project == project && norm != "" && !have[norm] {
			have[norm] = true
			extra = append(extra, contracts.FileChange{
				Path:   e.File,
				Action: "modify",
				Intent: fmt.Sprintf("scope extension granted by Blind Critic %s (fix only what %s requires)", e.DefectID, e.DefectID),
			})
		}
	}
	if len(extra) > 0 {
		plan.Files = append(append([]contracts.FileChange(nil), plan.Files...), extra...)
	}
	return plan, true
}

// extensionsFor returns the extensions of project (stable order).
func extensionsFor(exts []contracts.ScopeExtension, project string) []contracts.ScopeExtension {
	var out []contracts.ScopeExtension
	for _, e := range exts {
		if e.Project == project {
			out = append(out, e)
		}
	}
	return out
}

// dropExtendedViolations removes the scope violations already covered by extensions (a
// resumed run must not tell the Executor to revert a file the Critic required).
func dropExtendedViolations(g *contracts.Gate1Report, exts []contracts.ScopeExtension) *contracts.Gate1Report {
	if g == nil || len(exts) == 0 || len(g.ScopeViolations) == 0 {
		return g
	}
	allowed := make(map[string]bool, len(exts))
	for _, e := range exts {
		allowed[e.Project+"\x00"+e.File] = true
	}
	cp := *g
	cp.ScopeViolations = nil
	for _, v := range g.ScopeViolations {
		if !allowed[v.Project+"\x00"+normalizeScopePath(v.File)] {
			cp.ScopeViolations = append(cp.ScopeViolations, v)
		}
	}
	if len(cp.ScopeViolations) == 0 {
		cp.ScopeViolations = []contracts.ScopeViolation{}
		passed := true
		for _, c := range cp.ProjectChecks {
			if c.ExitCode != 0 {
				passed = false
				break
			}
		}
		for _, ch := range cp.Characterization {
			if !ch.Passed {
				passed = false
				break
			}
		}
		cp.Passed = passed
	}
	return &cp
}

// loadScopeExtensions reads 07-scope-extensions.json (nil when absent or invalid).
func loadScopeExtensions(raw []byte) []contracts.ScopeExtension {
	var r contracts.ScopeExtensionsReport
	if json.Unmarshal(raw, &r) != nil || r.SchemaVersion != 1 {
		return nil
	}
	var out []contracts.ScopeExtension
	for _, e := range r.Extensions {
		if f := normalizeScopePath(e.File); f != "" && e.Project != "" && !gitops.IsMemoryFile(f) {
			e.File = f
			out = append(out, e)
		}
	}
	if len(out) > maxScopeExtensionFiles {
		out = out[:maxScopeExtensionFiles]
	}
	return out
}

// applyScopeExtensions grants the extensions of a rejected review, logs every grant and
// refusal, and persists the cumulative set. Called right before the Critic-driven FIX_PASS.
func (s *RunSession) applyScopeExtensions(rs *runState, review *contracts.ReviewReport) error {
	all, granted, refused := grantScopeExtensions(review, rs.spec, rs.execOrder, rs.scopeExt)
	for _, r := range refused {
		s.emit(Event{Type: EventLog, Phase: "critic", Message: "Scope extension: " + r})
	}
	if len(granted) == 0 {
		return nil
	}
	for _, e := range granted {
		s.emit(Event{Type: EventLog, Phase: "critic", Project: e.Project, Message: fmt.Sprintf("Scope extension granted: @%s %s (Blind Critic %s)", e.Project, e.File, e.DefectID)})
	}
	rs.scopeExt = all
	if err := s.engine.deps.Store.WriteJSONArtifact(s.runID, scopeExtensionsArtifact, contracts.ScopeExtensionsReport{SchemaVersion: 1, Extensions: all}); err != nil {
		return fmt.Errorf("write %s: %w", scopeExtensionsArtifact, err)
	}
	s.emit(Event{Type: EventArtifactWritten, Phase: "critic", Artifact: scopeExtensionsArtifact})
	return nil
}
