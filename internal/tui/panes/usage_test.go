package panes

import (
	"testing"

	"koda/internal/store"
)

func TestFormatUsageLine(t *testing.T) {
	if got := FormatUsageLine(store.PhaseUsage{}); got != "" {
		t.Fatalf("legacy runs without usage must render nothing, got %q", got)
	}
	got := FormatUsageLine(store.PhaseUsage{InputTokens: 2, OutputTokens: 4, CacheReadInputTokens: 12328, CacheCreationInputTokens: 13438, CostUSD: 0.0550288, Calls: 5})
	if want := "Custo:  25.8k tokens (cache 12.3k) · $0.0550 · 5 chamada(s)"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
