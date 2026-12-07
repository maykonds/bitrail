package orchestrator

import (
	"context"
	"math/rand"
	"runtime"
	"sync"
	"testing"
	"time"

	"bitrail/internal/agents"
)

func gate1Session(t *testing.T, checks CheckRunner, ids ...string) (*RunSession, map[string]string) {
	t.Helper()
	runner := &fakeRunner{handler: func(int, agents.Request) (string, error) { return "", nil }}
	eng, _, _ := setupMultiRepoEnv(t, runner, checks, ids...)
	workDirs := map[string]string{}
	for _, id := range ids {
		pc := eng.deps.ProjectsFile.Projects[id]
		workDirs[id] = pc.Path
	}
	return &RunSession{engine: eng, ctx: context.Background(), events: make(chan Event, 64)}, workDirs
}

func TestGate1RunsProjectsInParallel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sleep")
	}
	s, workDirs := gate1Session(t, ShellCheckRunner{}, "alpha", "beta")
	spec := multiRepoSpec("r", "alpha", "beta")
	for i := range spec.ChangePlan {
		spec.ChangePlan[i].VerificationCommands = []string{"sleep 1"}
	}
	start := time.Now()
	report, err := s.runGate1(1, &spec, []string{"alpha", "beta"}, workDirs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d >= 1800*time.Millisecond {
		t.Fatalf("2 projects with `sleep 1` took %s; checks of different projects must run in parallel", d)
	}
	if !report.Passed || len(report.ProjectChecks) != 2 {
		t.Fatalf("unexpected report %+v", report)
	}
}

// jitterCheckRunner finishes checks in random order and tracks per-project overlap.
type jitterCheckRunner struct {
	mu      sync.Mutex
	running map[string]int
	overlap bool
}

func (j *jitterCheckRunner) RunCheck(_ context.Context, workDir, command string) CheckResult {
	j.mu.Lock()
	j.running[workDir]++
	if j.running[workDir] > 1 {
		j.overlap = true
	}
	j.mu.Unlock()
	time.Sleep(time.Duration(rand.Intn(5)) * time.Millisecond)
	j.mu.Lock()
	j.running[workDir]--
	j.mu.Unlock()
	return CheckResult{ExitCode: len(command) % 2, OutputTail: command}
}

func TestGate1ReportOrderIsDeterministic(t *testing.T) {
	ids := []string{"alpha", "beta", "gamma"}
	checks := &jitterCheckRunner{running: map[string]int{}}
	s, workDirs := gate1Session(t, checks, ids...)
	spec := multiRepoSpec("r", ids...)
	for i := range spec.ChangePlan {
		id := spec.ChangePlan[i].Project
		spec.ChangePlan[i].VerificationCommands = []string{id + "-1", id + "-22", id + "-333"}
	}
	var want []string
	for _, id := range []string{"gamma", "alpha", "beta"} { // execution order differs from map/alpha order
		want = append(want, id+"-1", id+"-22", id+"-333")
	}
	for run := 0; run < 20; run++ {
		report, err := s.runGate1(1, &spec, []string{"gamma", "alpha", "beta"}, workDirs, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(report.ProjectChecks) != len(want) {
			t.Fatalf("run %d: %d checks", run, len(report.ProjectChecks))
		}
		for i, c := range report.ProjectChecks {
			if c.Command != want[i] {
				t.Fatalf("run %d: check %d is %q, want %q (order must follow execOrder + command order)", run, i, c.Command, want[i])
			}
		}
	}
	if checks.overlap {
		t.Fatal("checks of the same project must run sequentially")
	}
}

func TestGate1CancellationStopsAllProjects(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sleep")
	}
	s, workDirs := gate1Session(t, ShellCheckRunner{}, "alpha", "beta")
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	spec := multiRepoSpec("r", "alpha", "beta")
	for i := range spec.ChangePlan {
		spec.ChangePlan[i].VerificationCommands = []string{"sleep 30", "sleep 30"}
	}
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	report, err := s.runGate1(1, &spec, []string{"alpha", "beta"}, workDirs, nil)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("cancellation did not propagate to every project (took %s)", d)
	}
	if err == nil && report.Passed {
		t.Fatal("cancelled checks must not pass")
	}
}
