package adapters

import (
	"slices"
	"testing"

	"bitrail/internal/core/repo"
	"bitrail/internal/core/router"
)

func TestAdaptersBuildInteractiveAndResumeCommands(t *testing.T) {
	cfg, _ := repo.LoadGlobalConfig("/nonexistent-defaults")
	reg := NewRegistry(cfg)

	t.Run("claude interactive plan + session-id + resume", func(t *testing.T) {
		cl, err := reg.Get("claude")
		if err != nil {
			t.Fatal(err)
		}
		spec, err := cl.BuildCommand(LaunchRequest{
			Role:      router.RoleExecutor,
			Lane:      router.LanePlan,
			TierHint:  "balanced",
			WorkDir:   "/wt/1",
			ExtraDirs: []string{"/repo2"},
			SessionID: "sid-123",
			Prompt:    "build it",
		})
		if err != nil {
			t.Fatal(err)
		}
		if spec.Model != "opusplan" || !slices.Contains(spec.Args, "--session-id") || !slices.Contains(spec.Args, "--add-dir") {
			t.Fatalf("unexpected claude spec: %+v", spec)
		}

		if slices.Contains(spec.Args, "--permission-mode") {
			t.Fatal("writing plan forced into read-only mode")
		}
		inspect, err := cl.BuildCommand(LaunchRequest{Lane: router.LaneInspect, ResumeSessionID: "inspect"})
		if err != nil || !slices.Contains(inspect.Args, "plan") {
			t.Fatal("inspect resume lost plan permissions")
		}
		resSpec, err := cl.BuildCommand(LaunchRequest{
			Lane:            router.LanePlan,
			Role:            router.RoleExecutor,
			ResumeSessionID: "sid-123",
			Prompt:          "Gate test failed: fix error",
			Headless:        true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(resSpec.Args, "--permission-mode") || !slices.Contains(resSpec.Args, "-p") || !slices.Contains(resSpec.Args, "--resume") {
			t.Fatalf("expected headless resume args, got %+v", resSpec.Args)
		}
	})

	t.Run("agy resume conversation", func(t *testing.T) {
		ag, err := reg.Get("agy")
		if err != nil {
			t.Fatal(err)
		}
		spec, err := ag.BuildCommand(LaunchRequest{
			Role:            router.RoleCritic,
			TierHint:        "strong",
			ResumeSessionID: "conv-99",
			ReadOnly:        true,
			Prompt:          "review diff",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(spec.Args, "--conversation") || !slices.Contains(spec.Args, "--mode") {
			t.Fatalf("unexpected agy spec: %+v", spec)
		}
	})

	t.Run("codex resume", func(t *testing.T) {
		cx, err := reg.Get("codex")
		if err != nil {
			t.Fatal(err)
		}
		spec, err := cx.BuildCommand(LaunchRequest{
			Role:            router.RoleExecutor,
			WorkDir:         "/wt/2",
			ResumeSessionID: "roll-77",
			Prompt:          "fix lint",
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(spec.Args) < 2 || spec.Args[0] != "resume" || spec.Args[1] != "roll-77" {
			t.Fatalf("unexpected codex resume spec: %+v", spec)
		}
	})
}
