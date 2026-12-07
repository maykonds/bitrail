package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"bitrail/internal/contracts"
	"bitrail/internal/orchestrator"
	"bitrail/internal/store"
)

type countingStore struct {
	inner *store.Store
	mu    sync.Mutex
	reads map[string]int
}

func (c *countingStore) count(runID, name string) {
	c.mu.Lock()
	c.reads[runID+"/"+name]++
	c.mu.Unlock()
}

func (c *countingStore) ReadArtifact(runID, name string) ([]byte, error) {
	c.count(runID, name)
	return c.inner.ReadArtifact(runID, name)
}

func (c *countingStore) ReadArtifactTail(runID, name string, max int64) ([]byte, error) {
	c.count(runID, name)
	return c.inner.ReadArtifactTail(runID, name, max)
}

func (c *countingStore) StatArtifact(runID, name string) (os.FileInfo, error) {
	return c.inner.StatArtifact(runID, name)
}

func (c *countingStore) get(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads[key]
}

// runCmds executes cmds synchronously like the Bubble Tea runtime would.
func runCmds(app *App, cmd tea.Cmd) {
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch m := c().(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, m...)
		case artifactsLoadedMsg:
			_, next := app.Update(m)
			queue = append(queue, next)
		}
	}
}

func writeTestRun(t *testing.T, home, id string, ts time.Time) {
	t.Helper()
	dir := filepath.Join(home, "runs", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(store.RunMeta{SchemaVersion: 1, RunID: id, Prompt: "@demo x", State: store.StateEscalated, Projects: []string{"demo"}, CreatedAt: ts, UpdatedAt: ts})
	files := map[string][]byte{"meta.json": meta, "05-spec.md": []byte("# Spec " + id), "run.log": []byte("log " + id + "\n")}
	g1, _ := json.Marshal(contracts.Gate1Report{SchemaVersion: 1, Pass: 1, Passed: true})
	files["06-gate1.json"] = g1
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestArtifactCacheNavigationReadsEachArtifactOnce(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)
	ts := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	writeTestRun(t, home, "2026-11-01_01-a", ts)
	writeTestRun(t, home, "2026-11-01_02-b", ts.Add(time.Minute))

	app := NewApp(Options{HomeDir: home, Config: cfg, ProjectsFile: pf, Store: st})
	counter := &countingStore{inner: st, reads: map[string]int{}}
	app.artCache = newArtifactCache(counter)
	runCmds(app, app.loadSelectedRunArtifacts())

	for i := 0; i < 100; i++ {
		key := "j"
		if i%2 == 1 {
			key = "k"
		}
		_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		runCmds(app, cmd)
	}
	for _, run := range []string{"2026-11-01_01-a", "2026-11-01_02-b"} {
		for _, name := range []string{"05-spec.md", "run.log", "06-gate1.json"} {
			if n := counter.get(run + "/" + name); n != 1 {
				t.Fatalf("%s/%s read %d times during navigation, want exactly 1", run, name, n)
			}
		}
		if n := counter.get(run + "/09-delivery.json"); n != 0 {
			t.Fatalf("missing artifact must not be read, got %d", n)
		}
	}
	if got := app.rightPane.Artifacts.Meta.RunID; got != app.demandsPane.Current().RunID {
		t.Fatalf("pane shows %s but %s is selected", got, app.demandsPane.Current().RunID)
	}

	// An ArtifactWritten event re-reads only the file that changed.
	cur := app.demandsPane.Current().RunID
	gate := filepath.Join(home, "runs", cur, "06-gate1.json")
	g1, _ := json.Marshal(contracts.Gate1Report{SchemaVersion: 1, Pass: 2, Passed: false})
	if err := os.WriteFile(gate, g1, 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	_ = os.Chtimes(gate, future, future)
	_, cmd := app.Update(fsmEventMsg{runID: cur, ev: orchestrator.Event{Type: orchestrator.EventArtifactWritten, Artifact: "06-gate1.json", Phase: "gate1"}})
	runCmds(app, cmd)
	if n := counter.get(cur + "/06-gate1.json"); n != 2 {
		t.Fatalf("changed artifact must be re-read once, got %d reads", n)
	}
	if n := counter.get(cur + "/05-spec.md"); n != 1 {
		t.Fatalf("unchanged artifact re-read: %d", n)
	}
	if g := app.rightPane.Artifacts.Gate1; g == nil || g.Pass != 2 {
		t.Fatalf("pane must show the refreshed gate1, got %+v", g)
	}
}

func TestArtifactLoadForAbandonedSelectionIsDiscarded(t *testing.T) {
	repoDir := initTempGitRepo(t)
	home, cfg, pf, st := setupTestWorkspace(t, repoDir)
	ts := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	writeTestRun(t, home, "2026-11-01_01-a", ts)
	writeTestRun(t, home, "2026-11-01_02-b", ts.Add(time.Minute))
	app := NewApp(Options{HomeDir: home, Config: cfg, ProjectsFile: pf, Store: st})
	app.artCache = newArtifactCache(st)

	_, cmdFirst := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	first := app.demandsPane.Current().RunID
	_, cmdSecond := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
	second := app.demandsPane.Current().RunID
	if first == second {
		t.Fatal("expected two different selections")
	}
	runCmds(app, cmdSecond)
	runCmds(app, cmdFirst) // late result for the abandoned selection
	if got := app.rightPane.Artifacts.Meta.RunID; got != second {
		t.Fatalf("stale load replaced the current selection: showing %s, selected %s", got, second)
	}
	if app.rightPane.Artifacts.SpecMD != "# Spec "+second {
		t.Fatalf("pane shows artifacts of the wrong run: %q", app.rightPane.Artifacts.SpecMD)
	}
}
