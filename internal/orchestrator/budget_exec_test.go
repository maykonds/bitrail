package orchestrator

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/store"
)

func TestFSMExecutionBudgetMaxPromptBytesBlocksBeforeCall(t *testing.T) {
	var calls atomic.Int32
	runner := &fakeRunner{
		handler: func(idx int, req agents.Request) (string, error) {
			calls.Add(1)
			return "should not run", nil
		},
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	eng.deps.Config.Guardrails.ExecutionBudgets = config.ExecutionBudgetsConfig{
		MaxPromptBytes: 10, // smaller than any real prompt
		OnExceed:       "escalate",
	}

	sess, err := eng.Start(context.Background(), StartOptions{
		Prompt:  "@demo test max prompt bytes",
		Profile: store.ProfileInspect,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	for range sess.Events() {
	}
	res := <-sess.Done()
	if calls.Load() != 0 {
		t.Fatalf("expected 0 CLI calls when max_prompt_bytes exceeded, got %d", calls.Load())
	}
	if res.FinalState != store.StateEscalated || res.Err == nil || !strings.Contains(res.Err.Error(), "max_prompt_bytes") {
		t.Fatalf("expected ESCALATED with max_prompt_bytes error, got state=%s err=%v", res.FinalState, res.Err)
	}
}

func TestFSMExecutionBudgetMaxCLICallsAbort(t *testing.T) {
	runID := newRunIDBox()
	var calls atomic.Int32
	runner := &usageRunner{
		inner: &fakeRunner{
			handler: func(idx int, req agents.Request) (string, error) {
				calls.Add(1)
				return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{
					SchemaVersion:    1,
					RunID:            runID.Get(),
					Status:           "ready_for_spec",
					AffectedProjects: []string{"demo"},
					Questions:        []contracts.Question{},
				}), nil
			},
		},
		usage: agents.Usage{Calls: 1},
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	eng.deps.Config.Guardrails.ExecutionBudgets = config.ExecutionBudgetsConfig{
		MaxCLICallsPerRun: 1, // allows Discovery (1), blocks Spec (2)
		OnExceed:          "abort",
	}

	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo test max calls"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())
	for range sess.Events() {
	}
	res := <-sess.Done()
	if calls.Load() != 1 {
		t.Fatalf("expected exactly 1 CLI call before abort, got %d", calls.Load())
	}
	if res.FinalState != store.StateError || res.Err == nil || !strings.Contains(res.Err.Error(), "max_cli_calls_per_run") {
		t.Fatalf("expected ERROR with max_cli_calls_per_run, got state=%s err=%v", res.FinalState, res.Err)
	}
}

func TestFSMExecutionBudgetMaxCostUSDEscalates(t *testing.T) {
	runID := newRunIDBox()
	var sawRemainingBudget float64
	runner := &usageRunner{
		inner: &fakeRunner{
			handler: func(idx int, req agents.Request) (string, error) {
				if idx == 0 {
					sawRemainingBudget = req.MaxBudgetUSD
				}
				return wrapJSON(t, "## Discovery\n", contracts.QuestionsReport{
					SchemaVersion:    1,
					RunID:            runID.Get(),
					Status:           "ready_for_spec",
					AffectedProjects: []string{"demo"},
					Questions:        []contracts.Question{},
				}), nil
			},
		},
		usage: agents.Usage{InputTokens: 100, OutputTokens: 50, CostUSD: 1.20, NumTurns: 1, Calls: 1},
	}

	eng, _, _, _ := setupTestEnv(t, runner, &fakeCheckRunner{})
	eng.deps.Config.Guardrails.ExecutionBudgets = config.ExecutionBudgetsConfig{
		MaxCostUSDPerRun: 1.00, // Discovery spends $1.20 -> Spec must be blocked
		OnExceed:         "escalate",
	}

	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo test max cost"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID.Set(sess.RunID())
	for range sess.Events() {
	}
	res := <-sess.Done()
	if sawRemainingBudget != 1.00 {
		t.Fatalf("expected initial MaxBudgetUSD=1.00, got %v", sawRemainingBudget)
	}
	if res.FinalState != store.StateEscalated || res.Err == nil || !strings.Contains(res.Err.Error(), "max_cost_usd_per_run") {
		t.Fatalf("expected ESCALATED with max_cost_usd_per_run, got state=%s err=%v", res.FinalState, res.Err)
	}
}

type usageRunner struct {
	inner *fakeRunner
	usage agents.Usage
}

func (u *usageRunner) Name() string                 { return u.inner.Name() }
func (u *usageRunner) CheckBinary() (string, error) { return u.inner.CheckBinary() }
func (u *usageRunner) BuildArgs(req agents.Request) ([]string, string, error) {
	return u.inner.BuildArgs(req)
}
func (u *usageRunner) Run(ctx context.Context, req agents.Request) (<-chan agents.StreamEvent, <-chan agents.Result) {
	ev, resCh := u.inner.Run(ctx, req)
	out := make(chan agents.Result, 1)
	go func() {
		r := <-resCh
		r.Usage = u.usage
		out <- r
		close(out)
	}()
	return ev, out
}
