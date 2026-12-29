package adapters

import (
	"fmt"
	"os/exec"
	"strings"

	"bitrail/internal/core/repo"
	"bitrail/internal/core/router"
)

// ExecSpec is the declarative process invocation built by an AgentAdapter (no hardcoded flags in Core).
type ExecSpec struct {
	Binary          string   `json:"binary"`
	Args            []string `json:"args"`
	WorkDir         string   `json:"work_dir"`
	Model           string   `json:"model"`
	Effort          string   `json:"effort"`
	AssignedSession string   `json:"assigned_session,omitempty"`
}

// LaunchRequest configures an interactive PTY or isolated CLI session for a specific role.
type LaunchRequest struct {
	Role            router.LogicalRole
	TierHint        string // "fast" | "balanced" | "strong" or explicit model name
	Lane            router.Lane
	WorkDir         string
	ExtraDirs       []string
	Prompt          string
	ReadOnly        bool
	SessionID       string // pre-assigned UUID (for CLIs like claude --session-id)
	ResumeSessionID string // existing native CLI session_id for Resume / Gate retry (RF-05)
	Headless        bool   // true for isolated 1-shot helpers (blind critic / librarian / triage)
}

// AgentAdapter abstracts provider-specific CLI command generation for claude, agy, and codex.
type AgentAdapter interface {
	Name() string
	Binary() string
	CheckBinary() (string, error)
	BuildCommand(req LaunchRequest) (*ExecSpec, error)
}

// Registry resolves AgentAdapters from GlobalConfig profiles.
type Registry struct {
	adapters map[string]AgentAdapter
}

// NewRegistry builds the declarative adapter set from GlobalConfig.
func NewRegistry(cfg *repo.GlobalConfig) *Registry {
	reg := &Registry{adapters: make(map[string]AgentAdapter)}
	profiles := map[string]map[string]string{}
	if cfg != nil && cfg.Agents != nil {
		profiles = cfg.Agents
	}
	reg.adapters["claude"] = NewClaudeAdapter(profiles["claude"])
	reg.adapters["agy"] = NewAgyAdapter(profiles["agy"])
	reg.adapters["codex"] = NewCodexAdapter(profiles["codex"])
	return reg
}

// Register adds or overrides an AgentAdapter in the registry (useful for plugins/tests).
func (r *Registry) Register(a AgentAdapter) {
	if a == nil {
		return
	}
	r.adapters[strings.ToLower(strings.TrimSpace(a.Name()))] = a
}

// Get returns the AgentAdapter for name (case-insensitive).
func (r *Registry) Get(name string) (AgentAdapter, error) {
	k := strings.ToLower(strings.TrimSpace(name))
	if a, ok := r.adapters[k]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("unsupported agent adapter %q (supported: claude, agy, codex)", name)
}

// resolveTierModel maps logical tier hints ("fast", "balanced", "strong") or explicit model names
// to concrete (model, effort) from the agent profile.
func resolveTierModel(prof map[string]string, tierHint string, defaultFast, defaultStrong string) (model, effort string) {
	fastM := firstStr(prof["fast_model"], defaultFast)
	fastE := firstStr(prof["fast_effort"], "medium")
	strongM := firstStr(prof["strong_model"], defaultStrong)
	strongE := firstStr(prof["strong_effort"], "high")

	switch strings.ToLower(strings.TrimSpace(tierHint)) {
	case "", "fast", "balanced":
		return fastM, fastE
	case "strong":
		return strongM, strongE
	default:
		// Explicit model override specified in .bitrail/config.yaml routing.models
		return strings.TrimSpace(tierHint), fastE
	}
}

func lookPath(bin string) (string, error) {
	p, err := exec.LookPath(bin)
	if err != nil {
		return "", fmt.Errorf("CLI %q not found in PATH: %w", bin, err)
	}
	return p, nil
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
