package worktree

import (
	"context"
	"path/filepath"
	"sync"
)

// KeyedLocks serializes git mutations on shared parent repositories and per-project gates
// across concurrent demands without blocking unrelated repositories.
// Rescued cleanly from BitRail v1's internal/orchestrator/locks.go.
type KeyedLocks struct {
	mu    sync.Mutex
	locks map[string]chan struct{}
}

// NewKeyedLocks returns an empty process-wide lock table.
func NewKeyedLocks() *KeyedLocks {
	return &KeyedLocks{
		locks: make(map[string]chan struct{}),
	}
}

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

// Lock acquires key, waiting until it is free or ctx is cancelled.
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
