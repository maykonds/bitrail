package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// UsageLedgerFilename is the per-run JSONL telemetry ledger (1 line per CLI invocation).
const UsageLedgerFilename = "usage-ledger.jsonl"

// LedgerModelUsage mirrors per-model usage breakdowns reported by a CLI (e.g. Claude modelUsage).
type LedgerModelUsage struct {
	InputTokens              int64   `json:"input_tokens,omitempty"`
	OutputTokens             int64   `json:"output_tokens,omitempty"`
	CacheReadInputTokens     int64   `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int64   `json:"cache_creation_input_tokens,omitempty"`
	CostUSD                  float64 `json:"cost_usd,omitempty"`
}

// LedgerEntry records normalized, provider-aware telemetry for a single agent CLI invocation.
type LedgerEntry struct {
	Timestamp       time.Time                   `json:"timestamp"`
	InvocationID    string                      `json:"invocation_id"`
	RunID           string                      `json:"run_id"`
	Phase           string                      `json:"phase"`
	Project         string                      `json:"project,omitempty"`
	Provider        string                      `json:"provider"`
	Model           string                      `json:"model,omitempty"`
	Effort          string                      `json:"effort,omitempty"`
	Profile         string                      `json:"profile,omitempty"`
	PromptBytes     int                         `json:"prompt_bytes,omitempty"`
	DurationMs      int64                       `json:"duration_ms,omitempty"`
	ExitCode        int                         `json:"exit_code"`
	TimedOut        bool                        `json:"timed_out,omitempty"`
	Cancelled       bool                        `json:"cancelled,omitempty"`
	TelemetryStatus string                      `json:"telemetry_status,omitempty"`
	Usage           PhaseUsage                  `json:"usage"`
	RepairUsage     *PhaseUsage                 `json:"repair_usage,omitempty"`
	ToolCalls       map[string]int              `json:"tool_calls,omitempty"`
	ModelUsage      map[string]LedgerModelUsage `json:"model_usage,omitempty"`
}

// AppendLedger atomically appends one LedgerEntry line to ~/.bitrail/runs/<run_id>/usage-ledger.jsonl.
func (s *Store) AppendLedger(runID string, entry LedgerEntry) error {
	p, err := s.artifactPath(runID, UsageLedgerFilename)
	if err != nil {
		return err
	}
	if entry.Timestamp.IsZero() {
		entry.Timestamp = s.now().UTC()
	}
	if entry.RunID == "" {
		entry.RunID = runID
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("marshal ledger entry: %w", err)
	}
	line = append(line, '\n')

	prev, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read ledger %s: %w", p, err)
	}
	var buf bytes.Buffer
	buf.Grow(len(prev) + len(line) + 1)
	buf.Write(prev)
	if len(prev) > 0 && prev[len(prev)-1] != '\n' {
		buf.WriteByte('\n')
	}
	buf.Write(line)
	return WriteFileAtomic(p, buf.Bytes(), 0o644)
}

// ReadLedger loads all LedgerEntry records from ~/.bitrail/runs/<run_id>/usage-ledger.jsonl.
// Returns (nil, nil) when the ledger does not exist yet (e.g. runs created before M13).
func (s *Store) ReadLedger(runID string) ([]LedgerEntry, error) {
	p, err := s.artifactPath(runID, UsageLedgerFilename)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read ledger %s: %w", p, err)
	}
	var out []LedgerEntry
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var e LedgerEntry
		if err := json.Unmarshal([]byte(trimmed), &e); err != nil {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}
