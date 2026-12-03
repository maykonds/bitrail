package orchestrator

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"koda/internal/preflight"
)

// Impact map artifacts (M24).
const (
	impactJSONArtifact = "01-impact.json"
	impactMDArtifact   = "01-impact.md"
)

// impactOptions returns the preflight impact options from guardrails.impact (nil = disabled).
func (s *RunSession) impactOptions() *preflight.ImpactOptions {
	ic := s.engine.deps.Config.Guardrails.Impact
	if ic.Disabled {
		return nil
	}
	opts := &preflight.ImpactOptions{HistoryCommits: ic.HistoryCommits}
	if ic.TimeoutMS > 0 {
		opts.Timeout = time.Duration(ic.TimeoutMS) * time.Millisecond
	}
	if s.engine.deps.HomeDir != "" {
		opts.CacheDir = filepath.Join(s.engine.deps.HomeDir, "cache", "impact")
	}
	return opts
}

// writeImpactArtifacts persists 01-impact.json / 01-impact.md (best-effort: the map is
// already embedded in 01-context.md, so a write failure only costs the TUI summary).
func (s *RunSession) writeImpactArtifacts(rep *preflight.ImpactReport) {
	st := s.engine.deps.Store
	if err := st.WriteJSONArtifact(s.runID, impactJSONArtifact, rep); err == nil {
		s.emit(Event{Type: EventArtifactWritten, Phase: "preflight", Artifact: impactJSONArtifact})
	}
	if err := st.WriteArtifact(s.runID, impactMDArtifact, []byte(rep.Markdown())); err == nil {
		s.emit(Event{Type: EventArtifactWritten, Phase: "preflight", Artifact: impactMDArtifact})
	}
	callers, co, areas := rep.Counts()
	s.emit(Event{Type: EventLog, Phase: "preflight", Message: fmt.Sprintf("Mapa de impacto (0 tokens): %d referência(s), %d co-change, %d área(s)", callers, co, areas)})
}

// criticImpactChecklist recomputes co-change for the files actually changed (Go, 0 tokens)
// and lists historically coupled files left untouched, plus changed files without tests.
// Returns "" when there is nothing to check or the impact map is disabled.
func (s *RunSession) criticImpactChecklist(rs *runState) string {
	opts := s.impactOptions()
	if opts == nil || len(rs.changedByProj) == 0 {
		return ""
	}
	var b strings.Builder
	for _, projID := range rs.execOrder {
		changed := rs.changedByProj[projID]
		workDir := rs.workDirs[projID]
		if len(changed) == 0 || workDir == "" {
			continue
		}
		paths := make([]string, 0, len(changed))
		for _, ch := range changed {
			paths = append(paths, ch.Path)
		}
		pi := preflight.ComputeImpact(s.ctx, preflight.ImpactInput{Project: projID, RepoDir: workDir, ExplicitSeeds: paths}, *opts)
		missing := pi.MissingCoChanges(paths)
		var untested []string
		for _, c := range pi.Coverage {
			if c.Test == "" && containsPath(paths, c.Path) {
				untested = append(untested, "`"+c.Path+"`")
			}
		}
		if len(missing) == 0 && len(untested) == 0 {
			continue
		}
		fmt.Fprintf(&b, "### `@%s`\n", projID)
		for _, m := range missing {
			fmt.Fprintf(&b, "- `%s` mudou; historicamente `%s` muda junto (%d commits, %.0f%%) e NÃO foi alterado: confirme que não precisa.\n", m.Seed, m.Path, m.Support, m.Confidence*100)
		}
		if len(untested) > 0 {
			fmt.Fprintf(&b, "- Alterados sem teste por convenção: %s\n", strings.Join(untested, ", "))
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "# CHECKLIST DE IMPACTO (Go, 0 tokens)\nSinais históricos do git, não defeitos: reprove (`major`) só se o código mostrar que o arquivo acoplado precisava mudar.\n\n" + b.String()
}

func containsPath(paths []string, p string) bool {
	for _, x := range paths {
		if x == p {
			return true
		}
	}
	return false
}
