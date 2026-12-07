package orchestrator

import (
	"testing"

	"bitrail/internal/contracts"
	"bitrail/internal/store"
)

func TestNormalizeIntentDirectPreservesOriginalRequest(t *testing.T) {
	ir := NormalizeIntentDirect("  @demo corrigir typo no botão  ", []string{"demo"}, store.ProfileFast)
	if err := ir.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if ir.CompilationMode != contracts.IntentModeDirect || ir.OriginalRequest != "@demo corrigir typo no botão" {
		t.Fatalf("unexpected direct IntentIR: %+v", ir)
	}
	if ir.RecommendedScope.ReadOnly {
		t.Fatal("FAST profile must not be read-only")
	}
}

func TestResolveEffectivePolicyEnforcesSecurityInvariants(t *testing.T) {
	// 1. Read-only inspect requested by human can NEVER be widened by IntentIR.
	pol := ResolveEffectivePolicy(store.ProfileInspect, &contracts.IntentIR{
		RecommendedProfile: store.ProfileFast,
		RecommendedScope:   contracts.ScopeRecommendation{ReadOnly: false},
	}, []string{"demo"})
	if pol.EffectiveProfile != store.ProfileInspect || !pol.AuthorizedReadOnly || !pol.DowngradeBlocked {
		t.Fatalf("inspect must never be widened: %+v", pol)
	}

	// 2. Strict requested by human can NEVER be downgraded to fast/standard.
	pol = ResolveEffectivePolicy(store.ProfileStrict, &contracts.IntentIR{
		RecommendedProfile: store.ProfileFast,
	}, []string{"demo"})
	if pol.EffectiveProfile != store.ProfileStrict || !pol.DowngradeBlocked {
		t.Fatalf("strict must never be downgraded: %+v", pol)
	}

	// 3. Fast requested by human CAN be promoted upward to strict when IntentIR flags high risk.
	pol = ResolveEffectivePolicy(store.ProfileFast, &contracts.IntentIR{
		RecommendedProfile: store.ProfileStrict,
	}, []string{"demo"})
	if pol.EffectiveProfile != store.ProfileStrict || !pol.Promoted {
		t.Fatalf("expected fast -> strict promotion: %+v", pol)
	}

	// 4. Multi-project fast demand is promoted to standard deterministically.
	pol = ResolveEffectivePolicy(store.ProfileFast, nil, []string{"a", "b"})
	if pol.EffectiveProfile != store.ProfileStandard || !pol.Promoted {
		t.Fatalf("expected multi-project fast -> standard promotion: %+v", pol)
	}

	// 5. Unset profile honors safe read-only recommendation from IntentIR.
	pol = ResolveEffectivePolicy("", &contracts.IntentIR{
		RecommendedProfile: store.ProfileInspect,
		RecommendedScope:   contracts.ScopeRecommendation{ReadOnly: true},
	}, []string{"demo"})
	if pol.EffectiveProfile != store.ProfileInspect || !pol.AuthorizedReadOnly {
		t.Fatalf("expected unset profile to honor read-only recommendation: %+v", pol)
	}
}
