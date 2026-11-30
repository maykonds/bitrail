package config

import "testing"

func TestEffectiveMaxConcurrentRuns(t *testing.T) {
	cases := []struct {
		g    GuardrailsConfig
		want int
	}{
		{GuardrailsConfig{UseGitWorktree: true}, DefaultMaxConcurrentRuns},
		{GuardrailsConfig{UseGitWorktree: true, MaxConcurrentRuns: 2}, 2},
		{GuardrailsConfig{UseGitWorktree: true, MaxConcurrentRuns: 99}, MaxConcurrentRunsCap},
		{GuardrailsConfig{UseGitWorktree: false, MaxConcurrentRuns: 5}, 1},
	}
	for _, c := range cases {
		if got := c.g.EffectiveMaxConcurrentRuns(); got != c.want {
			t.Errorf("%+v: got %d want %d", c.g, got, c.want)
		}
	}
}

func TestCloneIsDeep(t *testing.T) {
	pf := &ProjectsFile{SchemaVersion: 1, Projects: map[string]ProjectConfig{
		"a": {Path: "/a", Checks: map[string]string{"t": "go test"}, ScopeExempt: []string{"x"}},
	}}
	cp := pf.Clone()
	cp.Projects["a"].Checks["t"] = "changed"
	cp.Projects["b"] = ProjectConfig{Path: "/b"}
	if pf.Projects["a"].Checks["t"] != "go test" || len(pf.Projects) != 1 {
		t.Fatalf("clone shares maps with the original: %+v", pf.Projects)
	}

	cfg := &Config{ActiveAgent: "claude", Agents: map[string]AgentConfig{"claude": {}},
		Guardrails: GuardrailsConfig{PhaseTimeoutSeconds: map[string]int{"execute": 10}, MaxConcurrentRuns: 2}}
	cc := cfg.Clone()
	cc.Guardrails.PhaseTimeoutSeconds["execute"] = 99
	delete(cc.Agents, "claude")
	if cfg.Guardrails.PhaseTimeoutSeconds["execute"] != 10 || len(cfg.Agents) != 1 {
		t.Fatal("config clone shares maps with the original")
	}
	if cc.Guardrails.MaxConcurrentRuns != 2 || cc.ActiveAgent != "claude" {
		t.Fatalf("clone lost fields: %+v", cc)
	}
	var nilCfg *Config
	if nilCfg.Clone() != nil {
		t.Fatal("nil clone")
	}
}
