package repo

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// GlobalConfig is the shared user-level BitRail configuration compatible with v2.2 (~/.config/bitrail/config.json).
type GlobalConfig struct {
	SchemaVersion int                          `json:"schema_version"`
	DefaultAgent  string                       `json:"default_agent"`
	StayInTUI     bool                         `json:"stay_in_tui"`
	ScanRoots     []string                     `json:"scan_roots"`
	Projects      map[string]string            `json:"projects"`
	Agents        map[string]map[string]string `json:"agents"`
	MaxConcurrent int                          `json:"max_concurrent,omitempty"`
	WorktreeBase  string                       `json:"worktree_base,omitempty"`
	DetachKey     string                       `json:"detach_key,omitempty"`
}

// DefaultConfigDir resolves ~/.config/bitrail (honoring BITRAIL_CONFIG or XDG_CONFIG_HOME).
func DefaultConfigDir() string {
	if ov := strings.TrimSpace(os.Getenv("BITRAIL_CONFIG")); ov != "" {
		return filepath.Dir(ov)
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "bitrail")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "bitrail")
}

// GlobalConfigPath returns ~/.config/bitrail/config.json (shared seamlessly with v2.2 `br`).
func GlobalConfigPath() string {
	if ov := strings.TrimSpace(os.Getenv("BITRAIL_CONFIG")); ov != "" {
		return ov
	}
	return filepath.Join(DefaultConfigDir(), "config.json")
}

// LoadGlobalConfig reads ~/.config/bitrail/config.json with safe defaults.
func LoadGlobalConfig(path string) (*GlobalConfig, error) {
	if path == "" {
		path = GlobalConfigPath()
	}
	cfg := &GlobalConfig{
		SchemaVersion: 2,
		DefaultAgent:  "claude",
		StayInTUI:     true,
		Projects:      make(map[string]string),
		Agents: map[string]map[string]string{
			"claude": {
				"fast_model":        "sonnet",
				"fast_effort":       "medium",
				"strong_model":      "opus",
				"strong_effort":     "high",
				"hybrid_plan_model": "opusplan",
			},
			"agy": {
				"fast_model":           "gemini-4-carbon-medium",
				"fast_effort":          "medium",
				"strong_model":         "gemini-4-neon-high",
				"strong_effort":        "high",
				"subagent_strong_tier": "pro",
			},
			"codex": {
				"fast_model":    "gpt-6.2-sol",
				"fast_effort":   "medium",
				"strong_model":  "gpt-6.2-sol",
				"strong_effort": "high",
			},
		},
		MaxConcurrent: 4,
		DetachKey:     "ctrl+\\",
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("read global config %s: %w", path, err)
	}
	var disk GlobalConfig
	if err := json.Unmarshal(data, &disk); err != nil {
		return cfg, fmt.Errorf("parse global config %s: %w", path, err)
	}
	if disk.DefaultAgent != "" {
		cfg.DefaultAgent = disk.DefaultAgent
	}
	if len(disk.ScanRoots) > 0 {
		cfg.ScanRoots = disk.ScanRoots
	}
	for k, v := range disk.Projects {
		cfg.Projects[k] = v
	}
	for ag, prof := range disk.Agents {
		if cfg.Agents[ag] == nil {
			cfg.Agents[ag] = make(map[string]string)
		}
		for k, v := range prof {
			if strings.TrimSpace(v) != "" {
				cfg.Agents[ag][k] = strings.TrimSpace(v)
			}
		}
	}
	if disk.MaxConcurrent > 0 {
		cfg.MaxConcurrent = disk.MaxConcurrent
	}
	if strings.TrimSpace(disk.WorktreeBase) != "" {
		cfg.WorktreeBase = strings.TrimSpace(disk.WorktreeBase)
	}
	if strings.TrimSpace(disk.DetachKey) != "" {
		cfg.DetachKey = strings.TrimSpace(disk.DetachKey)
	}
	return cfg, nil
}

// ResolveProject resolves an @alias (case/hyphen-insensitive, unique prefix fallback) to (alias, absPath).
func (g *GlobalConfig) ResolveProject(token string) (string, string, bool) {
	raw := strings.TrimPrefix(strings.TrimSpace(token), "@")
	if raw == "" || g == nil {
		return "", "", false
	}
	if p, ok := g.Projects[raw]; ok {
		return raw, p, true
	}
	canon := canonicalKey(raw)
	for k, v := range g.Projects {
		if canonicalKey(k) == canon {
			return k, v, true
		}
	}
	var prefixMatches []string
	for k := range g.Projects {
		if strings.HasPrefix(canonicalKey(k), canon) {
			prefixMatches = append(prefixMatches, k)
		}
	}
	if len(prefixMatches) == 1 {
		k := prefixMatches[0]
		return k, g.Projects[k], true
	}
	return "", "", false
}

// SortedAliases returns registered project aliases in deterministic order.
func (g *GlobalConfig) SortedAliases() []string {
	if g == nil {
		return nil
	}
	out := make([]string, 0, len(g.Projects))
	for k := range g.Projects {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var mentionRe = regexp.MustCompile(`(?:^|\s)@([A-Za-z0-9][A-Za-z0-9_-]*)`)

// ParseProjectMentions extracts unique @project tokens from a prompt preserving order.
func ParseProjectMentions(prompt string) []string {
	matches := mentionRe.FindAllStringSubmatch(prompt, -1)
	seen := make(map[string]bool, len(matches))
	var out []string
	for _, m := range matches {
		alias := m[1]
		key := canonicalKey(alias)
		if !seen[key] {
			seen[key] = true
			out = append(out, alias)
		}
	}
	return out
}

func canonicalKey(s string) string {
	s = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "@"))
	return strings.ReplaceAll(s, "_", "-")
}
