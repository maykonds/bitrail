package router

import (
	"strings"
	"testing"

	"bitrail/internal/core/repo"
)

func TestAutoTriageLanesAndGuardrails(t *testing.T) {
	normalCfg := repo.DefaultConfig("api", []string{"go"})
	normalCfg.Project.CriticalPaths = []string{"internal/payments/**", "migrations/**"}
	normalCfg.Gates.Commands = []repo.GateCommand{{Name: "test", Cmd: "go test ./..."}}

	legacyCfg := repo.DefaultConfig("erp", []string{"php"})
	legacyCfg.Project.Legacy = true
	legacyCfg.Gates.Commands = []repo.GateCommand{{Name: "lint", Cmd: "php -l index.php"}}

	t.Run("inspect read-only inquiry", func(t *testing.T) {
		p := Plan(TriageRequest{
			Prompt:   "@api como funciona a fila de retry?",
			Projects: []TargetProject{{Alias: "api", Config: normalCfg}},
		})
		if p.Lane != LaneInspect || !p.ReadOnly || p.UseWorktree || p.MemorySync || p.BlindCritic {
			t.Fatalf("unexpected inspect plan: %+v", p)
		}
	})

	t.Run("fast narrow change", func(t *testing.T) {
		p := Plan(TriageRequest{
			Prompt:   "@api adicione log de correlation_id no handler de health",
			Projects: []TargetProject{{Alias: "api", Config: normalCfg}},
		})
		if p.Lane != LaneFast || !p.UseWorktree || !p.GatesEnabled || !p.MemorySync || p.BlindCritic {
			t.Fatalf("unexpected fast plan: %+v", p)
		}
	})

	t.Run("critical_paths promotes to plan + blind-critic", func(t *testing.T) {
		p := Plan(TriageRequest{
			Prompt:   "@api ajuste validação em internal/payments/charge.go",
			Projects: []TargetProject{{Alias: "api", Config: normalCfg}},
		})
		if p.Lane != LanePlan || !p.BlindCritic || len(p.MatchedCritical) == 0 {
			t.Fatalf("expected plan + blind-critic for critical path, got %+v", p)
		}
	})

	t.Run("legacy project activates legacy-map + plan + blind-critic", func(t *testing.T) {
		p := Plan(TriageRequest{
			Prompt:   "@erp corrija typo no rodapé",
			Projects: []TargetProject{{Alias: "erp", Config: legacyCfg}},
		})
		if p.Lane != LanePlan || !p.LegacyImpactMap || !p.BlindCritic {
			t.Fatalf("expected legacy safeguards, got %+v", p)
		}
		summary := p.FormatOneLine()
		if !strings.Contains(summary, "legacy-map") || !strings.Contains(summary, "blind-critic") || !strings.Contains(summary, "worktree") {
			t.Fatalf("unexpected one-line summary: %s", summary)
		}
	})

	t.Run("two projects trigger cross lane", func(t *testing.T) {
		p := Plan(TriageRequest{
			Prompt: "@api @erp sincronizar payload de fatura",
			Projects: []TargetProject{
				{Alias: "api", Config: normalCfg},
				{Alias: "erp", Config: legacyCfg},
			},
		})
		if p.Lane != LaneCross || !p.SharedContract || !p.BlindCritic {
			t.Fatalf("expected cross lane, got %+v", p)
		}
	})

	t.Run("1-key override forces fast and disables blind critic", func(t *testing.T) {
		base := Plan(TriageRequest{
			Prompt:   "@erp corrija typo",
			Projects: []TargetProject{{Alias: "erp", Config: legacyCfg}},
		})
		off := false
		ov := base.ApplyOverride(Override{Lane: LaneFast, BlindCritic: &off})
		if !ov.Overridden || ov.Lane != LaneFast || ov.BlindCritic {
			t.Fatalf("override failed: %+v", ov)
		}
		if !strings.HasPrefix(ov.FormatOneLine(), "[override: fast |") {
			t.Fatalf("unexpected override summary: %s", ov.FormatOneLine())
		}
	})
}
