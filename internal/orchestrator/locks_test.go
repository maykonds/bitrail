package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bitrail/internal/agents"
	"bitrail/internal/contracts"
)

func TestKeyedLocks(t *testing.T) {
	l := NewKeyedLocks()
	unlockA, err := l.Lock(context.Background(), "repo:/a")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.TryLock("repo:/a"); ok {
		t.Fatal("same key must be exclusive")
	}
	unlockB, ok := l.TryLock("repo:/b")
	if !ok {
		t.Fatal("different keys must not block each other")
	}
	unlockB()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := l.Lock(ctx, "repo:/a"); err == nil {
		t.Fatal("Lock must honor ctx while the key is held")
	}
	unlockA()
	if u, ok := l.TryLock("repo:/a"); !ok {
		t.Fatal("key not released")
	} else {
		u()
	}
}

func TestRunSequence(t *testing.T) {
	if got := runSequence("2026-11-30_02-combos"); got != "02" {
		t.Fatalf("got %q", got)
	}
	if got := runSequence("weird"); got != "weird" {
		t.Fatalf("got %q", got)
	}
}

// overlapCheckRunner records the max number of concurrent checks per project name (the
// last path element of the workDir), whatever worktree they run in.
type overlapCheckRunner struct {
	mu      sync.Mutex
	running map[string]int
	max     map[string]int
	total   atomic.Int32
	peak    atomic.Int32
}

func (o *overlapCheckRunner) RunCheck(_ context.Context, workDir, command string) CheckResult {
	proj := filepath.Base(workDir)
	o.mu.Lock()
	o.running[proj]++
	if o.running[proj] > o.max[proj] {
		o.max[proj] = o.running[proj]
	}
	o.mu.Unlock()
	if n := o.total.Add(1); n > o.peak.Load() {
		o.peak.Store(n)
	}
	time.Sleep(40 * time.Millisecond)
	o.total.Add(-1)
	o.mu.Lock()
	o.running[proj]--
	o.mu.Unlock()
	return CheckResult{OutputTail: command}
}

// TestGate1SerializesSameProjectAcrossRuns: two concurrent runs (separate sessions and
// worktrees) never run checks of the same project at the same time, while different
// projects still run in parallel.
func TestGate1SerializesSameProjectAcrossRuns(t *testing.T) {
	checks := &overlapCheckRunner{running: map[string]int{}, max: map[string]int{}}
	runner := &fakeRunner{handler: func(int, agents.Request) (string, error) { return "", nil }}
	locks := NewKeyedLocks()

	newSession := func(ids ...string) (*RunSession, map[string]string) {
		eng, _, _ := setupMultiRepoEnv(t, runner, checks, ids...)
		eng.deps.Locks = locks
		wd := map[string]string{}
		for _, id := range ids {
			// Distinct worktree dir per run, same project name (base of the path).
			dir := filepath.Join(t.TempDir(), id)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			wd[id] = dir
		}
		return &RunSession{engine: eng, ctx: context.Background(), events: make(chan Event, 64)}, wd
	}
	s1, wd1 := newSession("alpha")
	s2, wd2 := newSession("alpha")
	s3, wd3 := newSession("beta")
	specA := multiRepoSpec("r", "alpha")
	specA.ChangePlan[0].VerificationCommands = []string{"c1", "c2"}
	specB := multiRepoSpec("r", "beta")
	specB.ChangePlan[0].VerificationCommands = []string{"c1", "c2"}

	var wg sync.WaitGroup
	for _, job := range []struct {
		s    *RunSession
		spec *contracts.Spec
		ids  []string
		wd   map[string]string
	}{{s1, &specA, []string{"alpha"}, wd1}, {s2, &specA, []string{"alpha"}, wd2}, {s3, &specB, []string{"beta"}, wd3}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := job.s
			s.engine.deps.Config.Guardrails.EnforceDiffScopeGuard = false
			go func() { // drain wait logs
				for range s.events {
				}
			}()
			if _, err := s.runGate1(1, job.spec, job.ids, job.wd, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if checks.max["alpha"] != 1 {
		t.Fatalf("checks of @alpha overlapped across runs (max concurrency %d)", checks.max["alpha"])
	}
	if checks.peak.Load() < 2 {
		t.Fatal("checks of different projects (@alpha, @beta) must still run in parallel")
	}
}

func TestJoinProjectsTracksOtherRuns(t *testing.T) {
	l := NewKeyedLocks()
	leaveA := l.JoinProjects("run-a", []string{"pos", "api"})
	if n := l.OtherRunsOn("pos", "run-a"); n != 0 {
		t.Fatalf("own run counted: %d", n)
	}
	leaveB := l.JoinProjects("run-b", []string{"pos"})
	if l.OtherRunsOn("pos", "run-a") != 1 || l.OtherRunsOn("api", "run-b") != 1 || l.OtherRunsOn("api", "run-a") != 0 {
		t.Fatal("wrong concurrent run counts")
	}
	leaveB()
	leaveA()
	if l.OtherRunsOn("pos", "x") != 0 || len(l.projectRuns) != 0 {
		t.Fatalf("leave did not unregister: %v", l.projectRuns)
	}
}
