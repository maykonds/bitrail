package orchestrator

import (
	"fmt"

	"bitrail/internal/store"
)

// checkPreInvocationBudget enforces configured execution_budgets BEFORE spawning an agent CLI.
// Limits are strictly preventive (never triggers retries or automatic provider swaps).
func (s *RunSession) checkPreInvocationBudget(phase string, promptBytes int) *runEnd {
	eb := s.engine.deps.Config.Guardrails.ExecutionBudgets
	if eb.MaxPromptBytes <= 0 && eb.MaxCLICallsPerRun <= 0 && eb.MaxCostUSDPerRun <= 0 {
		return nil
	}

	if eb.MaxPromptBytes > 0 && promptBytes > eb.MaxPromptBytes {
		return s.budgetExceededEnd(phase, fmt.Sprintf("prompt size %d bytes exceeds max_prompt_bytes (%d)", promptBytes, eb.MaxPromptBytes))
	}

	s.mu.RLock()
	total := s.meta.TotalUsage()
	s.mu.RUnlock()

	if eb.MaxCLICallsPerRun > 0 && total.Calls >= eb.MaxCLICallsPerRun {
		return s.budgetExceededEnd(phase, fmt.Sprintf("CLI calls %d reached max_cli_calls_per_run (%d)", total.Calls, eb.MaxCLICallsPerRun))
	}
	if eb.MaxCostUSDPerRun > 0 && total.CostUSD >= eb.MaxCostUSDPerRun {
		return s.budgetExceededEnd(phase, fmt.Sprintf("accumulated cost $%.4f reached max_cost_usd_per_run ($%.4f)", total.CostUSD, eb.MaxCostUSDPerRun))
	}
	return nil
}

// remainingCostBudgetUSD returns the remaining per-run USD budget (> 0) for CLIs that
// support native spend caps (e.g. claude --max-budget-usd), or 0 when unlimited/exhausted.
func (s *RunSession) remainingCostBudgetUSD() float64 {
	capUSD := s.engine.deps.Config.Guardrails.ExecutionBudgets.MaxCostUSDPerRun
	if capUSD <= 0 {
		return 0
	}
	s.mu.RLock()
	spent := s.meta.TotalUsage().CostUSD
	s.mu.RUnlock()
	rem := capUSD - spent
	if rem <= 0 {
		return 0
	}
	return rem
}

func (s *RunSession) budgetExceededEnd(phase, reason string) *runEnd {
	msg := fmt.Sprintf("Execution Budget Guard [%s]: %s", phase, reason)
	s.emit(Event{Type: EventLog, Phase: phase, Message: msg})
	if s.engine.deps.Config.Guardrails.ExecutionBudgets.EffectiveOnExceed() == "abort" {
		return endWith(store.StateError, fmt.Errorf("%s", msg))
	}
	s.transition(store.StateEscalated, msg)
	return endWith(store.StateEscalated, fmt.Errorf("%s", msg))
}
