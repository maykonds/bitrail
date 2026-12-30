package server

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"bitrail/internal/core/engine"
	"bitrail/internal/core/router"
)

//go:embed web/index.html
var webFS embed.FS

// Server exposes the exact same ControlPlane and EventBus over local HTTP + SSE (Section 2).
type Server struct {
	cp  *engine.ControlPlane
	mux *http.ServeMux
}

// New constructs an HTTP + SSE Server bound to cp.
func New(cp *engine.ControlPlane) *Server {
	s := &Server{
		cp:  cp,
		mux: http.NewServeMux(),
	}
	s.routes()
	return s
}

// Handler returns the root http.Handler (ideal for httptest and http.Server).
func (s *Server) Handler() http.Handler { return s.mux }

// ListenAndServe starts the local HTTP + SSE server bound to addr (default 127.0.0.1:7788).
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	if strings.TrimSpace(addr) == "" {
		addr = "127.0.0.1:7788"
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           s.mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /", s.handleIndex)
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/demands", s.handleListDemands)
	s.mux.HandleFunc("POST /api/demands", s.handleCreateDemand)
	s.mux.HandleFunc("POST /api/demands/preview", s.handlePreviewPlan)
	s.mux.HandleFunc("GET /api/demands/{id}", s.handleGetDemand)
	s.mux.HandleFunc("GET /api/demands/{id}/tail", s.handleDemandTail)
	s.mux.HandleFunc("POST /api/demands/{id}/approve", s.handleApproveDemand)
	s.mux.HandleFunc("POST /api/demands/{id}/cancel", s.handleCancelDemand)
	s.mux.HandleFunc("GET /api/events", s.handleSSE)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	raw, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "embedded UI missing", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(raw)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"time":   time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleListDemands(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	list, err := s.cp.ListDemands(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type previewPayload struct {
	Prompt   string           `json:"prompt"`
	Override *router.Override `json:"override,omitempty"`
}

func (s *Server) handlePreviewPlan(w http.ResponseWriter, r *http.Request) {
	var body previewPayload
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	prev, err := s.cp.PreviewPlan(body.Prompt, body.Override)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, prev)
}

type createDemandPayload struct {
	Prompt        string           `json:"prompt"`
	Agent         string           `json:"agent,omitempty"`
	Override      *router.Override `json:"override,omitempty"`
	AutoBootstrap bool             `json:"auto_bootstrap"`
	AutoApprove   bool             `json:"auto_approve"`
}

func (s *Server) handleCreateDemand(w http.ResponseWriter, r *http.Request) {
	var body createDemandPayload
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	dem, err := s.cp.Submit(context.Background(), engine.SubmitRequest{
		Prompt:        body.Prompt,
		Agent:         body.Agent,
		Override:      body.Override,
		AutoBootstrap: body.AutoBootstrap,
		AutoApprove:   body.AutoApprove,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, dem)
}

func (s *Server) handleGetDemand(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	dem, err := s.cp.GetDemand(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, dem)
}

func (s *Server) handleDemandTail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	lines := s.cp.TailDemand(id, 80)
	writeJSON(w, http.StatusOK, map[string]any{"demand_id": id, "lines": lines})
}

func (s *Server) handleApproveDemand(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.cp.Approve(id); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "approved", "demand_id": id})
}

func (s *Server) handleCancelDemand(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.cp.CancelDemand(id); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled", "demand_id": id})
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	evCh, unsub := s.cp.Bus().Subscribe(64)
	defer unsub()

	// Send initial comment to flush headers immediately.
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	keepAlive := time.NewTicker(20 * time.Second)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepAlive.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev, open := <-evCh:
			if !open {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", ev.ID, string(b))
			flusher.Flush()
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
