package panes

import (
	"testing"

	"bitrail/internal/store"
)

func TestFormatUsageLine(t *testing.T) {
	if got := FormatUsageLine(store.PhaseUsage{}); got != "" {
		t.Fatalf("legacy runs without usage must render nothing, got %q", got)
	}
	got := FormatUsageLine(store.PhaseUsage{InputTokens: 2, OutputTokens: 4, CacheReadInputTokens: 12328, CacheCreationInputTokens: 13438, CostUSD: 0.0550288, Calls: 5})
	if want := "Custo:  13.4k novos + 12.3k cache · $0.0550 · 5 chamada(s)"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	noCache := FormatUsageLine(store.PhaseUsage{InputTokens: 3000, OutputTokens: 400, Calls: 1})
	if want := "Custo:  3.4k tokens · 1 chamada(s)"; noCache != want {
		t.Fatalf("got %q, want %q", noCache, want)
	}
}
