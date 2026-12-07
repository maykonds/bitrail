package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"bitrail/internal/agents"
)

func TestReviewDiffCachedUntilNextExecutePass(t *testing.T) {
	runner := &fakeRunner{handler: func(int, agents.Request) (string, error) { return "", nil }}
	eng, _, _, repo := setupTestEnv(t, runner, &fakeCheckRunner{})
	s := &RunSession{engine: eng, ctx: context.Background()}
	rs := &runState{execOrder: []string{"demo"}, workDirs: map[string]string{"demo": repo}}

	write := func(body string) {
		if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("package app\n\nfunc Hello() string { return \"critic\" }\n")
	critic, err := s.reviewDiff(rs)
	if err != nil {
		t.Fatal(err)
	}
	write("package app\n\nfunc Hello() string { return \"changed-after\" }\n")
	consolidate, _ := s.reviewDiff(rs)
	if consolidate != critic {
		t.Fatal("Consolidate must reuse the Critic diff when no execute pass ran in between")
	}

	rs.diffCached = false // what executePass does before touching worktrees
	fresh, _ := s.reviewDiff(rs)
	if fresh == critic {
		t.Fatal("cache must be invalidated by an execute pass")
	}
}
