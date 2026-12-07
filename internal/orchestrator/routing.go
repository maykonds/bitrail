package orchestrator

import (
	"strings"
	"time"

	"bitrail/internal/agents"
)

// phaseRoute holds the resolved runner, role, model override, effort, and timeout for one phase.
type phaseRoute struct {
	runner        agents.AgentRunner
	provider      string
	role          agents.Role
	modelOverride string
	effort        string
	timeout       time.Duration
}

// resolvePhaseRoute computes the effective routing for phase from config.phase_routing,
// config.phase_overrides, and config.guardrails.phase_timeout_seconds.
// Cross-provider switching only activates when the Engine's runner is a real *agents.CLIRunner
// (preserving fake runners in unit tests).
func (s *RunSession) resolvePhaseRoute(phase string, fallbackRole agents.Role) phaseRoute {
	cfg := s.engine.deps.Config
	rt := phaseRoute{
		runner:   s.engine.deps.Runner,
		provider: s.engine.deps.Runner.Name(),
		role:     s.roleForPhase(phase, fallbackRole),
		timeout:  s.timeoutForPhase(phase),
	}

	ov, ok := cfg.PhaseOverrides[phase]
	if !ok {
		return rt
	}
	if m := strings.TrimSpace(ov.Model); m != "" {
		rt.modelOverride = m
	}
	if eff := strings.ToLower(strings.TrimSpace(ov.Effort)); eff != "" {
		rt.effort = eff
	}
	if ov.TimeoutSeconds > 0 {
		rt.timeout = time.Duration(ov.TimeoutSeconds) * time.Second
	}
	if prov := strings.TrimSpace(ov.Provider); prov != "" && prov != rt.provider {
		if _, isCLI := s.engine.deps.Runner.(*agents.CLIRunner); isCLI {
			if agCfg, exists := cfg.Agents[prov]; exists {
				if r, err := agents.NewRunner(prov, agCfg); err == nil {
					rt.runner = r
					rt.provider = prov
				}
			}
		}
	}
	return rt
}

func (s *RunSession) nativeSchema(schema string) string {
	if !s.engine.deps.Config.Guardrails.UseNativeJSONSchema {
		return ""
	}
	return schema
}
