package bench

import (
	"strings"
	"testing"

	"koda/internal/contracts"
	"koda/internal/store"
)

func TestBuildPassiveReportSeparatesProvidersAndComputesRates(t *testing.T) {
	st := store.New(t.TempDir())

	// Run 1: agy, first-pass accepted, 0 resumes, 1 repair call.
	m1, err := st.CreateRun("@demo first pass", []string{"demo"}, "agy", "neon", "hydrogen")
	if err != nil {
		t.Fatal(err)
	}
	m1.State = store.StateDone
	_ = st.SaveMeta(m1)
	_ = st.WriteJSONArtifact(m1.RunID, "06-gate1.json", contracts.Gate1Report{SchemaVersion: 1, Pass: 1, Passed: true})
	_ = st.WriteJSONArtifact(m1.RunID, "09-delivery.json", contracts.DeliveryReport{SchemaVersion: 1, RunID: m1.RunID, Strategy: "commit_only"})
	_ = st.AppendLedger(m1.RunID, store.LedgerEntry{
		InvocationID: "execute-001",
		Phase:        "execute",
		Provider:     "agy",
		Usage:        store.PhaseUsage{InputTokens: 1000, OutputTokens: 200, Calls: 1},
		RepairUsage:  &store.PhaseUsage{InputTokens: 100, OutputTokens: 50, Calls: 1},
	})

	// Run 2: claude, accepted after fix pass + 2 resumes.
	m2, err := st.CreateRun("@demo fix pass", []string{"demo"}, "claude", "opus", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	m2.State = store.StateDone
	_ = st.SaveMeta(m2)
	_ = st.WriteJSONArtifact(m2.RunID, "06-gate1.json", contracts.Gate1Report{SchemaVersion: 1, Pass: 2, Passed: true})
	_ = st.WriteArtifact(m2.RunID, "run.log", []byte("=== RESUMING RUN ===\n=== RESUMING RUN ===\n"))
	_ = st.AppendLedger(m2.RunID, store.LedgerEntry{
		InvocationID: "execute-001",
		Phase:        "execute",
		Provider:     "claude",
		Usage:        store.PhaseUsage{InputTokens: 10, OutputTokens: 500, CacheReadInputTokens: 90000, CostUSD: 1.25, Calls: 1},
	})

	rep, err := BuildPassiveReport(st)
	if err != nil {
		t.Fatalf("BuildPassiveReport: %v", err)
	}
	if rep.TotalRuns != 2 || len(rep.ByProvider) != 2 {
		t.Fatalf("unexpected report summary: %+v", rep)
	}
	agy := rep.ByProvider[0]
	claude := rep.ByProvider[1]
	if agy.Provider != "agy" || agy.FirstPassSuccessRate != 1.0 || agy.InvalidContractRate != 0.5 || agy.TotalFreshTokens != 1350 {
		t.Fatalf("unexpected agy metrics: %+v", agy)
	}
	if claude.Provider != "claude" || claude.FirstPassSuccessRate != 0 || claude.FixPassRate != 1.0 || claude.HumanResumesPerRun != 2.0 || claude.TotalCacheReadTokens != 90000 {
		t.Fatalf("unexpected claude metrics: %+v", claude)
	}

	md := FormatMarkdown(rep)
	for _, want := range []string{"| agy |", "| claude |", "First-Pass", "Fresh Tok/Acc"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
}
