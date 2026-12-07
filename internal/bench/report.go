package bench

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"bitrail/internal/contracts"
	"bitrail/internal/store"
)

// ProviderMetrics aggregates passive empirical metrics for one provider across real runs.
// Providers are never mixed into a single token/cost average.
type ProviderMetrics struct {
	Provider                  string  `json:"provider"`
	TotalRuns                 int     `json:"total_runs"`
	AcceptedRuns              int     `json:"accepted_runs"`
	FirstPassRuns             int     `json:"first_pass_runs"`
	FixPassRuns               int     `json:"fix_pass_runs"`
	TotalCalls                int     `json:"total_calls"`
	RepairCalls               int     `json:"repair_calls"`
	HumanResumes              int     `json:"human_resumes"`
	TotalFreshTokens          int64   `json:"total_fresh_tokens"`
	TotalCacheReadTokens      int64   `json:"total_cache_read_tokens"`
	TotalCostUSD              float64 `json:"total_cost_usd"`
	TotalAcceptedDurationSecs float64 `json:"total_accepted_duration_secs"`

	FirstPassSuccessRate      float64 `json:"first_pass_success_rate"`
	FixPassRate               float64 `json:"fix_pass_rate"`
	InvalidContractRate       float64 `json:"invalid_contract_rate"`
	HumanResumesPerRun        float64 `json:"human_resumes_per_run"`
	FreshTokensPerAcceptedRun float64 `json:"fresh_tokens_per_accepted_run"`
	AvgAcceptedDurationSecs   float64 `json:"avg_accepted_duration_secs"`
	// DeliveredRuns are accepted runs with a 09-delivery.json; EscapedRuns are those that
	// later needed a follow-up with at least one `bug` item (M23). EscapeRate = Escaped/Delivered.
	DeliveredRuns int     `json:"delivered_runs"`
	EscapedRuns   int     `json:"escaped_runs"`
	EscapeRate    float64 `json:"escape_rate"`
}

// Report is the offline passive benchmark output over ~/.bitrail/runs/ (0 tokens).
type Report struct {
	TotalRuns  int               `json:"total_runs"`
	ByProvider []ProviderMetrics `json:"by_provider"`
}

// BuildPassiveReport analyzes all persisted runs in st without invoking any LLM (0 tokens).
func BuildPassiveReport(st *store.Store) (*Report, error) {
	runs, err := st.ListRuns()
	if err != nil {
		return nil, err
	}
	agg := make(map[string]*ProviderMetrics)
	get := func(prov string) *ProviderMetrics {
		if strings.TrimSpace(prov) == "" {
			prov = "unknown"
		}
		m, ok := agg[prov]
		if !ok {
			m = &ProviderMetrics{Provider: prov}
			agg[prov] = m
		}
		return m
	}

	escaped := escapedParents(st, runs)
	for _, r := range runs {
		resumes := countResumes(st, r.RunID)
		delivered := deliveredCode(st, r)
		hasEscape := escaped[r.RunID]
		accepted := isAcceptedRun(st, r)
		usedFixPass := hasFixPass(st, r.RunID)
		firstPass := accepted && !usedFixPass && resumes == 0
		durSecs := r.UpdatedAt.Sub(r.CreatedAt).Seconds()
		if durSecs < 0 {
			durSecs = 0
		}

		ledger, _ := st.ReadLedger(r.RunID)
		if len(ledger) > 0 {
			// Attribute run-level outcome to each provider that participated, and token/call
			// metrics strictly to the provider that generated each invocation.
			seenProv := make(map[string]bool)
			for _, e := range ledger {
				m := get(e.Provider)
				if !seenProv[m.Provider] {
					seenProv[m.Provider] = true
					m.TotalRuns++
					m.HumanResumes += resumes
					if accepted {
						m.AcceptedRuns++
						m.TotalAcceptedDurationSecs += durSecs
					}
					if firstPass {
						m.FirstPassRuns++
					}
					if usedFixPass {
						m.FixPassRuns++
					}
					if delivered {
						m.DeliveredRuns++
						if hasEscape {
							m.EscapedRuns++
						}
					}
				}
				m.TotalCalls += e.Usage.Calls
				m.TotalFreshTokens += e.Usage.FreshTokens()
				m.TotalCacheReadTokens += e.Usage.CacheReadInputTokens
				m.TotalCostUSD += e.Usage.CostUSD
				if e.RepairUsage != nil {
					m.TotalCalls += e.RepairUsage.Calls
					m.RepairCalls += e.RepairUsage.Calls
					m.TotalFreshTokens += e.RepairUsage.FreshTokens()
					m.TotalCacheReadTokens += e.RepairUsage.CacheReadInputTokens
					m.TotalCostUSD += e.RepairUsage.CostUSD
				}
			}
			continue
		}

		// Legacy run without usage-ledger.jsonl.
		m := get(r.Agent)
		m.TotalRuns++
		m.HumanResumes += resumes
		if accepted {
			m.AcceptedRuns++
			m.TotalAcceptedDurationSecs += durSecs
		}
		if firstPass {
			m.FirstPassRuns++
		}
		if usedFixPass {
			m.FixPassRuns++
		}
		if delivered {
			m.DeliveredRuns++
			if hasEscape {
				m.EscapedRuns++
			}
		}
		tot := r.TotalUsage()
		m.TotalCalls += tot.Calls
		m.TotalFreshTokens += tot.FreshTokens()
		m.TotalCacheReadTokens += tot.CacheReadInputTokens
		m.TotalCostUSD += tot.CostUSD
		if rep, ok := r.Usage["repair"]; ok {
			m.RepairCalls += rep.Calls
		}
	}

	keys := make([]string, 0, len(agg))
	for k := range agg {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := &Report{
		TotalRuns:  len(runs),
		ByProvider: make([]ProviderMetrics, 0, len(keys)),
	}
	for _, k := range keys {
		m := agg[k]
		if m.TotalRuns > 0 {
			m.FirstPassSuccessRate = float64(m.FirstPassRuns) / float64(m.TotalRuns)
			m.FixPassRate = float64(m.FixPassRuns) / float64(m.TotalRuns)
			m.HumanResumesPerRun = float64(m.HumanResumes) / float64(m.TotalRuns)
		}
		if m.DeliveredRuns > 0 {
			m.EscapeRate = float64(m.EscapedRuns) / float64(m.DeliveredRuns)
		}
		if m.TotalCalls > 0 {
			m.InvalidContractRate = float64(m.RepairCalls) / float64(m.TotalCalls)
		}
		if m.AcceptedRuns > 0 {
			m.FreshTokensPerAcceptedRun = float64(m.TotalFreshTokens) / float64(m.AcceptedRuns)
			m.AvgAcceptedDurationSecs = m.TotalAcceptedDurationSecs / float64(m.AcceptedRuns)
		}
		out.ByProvider = append(out.ByProvider, *m)
	}
	return out, nil
}

// FormatMarkdown renders Report as a compact terminal/Markdown table.
func FormatMarkdown(rep *Report) string {
	if rep == nil || len(rep.ByProvider) == 0 {
		return "No runs available for benchmark report.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# BitRail Passive Benchmark Report (%d run(s), 0 tokens)\n\n", rep.TotalRuns)
	b.WriteString("| Provider | Runs (Acc) | First-Pass | Fix-Pass | Escape | Invalid JSON | Resumes/Run | Fresh Tok/Acc | Cache Read | Cost USD |\n")
	b.WriteString("| :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |\n")
	for _, m := range rep.ByProvider {
		fmt.Fprintf(&b, "| %s | %d (%d) | %.0f%% | %.0f%% | %.0f%% (%d/%d) | %.1f%% | %.2f | %.0f | %d | $%.4f |\n",
			m.Provider, m.TotalRuns, m.AcceptedRuns,
			m.FirstPassSuccessRate*100, m.FixPassRate*100, m.EscapeRate*100, m.EscapedRuns, m.DeliveredRuns, m.InvalidContractRate*100,
			m.HumanResumesPerRun, m.FreshTokensPerAcceptedRun, m.TotalCacheReadTokens, m.TotalCostUSD)
	}
	return b.String()
}

// deliveredCode reports whether an accepted run actually delivered code (09-delivery.json present).
func deliveredCode(st *store.Store, meta store.RunMeta) bool {
	if !isAcceptedRun(st, meta) {
		return false
	}
	_, err := st.ReadArtifact(meta.RunID, "09-delivery.json")
	return err == nil
}

// escapedParents maps run ids whose delivery needed a follow-up with at least one `bug`
// item (05-delta-spec.json). The defect is attributed to the run that delivered it.
func escapedParents(st *store.Store, runs []store.RunMeta) map[string]bool {
	out := make(map[string]bool)
	for _, r := range runs {
		if !r.IsFollowup() || r.ParentRunID == "" {
			continue
		}
		raw, err := st.ReadArtifact(r.RunID, "05-delta-spec.json")
		if err != nil {
			continue
		}
		var d contracts.DeltaSpec
		if json.Unmarshal(raw, &d) != nil {
			continue
		}
		for _, it := range d.Items {
			if it.Kind == contracts.DeltaKindBug {
				out[r.ParentRunID] = true
				break
			}
		}
	}
	return out
}

func countResumes(st *store.Store, runID string) int {
	raw, err := st.ReadArtifact(runID, "run.log")
	if err != nil {
		return 0
	}
	return strings.Count(string(raw), "=== RESUMING RUN")
}

func isAcceptedRun(st *store.Store, meta store.RunMeta) bool {
	if meta.State != store.StateDone {
		return false
	}
	raw, err := st.ReadArtifact(meta.RunID, "09-delivery.json")
	if err != nil {
		return true // e.g. INSPECT profile reaches DONE without 09-delivery.json
	}
	var del contracts.DeliveryReport
	if json.Unmarshal(raw, &del) == nil && del.Strategy == "discard" {
		return false
	}
	return true
}

func hasFixPass(st *store.Store, runID string) bool {
	if raw, err := st.ReadArtifact(runID, "06-gate1.json"); err == nil {
		var g contracts.Gate1Report
		if json.Unmarshal(raw, &g) == nil && g.Pass > 1 {
			return true
		}
	}
	if raw, err := st.ReadArtifact(runID, "07-review.json"); err == nil {
		var r contracts.ReviewReport
		if json.Unmarshal(raw, &r) == nil && r.Pass > 1 {
			return true
		}
	}
	return false
}
