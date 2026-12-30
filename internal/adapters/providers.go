package adapters

import (
	"strings"

	"bitrail/internal/core/router"
)

// ClaudeAdapter builds declarative invocations for Anthropic Claude Code (`claude`).
type ClaudeAdapter struct {
	profile map[string]string
}

func NewClaudeAdapter(profile map[string]string) *ClaudeAdapter {
	return &ClaudeAdapter{profile: profile}
}

func (a *ClaudeAdapter) Name() string                 { return "claude" }
func (a *ClaudeAdapter) Binary() string               { return "claude" }
func (a *ClaudeAdapter) CheckBinary() (string, error) { return lookPath(a.Binary()) }

func (a *ClaudeAdapter) BuildCommand(req LaunchRequest) (*ExecSpec, error) {
	model, effort := resolveTierModel(a.profile, req.TierHint, "sonnet", "opus")
	if req.Lane == router.LanePlan && !req.Headless && req.Role == router.RoleExecutor {
		if hybrid := strings.TrimSpace(a.profile["hybrid_plan_model"]); hybrid != "" {
			model = hybrid
		}
	}

	args := make([]string, 0, 16)
	if req.Headless {
		args = append(args, "-p")
	}

	var assignedSID string
	if req.ResumeSessionID != "" {
		args = append(args, "--resume", req.ResumeSessionID)
		assignedSID = req.ResumeSessionID
	} else if req.SessionID != "" && !req.Headless {
		args = append(args, "--session-id", req.SessionID)
		assignedSID = req.SessionID
	}

	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	// The plan lane chooses a model and has a separate BitRail approval
	// checkpoint. Only read-only requests require Claude's plan permission.
	if req.ReadOnly || req.Lane == router.LaneInspect {
		args = append(args, "--permission-mode", "plan")
	}
	for _, dir := range req.ExtraDirs {
		if strings.TrimSpace(dir) != "" {
			args = append(args, "--add-dir", dir)
		}
	}
	if strings.TrimSpace(req.Prompt) != "" {
		args = append(args, req.Prompt)
	}

	return &ExecSpec{
		Binary:          a.Binary(),
		Args:            args,
		WorkDir:         req.WorkDir,
		Model:           model,
		Effort:          effort,
		AssignedSession: assignedSID,
	}, nil
}

// AgyAdapter builds declarative invocations for Google Antigravity (`agy`).
type AgyAdapter struct {
	profile map[string]string
}

func NewAgyAdapter(profile map[string]string) *AgyAdapter {
	return &AgyAdapter{profile: profile}
}

func (a *AgyAdapter) Name() string                 { return "agy" }
func (a *AgyAdapter) Binary() string               { return "agy" }
func (a *AgyAdapter) CheckBinary() (string, error) { return lookPath(a.Binary()) }

func (a *AgyAdapter) BuildCommand(req LaunchRequest) (*ExecSpec, error) {
	model, effort := resolveTierModel(a.profile, req.TierHint, "gemini-4-carbon-medium", "gemini-4-neon-high")
	args := make([]string, 0, 16)

	if req.Headless {
		args = append(args, "--input-format", "text", "--output-format", "stream-json")
	}
	if req.ResumeSessionID != "" {
		args = append(args, "--conversation", req.ResumeSessionID)
	}
	if req.ReadOnly || req.Lane == router.LanePlan {
		args = append(args, "--mode", "plan")
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	for _, dir := range req.ExtraDirs {
		if strings.TrimSpace(dir) != "" {
			args = append(args, "--add-dir", dir)
		}
	}
	if strings.TrimSpace(req.Prompt) != "" {
		if req.Headless {
			args = append(args, "-p", req.Prompt)
		} else {
			args = append(args, "-i", req.Prompt)
		}
	}

	return &ExecSpec{
		Binary:          a.Binary(),
		Args:            args,
		WorkDir:         req.WorkDir,
		Model:           model,
		Effort:          effort,
		AssignedSession: req.ResumeSessionID,
	}, nil
}

// CodexAdapter builds declarative invocations for OpenAI Codex CLI (`codex`).
type CodexAdapter struct {
	profile map[string]string
}

func NewCodexAdapter(profile map[string]string) *CodexAdapter {
	return &CodexAdapter{profile: profile}
}

func (a *CodexAdapter) Name() string                 { return "codex" }
func (a *CodexAdapter) Binary() string               { return "codex" }
func (a *CodexAdapter) CheckBinary() (string, error) { return lookPath(a.Binary()) }

func (a *CodexAdapter) BuildCommand(req LaunchRequest) (*ExecSpec, error) {
	model, effort := resolveTierModel(a.profile, req.TierHint, "gpt-6.2-sol", "gpt-6.2-sol")
	args := make([]string, 0, 16)

	if req.ResumeSessionID != "" {
		args = append(args, "resume", req.ResumeSessionID)
		if req.WorkDir != "" {
			args = append(args, "-C", req.WorkDir)
		}
		for _, dir := range req.ExtraDirs {
			if strings.TrimSpace(dir) != "" {
				args = append(args, "--add-dir", dir)
			}
		}
		if strings.TrimSpace(req.Prompt) != "" {
			args = append(args, req.Prompt)
		}
		return &ExecSpec{
			Binary:          a.Binary(),
			Args:            args,
			WorkDir:         req.WorkDir,
			Model:           model,
			Effort:          effort,
			AssignedSession: req.ResumeSessionID,
		}, nil
	}

	if req.Headless {
		args = append(args, "exec")
	}
	if req.WorkDir != "" {
		args = append(args, "-C", req.WorkDir)
	}
	if req.ReadOnly {
		args = append(args, "--sandbox", "read-only")
	}
	if model != "" {
		args = append(args, "-m", model)
	}
	if effort != "" {
		args = append(args, "-c", `model_reasoning_effort="`+effort+`"`)
	}
	for _, dir := range req.ExtraDirs {
		if strings.TrimSpace(dir) != "" {
			args = append(args, "--add-dir", dir)
		}
	}
	if strings.TrimSpace(req.Prompt) != "" {
		args = append(args, req.Prompt)
	}

	return &ExecSpec{
		Binary:  a.Binary(),
		Args:    args,
		WorkDir: req.WorkDir,
		Model:   model,
		Effort:  effort,
	}, nil
}
