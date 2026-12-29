package repo

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestHealthCheckAndIdempotentBootstrap(t *testing.T) {
	dir := t.TempDir()
	// Simulate a Go repository
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module demo\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h1 := HealthCheck(dir)
	if h1.Healthy {
		t.Fatalf("expected unhealthy fresh repo, got %+v", h1)
	}

	res, err := Bootstrap(context.Background(), dir, BootstrapOptions{})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if len(res.Created) != 3 {
		t.Fatalf("expected 3 created files, got %v", res.Created)
	}
	if len(res.Config.Project.Stack) == 0 || res.Config.Project.Stack[0] != "go" {
		t.Fatalf("expected go stack detected, got %+v", res.Config.Project.Stack)
	}
	if len(res.Config.Gates.Commands) != 2 {
		t.Fatalf("expected vet + test gates, got %+v", res.Config.Gates.Commands)
	}

	h2 := HealthCheck(dir)
	if !h2.Healthy {
		t.Fatalf("expected healthy repo after bootstrap, issues=%v", h2.Issues)
	}

	// Idempotency check: second bootstrap must keep all files untouched.
	res2, err := Bootstrap(context.Background(), dir, BootstrapOptions{})
	if err != nil {
		t.Fatalf("second Bootstrap: %v", err)
	}
	if len(res2.Created) != 0 || len(res2.Kept) != 3 {
		t.Fatalf("expected idempotent keep, created=%v kept=%v", res2.Created, res2.Kept)
	}
}

func TestLegacyV1ProjectYAMLFallback(t *testing.T) {
	dir := t.TempDir()
	bitrailDir := filepath.Join(dir, ".bitrail")
	if err := os.MkdirAll(bitrailDir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyYAML := `schema_version: 1
display_name: legacy-erp
stack: php
maturity: legacy
high_risk_globs:
  - "internal/payments/**"
checks:
  lint: "php -l index.php"
`
	if err := os.WriteFile(filepath.Join(bitrailDir, "project.yaml"), []byte(legacyYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, fromLegacy, err := LoadRepoConfig(dir)
	if err != nil {
		t.Fatalf("LoadRepoConfig: %v", err)
	}
	if !fromLegacy || cfg == nil {
		t.Fatalf("expected legacy fallback, fromLegacy=%v cfg=%v", fromLegacy, cfg)
	}
	if !cfg.Project.Legacy || len(cfg.Project.CriticalPaths) != 1 || len(cfg.Gates.Commands) != 1 {
		t.Fatalf("unexpected migrated config: %+v", cfg)
	}
}
