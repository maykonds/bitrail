package orchestrator

import (
	"fmt"
	"strings"

	"bitrail/internal/preflight"
)

// Impact map artifacts (M24).
const (
	impactJSONArtifact = "01-impact.json"
	impactMDArtifact   = "01-impact.md"
)

// impactOptions returns the preflight impact options from guardrails.impact (nil = disabled).
func (s *RunSession) impactOptions(legacy bool) *preflight.ImpactOptions {
	cfg := s.engine.deps.Config.Guardrails.Impact
	cfg.Disabled = cfg.Disabled && !legacy
	return preflight.ImpactOptionsFromConfig(cfg, s.engine.deps.HomeDir)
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

// criticImpactChecklist recomputes co-change (and untouched callers in legacy mode) for the
// files actually changed (Go, 0 tokens). Returns "" when there is nothing to check or the
// impact map is disabled.
func (s *RunSession) criticImpactChecklist(rs *runState) string {
	opts := s.impactOptions(rs.policy.LegacyMode)
	if opts == nil || len(rs.changedByProj) == 0 {
		return ""
	}
	var b strings.Builder
	legacyActive := rs.policy.LegacyMode
	for _, projID := range rs.execOrder {
		changed := rs.changedByProj[projID]
		workDir := rs.workDirs[projID]
		if len(changed) == 0 || workDir == "" {
			continue
		}
		projLegacy := legacyActive || s.engine.deps.ProjectsFile.Projects[projID].IsLegacy()
		if projLegacy {
			legacyActive = true
		}
		paths := make([]string, 0, len(changed))
		for _, ch := range changed {
			paths = append(paths, ch.Path)
		}
		pi := preflight.ComputeImpact(s.ctx, preflight.ImpactInput{Project: projID, RepoDir: workDir, ExplicitSeeds: paths}, *opts)
		missing := pi.MissingCoChanges(paths)

		var untouchedCallers []preflight.ImpactCaller
		if projLegacy {
			untouchedCallers = preflight.UntouchedCallers(s.ctx, workDir, paths, opts.Timeout)
		}

		var untested []string
		for _, c := range pi.Coverage {
			if c.Test == "" && containsPath(paths, c.Path) {
				untested = append(untested, "`"+c.Path+"`")
			}
		}
		if len(untouchedCallers) == 0 && len(missing) == 0 && len(untested) == 0 {
			continue
		}
		fmt.Fprintf(&b, "### `@%s`\n", projID)
		for _, c := range untouchedCallers {
			fmt.Fprintf(&b, "- Chamador externo NÃO alterado: `%s` em `%s:%d` (`%s`) — em legado, se impactado e não tratado no diff nem justificado na Spec, reprovar como `major`.\n", c.Symbol, c.Path, c.Line, c.Text)
		}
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
	if legacyActive {
		return "# CHECKLIST DE IMPACTO LEGADO (Go, 0 tokens — POLÍTICA LEGADO ATIVA)\nRegra obrigatória em legado: qualquer chamador externo ou parceiro de co-change impactado pela mudança que NÃO foi tratado no diff nem explicitamente justificado em `05-spec.md` DEVE ser reportado como defeito `major` (inclua o arquivo em `scope_extension` se a correção exigir editá-lo).\n\n" + b.String()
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
