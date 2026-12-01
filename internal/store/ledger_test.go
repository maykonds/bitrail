package store

import (
	"testing"
)

func TestLedgerAppendAndRead(t *testing.T) {
	st := New(t.TempDir())
	meta, err := st.CreateRun("@demo test ledger", []string{"demo"}, "claude", "opus", "sonnet")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	// Missing ledger returns nil, nil.
	if got, err := st.ReadLedger(meta.RunID); err != nil || len(got) != 0 {
		t.Fatalf("expected empty ledger, got %v err=%v", got, err)
	}

	e1 := LedgerEntry{
		InvocationID:    "discovery-001",
		Phase:           "discovery",
		Provider:        "claude",
		Model:           "opus",
		PromptBytes:     4096,
		DurationMs:      1200,
		TelemetryStatus: "observed",
		Usage: PhaseUsage{
			InputTokens:              10,
			OutputTokens:             500,
			CacheReadInputTokens:     20000,
			CacheCreationInputTokens: 3000,
			CostUSD:                  0.25,
			NumTurns:                 3,
			Calls:                    1,
		},
		ToolCalls: map[string]int{"Read": 2},
	}
	e2 := LedgerEntry{
		InvocationID:    "execute-002",
		Phase:           "execute",
		Project:         "demo",
		Provider:        "agy",
		Model:           "gemini-4-hydrogen-medium",
		PromptBytes:     8192,
		DurationMs:      3500,
		TelemetryStatus: "partial",
		Usage: PhaseUsage{
			InputTokens:  12000,
			OutputTokens: 1500,
			Calls:        1,
		},
	}
	if err := st.AppendLedger(meta.RunID, e1); err != nil {
		t.Fatalf("AppendLedger e1: %v", err)
	}
	if err := st.AppendLedger(meta.RunID, e2); err != nil {
		t.Fatalf("AppendLedger e2: %v", err)
	}

	got, err := st.ReadLedger(meta.RunID)
	if err != nil {
		t.Fatalf("ReadLedger: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(got))
	}
	if got[0].Provider != "claude" || got[0].Usage.FreshTokens() != 3510 || got[0].ToolCalls["Read"] != 2 {
		t.Fatalf("unexpected entry 0: %+v", got[0])
	}
	if got[1].Provider != "agy" || got[1].Project != "demo" || got[1].TelemetryStatus != "partial" {
		t.Fatalf("unexpected entry 1: %+v", got[1])
	}
}
