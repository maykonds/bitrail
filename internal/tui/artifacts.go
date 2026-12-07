package tui

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"bitrail/internal/contracts"
	"bitrail/internal/preflight"
	"bitrail/internal/tui/panes"
)

// artifactStore is the subset of store.Store the artifact cache needs (fakeable in tests).
type artifactStore interface {
	ReadArtifact(runID, filename string) ([]byte, error)
	ReadArtifactTail(runID, filename string, maxBytes int64) ([]byte, error)
	StatArtifact(runID, filename string) (os.FileInfo, error)
}

// maxLogTailBytes bounds how much of run.log / 06-execution.log the TUI loads.
const maxLogTailBytes = 256 * 1024

var runArtifactFiles = []string{
	"01-context.md", "02-discovery.md", "03-questions.json", "04-answers.json",
	"05-spec.json", "05-spec.md", "run.log", "06-execution.log",
	"06-gate1.json", "07-review.json", "08-consolidation.json", "09-delivery.json",
	"01-impact.json",
}

type fileStamp struct {
	exists bool
	mod    time.Time
	size   int64
}

type cachedRun struct {
	art       panes.RunArtifacts // parsed artifacts (Meta/Worktrees are filled by the app)
	stamps    map[string]fileStamp
	gen       uint64 // bumped by every invalidation
	loadedGen uint64 // generation the cached art reflects
	loaded    bool
}

// artifactCache keeps parsed run artifacts per runID. Navigation is served from memory;
// disk is touched only from tea.Cmd goroutines (load), re-reading just the files whose
// mtime/size changed. Invalidations bump a generation so a slow, stale load can never
// overwrite newer data or mark the run fresh.
type artifactCache struct {
	mu   sync.Mutex
	st   artifactStore
	runs map[string]*cachedRun
}

func newArtifactCache(st artifactStore) *artifactCache {
	return &artifactCache{st: st, runs: make(map[string]*cachedRun)}
}

func (c *artifactCache) entry(runID string) *cachedRun {
	e, ok := c.runs[runID]
	if !ok {
		e = &cachedRun{stamps: make(map[string]fileStamp)}
		c.runs[runID] = e
	}
	return e
}

// get returns the cached artifacts; fresh is false when a reload is needed.
func (c *artifactCache) get(runID string) (art panes.RunArtifacts, exists, fresh bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.runs[runID]
	if !ok || !e.loaded {
		return panes.RunArtifacts{}, false, false
	}
	return e.art, true, e.loadedGen == e.gen
}

// invalidate marks runID stale (name is informative: every file is re-stat'ed on load).
func (c *artifactCache) invalidate(runID string) {
	c.mu.Lock()
	c.entry(runID).gen++
	c.mu.Unlock()
}

func (c *artifactCache) invalidateAll() {
	c.mu.Lock()
	for _, e := range c.runs {
		e.gen++
	}
	c.mu.Unlock()
}

// load refreshes runID from disk (call from a tea.Cmd, never from Update).
func (c *artifactCache) load(runID string) {
	c.mu.Lock()
	e := c.entry(runID)
	gen := e.gen
	art := e.art
	stamps := make(map[string]fileStamp, len(e.stamps))
	for k, v := range e.stamps {
		stamps[k] = v
	}
	c.mu.Unlock()

	for _, name := range runArtifactFiles {
		stamp := fileStamp{}
		if info, err := c.st.StatArtifact(runID, name); err == nil {
			stamp = fileStamp{exists: true, mod: info.ModTime(), size: info.Size()}
		}
		if prev, ok := stamps[name]; ok && prev == stamp {
			continue
		}
		stamps[name] = stamp
		var raw []byte
		if stamp.exists {
			var err error
			if name == "run.log" || name == "06-execution.log" {
				raw, err = c.st.ReadArtifactTail(runID, name, maxLogTailBytes)
			} else {
				raw, err = c.st.ReadArtifact(runID, name)
			}
			if err != nil {
				raw = nil
				stamps[name] = fileStamp{}
			}
		}
		applyArtifact(&art, name, raw)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	e = c.entry(runID)
	if !e.loaded || gen >= e.loadedGen {
		e.art, e.stamps, e.loadedGen, e.loaded = art, stamps, gen, true
	}
}

// applyArtifact parses one artifact into art (raw == nil clears the field).
func applyArtifact(art *panes.RunArtifacts, name string, raw []byte) {
	switch name {
	case "01-context.md":
		art.ContextMD = string(raw)
	case "02-discovery.md":
		art.DiscoveryMD = string(raw)
	case "03-questions.json":
		art.Questions = decodeArtifact[contracts.QuestionsReport](raw)
	case "04-answers.json":
		art.Answers = decodeArtifact[contracts.AnswersReport](raw)
	case "05-spec.json":
		art.Spec = decodeArtifact[contracts.Spec](raw)
	case "05-spec.md":
		art.SpecMD = string(raw)
	case "run.log":
		art.RunLog = string(raw)
	case "06-execution.log":
		art.ExecutionLog = string(raw)
	case "06-gate1.json":
		art.Gate1 = decodeArtifact[contracts.Gate1Report](raw)
	case "07-review.json":
		art.Review = decodeArtifact[contracts.ReviewReport](raw)
	case "08-consolidation.json":
		art.Consolidation = decodeArtifact[contracts.ConsolidationReport](raw)
	case "09-delivery.json":
		art.Delivery = decodeArtifact[contracts.DeliveryReport](raw)
	case "01-impact.json":
		art.Impact = decodeArtifact[preflight.ImpactReport](raw)
	}
}

func decodeArtifact[T any](raw []byte) *T {
	if raw == nil {
		return nil
	}
	var v T
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return &v
}

// artifactsLoadedMsg reports that a background load of runID finished.
type artifactsLoadedMsg struct {
	runID string
}
