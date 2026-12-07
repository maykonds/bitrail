package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
)

// KeyedLocks serializes work on shared resources across concurrent runs of one process
// (M10): git mutations of an original repository ("repo:<abs dir>") and the Gate 1 checks
// of a project ("checks:<project>"), whose commands may use fixed external resources such
// as docker container names. Different keys never block each other.
type KeyedLocks struct {
	mu    sync.Mutex
	locks map[string]chan struct{}
	// projectRuns tracks which runs are executing on each project (project -> run IDs).
	projectRuns map[string]map[string]bool
}

// NewKeyedLocks returns an empty lock table (one per process, shared by every Engine).
func NewKeyedLocks() *KeyedLocks {
	return &KeyedLocks{locks: make(map[string]chan struct{}), projectRuns: make(map[string]map[string]bool)}
}

// JoinProjects registers runID as executing on projects; the returned func unregisters it.
func (k *KeyedLocks) JoinProjects(runID string, projects []string) (leave func()) {
	k.mu.Lock()
	for _, p := range projects {
		if k.projectRuns[p] == nil {
			k.projectRuns[p] = make(map[string]bool)
		}
		k.projectRuns[p][runID] = true
	}
	k.mu.Unlock()
	return func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		for _, p := range projects {
			delete(k.projectRuns[p], runID)
			if len(k.projectRuns[p]) == 0 {
				delete(k.projectRuns, p)
			}
		}
	}
}

// OtherRunsOn counts the runs other than runID executing on project.
func (k *KeyedLocks) OtherRunsOn(project, runID string) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	n := len(k.projectRuns[project])
	if k.projectRuns[project][runID] {
		n--
	}
	return n
}

// concurrentRunsNote warns the Executor that another run works on the same project in a
// different worktree: Gate 1 serializes its checks, but the Executor's own verification
// commands are not covered by the lock.
const concurrentRunsNote = "\n\n---\n\n# CONCURRENT RUNS\nAnother BitRail run is executing on this project in a different worktree right now. Do NOT run verification commands that use fixed shared resources (docker / docker compose containers, fixed ports, shared test databases): Gate 1 runs them serialized after you finish. Prefer static analysis and unit tests that need no external services.\n"

// defaultLocks is used when Dependencies.Locks is nil (tests, headless): engines of the
// same process still share it.
var defaultLocks = NewKeyedLocks()

func (k *KeyedLocks) slot(key string) chan struct{} {
	k.mu.Lock()
	defer k.mu.Unlock()
	ch, ok := k.locks[key]
	if !ok {
		ch = make(chan struct{}, 1)
		k.locks[key] = ch
	}
	return ch
}

// TryLock acquires key without waiting; ok=false when another run holds it.
func (k *KeyedLocks) TryLock(key string) (unlock func(), ok bool) {
	ch := k.slot(key)
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, true
	default:
		return nil, false
	}
}

// Lock acquires key, waiting until it is free or ctx is done (then returns ctx.Err()).
func (k *KeyedLocks) Lock(ctx context.Context, key string) (unlock func(), err error) {
	ch := k.slot(key)
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func repoLockKey(repoDir string) string {
	if abs, err := filepath.Abs(repoDir); err == nil {
		repoDir = abs
	}
	return "repo:" + filepath.Clean(repoDir)
}

func checksLockKey(project string) string { return "checks:" + project }

func (e *Engine) locks() *KeyedLocks {
	if e.deps.Locks != nil {
		return e.deps.Locks
	}
	return defaultLocks
}

// lockShared acquires key for this session, logging when it has to wait for another run.
func (s *RunSession) lockShared(phase, project, key, what string) (func(), error) {
	l := s.engine.locks()
	if unlock, ok := l.TryLock(key); ok {
		return unlock, nil
	}
	s.emit(Event{Type: EventLog, Phase: phase, Project: project, Message: "Aguardando outra run liberar " + what})
	return l.Lock(s.ctx, key)
}

// runSequence extracts the "NN" of a run ID (YYYY-MM-DD_NN-slug), used to disambiguate
// branch names of concurrent runs; falls back to the whole ID.
func runSequence(runID string) string {
	if _, rest, ok := strings.Cut(runID, "_"); ok {
		if seq, _, ok := strings.Cut(rest, "-"); ok && seq != "" {
			return seq
		}
	}
	return runID
}
