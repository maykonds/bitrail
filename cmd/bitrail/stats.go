package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"bitrail/internal/store"
)

func runStats(args []string) error {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override BitRail home directory (default ~/.bitrail)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	homeDir, err := resolveHome(*homeFlag)
	if err != nil {
		return err
	}
	st := store.New(homeDir)
	runID := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if runID != "" {
		return printRunStats(os.Stdout, st, runID)
	}
	return printAllStats(os.Stdout, st)
}

func printRunStats(w io.Writer, st *store.Store, runID string) error {
	meta, err := st.LoadMeta(runID)
	if err != nil {
		return fmt.Errorf("load run %s: %w", runID, err)
	}
	profile := meta.Profile
	if profile == "" {
		profile = store.ProfileStandard
	}
	fmt.Fprintf(w, "Run: %s | state=%s | profile=%s | agent=%s\n", meta.RunID, meta.State, profile, meta.Agent)

	ledger, err := st.ReadLedger(runID)
	if err != nil {
		return err
	}
	if len(ledger) > 0 {
		byProvider := make(map[string]*store.PhaseUsage)
		fmt.Fprintf(w, "\nInvocations (%d):\n", len(ledger))
		for _, e := range ledger {
			prov := e.Provider
			if prov == "" {
				prov = "unknown"
			}
			if byProvider[prov] == nil {
				byProvider[prov] = &store.PhaseUsage{}
			}
			byProvider[prov].Add(e.Usage)
			if e.RepairUsage != nil {
				byProvider[prov].Add(*e.RepairUsage)
			}
			proj := ""
			if e.Project != "" {
				proj = " @" + e.Project
			}
			fmt.Fprintf(w, "  %-14s %-12s%s  %s/%s  fresh=%d cache_read=%d turns=%d cost=$%.4f prompt=%dB %dms [%s]\n",
				e.InvocationID, e.Phase, proj, prov, e.Model,
				e.Usage.FreshTokens(), e.Usage.CacheReadInputTokens, e.Usage.NumTurns, e.Usage.CostUSD,
				e.PromptBytes, e.DurationMs, e.TelemetryStatus)
		}
		fmt.Fprintln(w, "\nTotals by provider (never summed across providers):")
		provs := sortedKeys(byProvider)
		for _, prov := range provs {
			u := byProvider[prov]
			fmt.Fprintf(w, "  %-10s calls=%d turns=%d fresh=%d (in=%d out=%d cache_create=%d) cache_read=%d cost=$%.4f\n",
				prov, u.Calls, u.NumTurns, u.FreshTokens(), u.InputTokens, u.OutputTokens, u.CacheCreationInputTokens, u.CacheReadInputTokens, u.CostUSD)
		}
		return nil
	}

	// Fallback for legacy runs without usage-ledger.jsonl.
	fmt.Fprintln(w, "\nPhases (from meta.json — legacy run without usage-ledger.jsonl):")
	phases := make([]string, 0, len(meta.Usage))
	for p := range meta.Usage {
		phases = append(phases, p)
	}
	sort.Strings(phases)
	for _, p := range phases {
		u := meta.Usage[p]
		fmt.Fprintf(w, "  %-12s calls=%d turns=%d fresh=%d (in=%d out=%d cache_create=%d) cache_read=%d cost=$%.4f\n",
			p, u.Calls, u.NumTurns, u.FreshTokens(), u.InputTokens, u.OutputTokens, u.CacheCreationInputTokens, u.CacheReadInputTokens, u.CostUSD)
	}
	tot := meta.TotalUsage()
	fmt.Fprintf(w, "\nTotal: calls=%d turns=%d fresh=%d cache_read=%d all=%d cost=$%.4f\n",
		tot.Calls, tot.NumTurns, tot.FreshTokens(), tot.CacheReadInputTokens, tot.TotalTokens(), tot.CostUSD)
	return nil
}

func printAllStats(w io.Writer, st *store.Store) error {
	runs, err := st.ListRuns()
	if err != nil {
		return err
	}
	if len(runs) == 0 {
		fmt.Fprintln(w, "No runs found.")
		return nil
	}
	type provAgg struct {
		runs  int
		usage store.PhaseUsage
	}
	byProvider := make(map[string]*provAgg)
	for _, r := range runs {
		ledger, _ := st.ReadLedger(r.RunID)
		if len(ledger) > 0 {
			seenProv := make(map[string]bool)
			for _, e := range ledger {
				prov := e.Provider
				if prov == "" {
					prov = "unknown"
				}
				if byProvider[prov] == nil {
					byProvider[prov] = &provAgg{}
				}
				if !seenProv[prov] {
					byProvider[prov].runs++
					seenProv[prov] = true
				}
				byProvider[prov].usage.Add(e.Usage)
				if e.RepairUsage != nil {
					byProvider[prov].usage.Add(*e.RepairUsage)
				}
			}
			continue
		}
		prov := r.Agent
		if prov == "" {
			prov = "unknown"
		}
		if byProvider[prov] == nil {
			byProvider[prov] = &provAgg{}
		}
		byProvider[prov].runs++
		byProvider[prov].usage.Add(r.TotalUsage())
	}

	fmt.Fprintf(w, "BitRail Telemetry Summary (%d run(s), grouped by provider):\n", len(runs))
	keys := make([]string, 0, len(byProvider))
	for k := range byProvider {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, prov := range keys {
		agg := byProvider[prov]
		u := agg.usage
		fmt.Fprintf(w, "  %-10s runs=%d calls=%d turns=%d fresh=%d cache_read=%d cost=$%.4f\n",
			prov, agg.runs, u.Calls, u.NumTurns, u.FreshTokens(), u.CacheReadInputTokens, u.CostUSD)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
