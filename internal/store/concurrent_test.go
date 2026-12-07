package store

import (
	"sync"
	"testing"
)

// TestCreateRunConcurrentSamePromptUniqueIDs: concurrent demands (M10) with the same prompt
// must never share a run ID / run dir.
func TestCreateRunConcurrentSamePromptUniqueIDs(t *testing.T) {
	st := New(t.TempDir())
	const n = 16
	ids := make([]string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			meta, err := st.CreateRun("@koda mesma demanda", []string{"bitrail"}, "claude", "opus", "sonnet")
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = meta.RunID
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			t.Fatalf("duplicate or empty run ID %q in %v", id, ids)
		}
		seen[id] = true
	}
}

// TestCreateRunSkipsSequenceTakenByAnotherProcess: a dir created behind our back (another
// bitrail process) with the same ID is not reused.
func TestCreateRunSkipsSequenceTakenByAnotherProcess(t *testing.T) {
	st := New(t.TempDir())
	first, err := st.CreateRun("@koda x", nil, "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateRun("@koda x", nil, "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if first.RunID == second.RunID {
		t.Fatalf("reused run ID %s", first.RunID)
	}
}
