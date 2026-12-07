package preflight

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// ContextManifest is persisted as 01-context-manifest.json (0 tokens) to make every
// byte injected into 01-context.md traceable by source, hash, size, priority, and truncation.
type ContextManifest struct {
	SchemaVersion   int            `json:"schema_version"`
	RunID           string         `json:"run_id"`
	TotalBytes      int            `json:"total_bytes"`
	EstimatedTokens int            `json:"estimated_tokens"`
	Entries         []ContextEntry `json:"entries"`
}

// ContextEntry records provenance and size metadata for one compiled context block.
type ContextEntry struct {
	Source    string `json:"source"`
	Project   string `json:"project,omitempty"`
	Kind      string `json:"kind"` // prompt | skill | memory | key_file | git_status | tree | checks
	SHA256    string `json:"sha256"`
	Bytes     int    `json:"bytes"`
	Reason    string `json:"reason"`
	Priority  string `json:"priority"` // required | high | medium | low
	Truncated bool   `json:"truncated,omitempty"`
}

func (m *ContextManifest) add(source, project, kind, content, reason, priority string, truncated bool) {
	if m == nil {
		return
	}
	sum := sha256.Sum256([]byte(content))
	b := len(content)
	m.Entries = append(m.Entries, ContextEntry{
		Source:    source,
		Project:   project,
		Kind:      kind,
		SHA256:    hex.EncodeToString(sum[:8]),
		Bytes:     b,
		Reason:    reason,
		Priority:  priority,
		Truncated: truncated,
	})
}

func (m *ContextManifest) finalize(rendered string) {
	if m == nil {
		return
	}
	m.TotalBytes = len(rendered)
	// Rough char-to-token estimate (~4 bytes/token); never billed or presented as observed usage.
	m.EstimatedTokens = (m.TotalBytes + 3) / 4
}

// CompactContextForSpec strips bulky raw repository snapshots (Key Files and Lean Tree)
// from 01-context.md when 02-discovery.md already synthesized the codebase findings,
// preserving the demand, global/stack/project rules, .bitrail/ memory, and check commands.
func CompactContextForSpec(contextMD string) string {
	lines := strings.Split(contextMD, "\n")
	out := make([]string, 0, len(lines))
	skipping := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "### ") || strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "# ") {
			if trimmed == "### Key Files" || strings.HasPrefix(trimmed, "### Árvore Enxuta") {
				skipping = true
				out = append(out, trimmed+" _(omitido no Spec: já sintetizado em 02-discovery.md)_", "")
				continue
			}
			skipping = false
		}
		if !skipping {
			out = append(out, line)
		}
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
}
