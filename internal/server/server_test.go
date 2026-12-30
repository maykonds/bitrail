package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bitrail/internal/core/bus"
	"bitrail/internal/core/engine"
	"bitrail/internal/core/repo"
	"bitrail/internal/store"
)

func TestHTTPAPIEmbeddedWebUIAndSSEStream(t *testing.T) {
	repoDir := t.TempDir()
	cfg := repo.DefaultConfig("shop", []string{"go"})
	cfg.Project.Legacy = true
	_ = repo.SaveRepoConfig(repoDir, cfg)
	_ = os.WriteFile(filepath.Join(repoDir, "AGENTS.md"), []byte("# shop\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(repoDir, ".bitrail", "memory"), 0o755)

	st, err := store.Open(filepath.Join(t.TempDir(), "srv.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	gcfg, _ := repo.LoadGlobalConfig("/nonexistent")
	gcfg.Projects["shop"] = repoDir

	evBus := bus.New()
	defer evBus.Close()

	cp, err := engine.New(engine.Options{
		GlobalConfig: gcfg,
		Store:        st,
		Bus:          evBus,
		LogsDir:      t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(New(cp).Handler())
	defer srv.Close()

	// 1. Embedded Web UI via go:embed
	resp, err := http.Get(srv.URL + "/")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / failed: status=%v err=%v", resp.StatusCode, err)
	}
	var htmlBuf bytes.Buffer
	_, _ = htmlBuf.ReadFrom(resp.Body)
	resp.Body.Close()
	if !strings.Contains(htmlBuf.String(), "BitRail Mission Control") {
		t.Fatalf("expected embedded HTML UI, got %q", htmlBuf.String())
	}

	// 2. Preview endpoint (RF-02)
	prevResp, err := http.Post(srv.URL+"/api/demands/preview", "application/json",
		strings.NewReader(`{"prompt":"@shop corrija erro no checkout"}`))
	if err != nil || prevResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/demands/preview failed: %v", err)
	}
	var prev engine.PlanPreview
	_ = json.NewDecoder(prevResp.Body).Decode(&prev)
	prevResp.Body.Close()
	if !strings.Contains(prev.SummaryOneLine, "legacy-map") || !strings.Contains(prev.SummaryOneLine, "blind-critic") {
		t.Fatalf("unexpected preview over HTTP: %+v", prev)
	}

	// 3. Live SSE stream connected to EventBus
	sseResp, err := http.Get(srv.URL + "/api/events")
	if err != nil || sseResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/events failed: %v", err)
	}
	defer sseResp.Body.Close()

	evLineCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			ln := sc.Text()
			if strings.HasPrefix(ln, "data: ") {
				evLineCh <- ln
				return
			}
		}
	}()

	time.Sleep(80 * time.Millisecond)
	evBus.Publish(bus.Event{Type: bus.EventDemandPhase, DemandID: "dem-sse-1", Phase: "executing", Message: "live"})

	select {
	case ln := <-evLineCh:
		if !strings.Contains(ln, `"demand_id":"dem-sse-1"`) {
			t.Fatalf("unexpected SSE payload: %s", ln)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE event")
	}
}
