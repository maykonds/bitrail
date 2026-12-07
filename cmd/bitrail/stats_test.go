package main

import (
	"bytes"
	"strings"
	"testing"

	"bitrail/internal/store"
)

func TestPrintRunStatsSeparatesProvidersAndFreshVsCache(t *testing.T) {
	st := store.New(t.TempDir())
	meta, err := st.CreateRun("@demo stats test", []string{"demo"}, "agy", "neon", "hydrogen")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	_ = st.AppendLedger(meta.RunID, store.LedgerEntry{
		InvocationID:    "discovery-001",
		Phase:           "discovery",
		Provider:        "claude",
		Model:           "opus",
		PromptBytes:     2048,
		DurationMs:      500,
		TelemetryStatus: "observed",
		Usage: store.PhaseUsage{
			InputTokens:          10,
			OutputTokens:         100,
			CacheReadInputTokens: 50000,
			CostUSD:              0.5,
			NumTurns:             2,
			Calls:                1,
		},
	})
	_ = st.AppendLedger(meta.RunID, store.LedgerEntry{
		InvocationID:    "execute-002",
		Phase:           "execute",
		Project:         "demo",
		Provider:        "agy",
		Model:           "gemini-4-hydrogen-medium",
		PromptBytes:     4096,
		DurationMs:      800,
		TelemetryStatus: "partial",
		Usage: store.PhaseUsage{
			InputTokens:  3000,
			OutputTokens: 400,
			Calls:        1,
		},
	})

	var buf bytes.Buffer
	if err := printRunStats(&buf, st, meta.RunID); err != nil {
		t.Fatalf("printRunStats: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"claude/opus", "agy/gemini-4-hydrogen-medium", "fresh=110", "cache_read=50000", "Totals by provider"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in stats output:\n%s", want, out)
		}
	}
}
