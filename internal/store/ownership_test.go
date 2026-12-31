package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"bitrail/internal/core/proc"
)

func TestOwnershipProtectsDemandsOfOtherLiveInstances(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "o.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	self, other, dead := proc.Self(), proc.Token(os.Getppid()), "999999999:1"
	for id, owner := range map[string]string{"mine": self, "other": other, "dead": dead} {
		if err := st.CreateDemand(ctx, &Demand{ID: id, Phase: PhaseExecuting}); err != nil {
			t.Fatal(err)
		}
		if ok, err := st.ClaimDemand(ctx, id, owner); err != nil || !ok {
			t.Fatalf("claim %s: %v %v", id, ok, err)
		}
	}
	phase := func(id string) DemandPhase {
		d, err := st.GetDemand(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return d.Phase
	}

	if err := st.CreateDemand(ctx, &Demand{ID: "born", Phase: PhaseQueued, Owner: other}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateDemand(ctx, &Demand{ID: "finished", Phase: PhaseDone}); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.ClaimDemand(ctx, "finished", other); err != nil || !ok {
		t.Fatalf("claim finished: %v %v", ok, err)
	}
	if ok, _ := st.ClaimDemand(ctx, "finished", self); ok {
		t.Fatal("two instances resumed the same demand")
	}
	if ok, _ := st.ClaimDemand(ctx, "other", self); ok {
		t.Fatal("claimed a demand another live instance is running")
	}
	if n, err := st.ReconcileOrphanedDemands(ctx, ""); err != nil || n != 1 || phase("dead") != PhaseCancelled {
		t.Fatalf("startup must cancel only the dead owner's demand: n=%d err=%v", n, err)
	}
	if n, err := st.ReconcileOrphanedDemands(ctx, self); err != nil || n != 1 || phase("mine") != PhaseCancelled {
		t.Fatalf("shutdown must release only its own demand: n=%d err=%v", n, err)
	}
	if phase("other") != PhaseExecuting {
		t.Fatal("another instance's demand was cancelled")
	}
}
