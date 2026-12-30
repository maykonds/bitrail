package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/muesli/cancelreader"

	"bitrail/internal/core/bus"
	"bitrail/internal/core/pty"
	"bitrail/internal/store"
)

// DefaultDetachByte is Ctrl+\ (0x1c), avoiding Zellij/tmux Ctrl+B / Ctrl+G collisions (RF-04).
// SecondaryDetachByte is Ctrl+] (0x1d), also accepted for ergonomic detach on ABNT2/non-US keyboards.
const (
	DefaultDetachByte   byte = 0x1c
	SecondaryDetachByte byte = 0x1d
)

// SafeTerminalReset restores normal screen, disables Win32 Input Mode (?9001l), focus reporting (?1004l),
// mouse tracking, bracketed paste, and makes cursor visible after detaching from a child TUI.
const SafeTerminalReset = "\x1b[?2026l\x1b[?1l\x1b[?7h\x1b[r\x1b[?9001l\x1b[?1004l\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1049l\x1b[?25h\x1b[0m"

var (
	win32InputEnable  = []byte("\x1b[?9001h")
	win32InputDisable = []byte("\x1b[?9001l")
	dsrCursorQuery    = []byte("\x1b[6n")
	daPrimaryQuery    = []byte("\x1b[c")
)

// sanitizeHostPTYOutput strips Windows ConPTY Win32 Input Mode (?9001h/l) sequences before
// forwarding to the host terminal so the host stays in standard VT100 mode and Ctrl+\ / Ctrl+]
// detach bytes are never swallowed into 20-byte Win32 CSI records.
func sanitizeHostPTYOutput(raw []byte) []byte {
	// The host alternate buffer belongs to the attach, including when
	// the child itself exits its alternate screen before printing a receipt.
	raw = bytes.ReplaceAll(raw, []byte("\x1b[?1049h"), []byte("\x1b[2J\x1b[H"))
	raw = bytes.ReplaceAll(raw, []byte("\x1b[?1049l"), []byte("\x1b[2J\x1b[H"))
	if !bytes.Contains(raw, []byte("?9001")) {
		return raw
	}
	cleaned := bytes.ReplaceAll(raw, win32InputEnable, nil)
	cleaned = bytes.ReplaceAll(cleaned, win32InputDisable, nil)
	return cleaned
}

// StartSpec describes a PTY-managed CLI session to launch in background.
type StartSpec struct {
	DemandID    string
	Role        string
	Agent       string
	Model       string
	Binary      string
	Args        []string
	WorkDir     string
	Env         []string
	AssignedSID string
	Cols        int
	Rows        int
	OnExit      func(sess *ManagedSession, exitCode int, err error)
}

// ManagedSession tracks a live or completed PTY session managed by SessionManager.
type ManagedSession struct {
	ID        string
	DemandID  string
	Role      string
	Agent     string
	Model     string
	WorkDir   string
	LogPath   string
	StartedAt time.Time

	proc    pty.Process
	ring    *RingBuffer
	logFile *os.File
	preSnap *PreLaunchSnapshot
	doneCh  chan struct{}

	mu              sync.RWMutex
	nativeSessionID string
	status          string // running | waiting_input | exited | killed
	exitCode        int
	endedAt         *time.Time
	attachedOut     io.Writer
	screen          *terminalScreen
	finalScreen     string
	trustAnswered   bool
	interruptAt     time.Time
	result          error
}

// NativeSessionID returns the captured native CLI session identifier (for RF-05 Resume).
func (s *ManagedSession) NativeSessionID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.nativeSessionID
}

// Status returns the current session lifecycle state.
func (s *ManagedSession) Status() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

// Tail returns the last visible rows, excluding erased frames and control codes.
func (s *ManagedSession) Tail(maxLines int) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	visible := s.finalScreen
	if s.screen != nil {
		visible = s.screen.String()
	}
	visible = strings.TrimRight(visible, " \t\r\n")
	if visible == "" {
		return nil
	}
	lines := strings.Split(visible, "\n")
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines
}

// Result reports the process outcome after Done closes.
func (s *ManagedSession) Result() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.result
}

// Claude may handle Ctrl+C itself and return success. Only treat it as
// an exit if the child stops immediately, without a subsequent command.
func (s *ManagedSession) processResult(code int, waitErr error, stopped time.Time) error {
	switch {
	case s.status == "killed", code == 130, uint32(code) == 0xc000013a,
		code == 0 && !s.interruptAt.IsZero() && !stopped.Before(s.interruptAt) && stopped.Sub(s.interruptAt) <= 2*time.Second:
		return context.Canceled
	case waitErr != nil:
		return waitErr
	case code != 0:
		return fmt.Errorf("%s exited with code %d", s.Agent, code)
	}
	return nil
}

// Done is closed when the underlying child process exits.
func (s *ManagedSession) Done() <-chan struct{} {
	return s.doneCh
}

// Manager runs multiple concurrent PTY sessions in background with Attach/Detach multiplexing (RF-04).
type Manager struct {
	bus        *bus.Bus
	store      *store.Store
	logsDir    string
	detachByte byte

	mu       sync.RWMutex
	sessions map[string]*ManagedSession
	byDemand map[string][]*ManagedSession
}

// NewManager creates a PTY SessionManager.
func NewManager(evBus *bus.Bus, st *store.Store, logsDir string, detachByte byte) *Manager {
	if detachByte == 0 {
		detachByte = DefaultDetachByte
	}
	return &Manager{
		bus:        evBus,
		store:      st,
		logsDir:    logsDir,
		detachByte: detachByte,
		sessions:   make(map[string]*ManagedSession),
		byDemand:   make(map[string][]*ManagedSession),
	}
}

// DetachByte returns the configured escape byte (default 0x1c = Ctrl+\).
func (m *Manager) DetachByte() byte { return m.detachByte }

// Start spawns a process inside a managed PTY, begins background streaming to ring buffer + log file,
// and emits session events on the EventBus.
func (m *Manager) Start(ctx context.Context, spec StartSpec) (*ManagedSession, error) {
	if strings.TrimSpace(spec.Binary) == "" {
		return nil, errors.New("session binary is required")
	}
	sid := "sess-" + uuid.NewString()[:8]
	preSnap := CapturePreLaunchSnapshot(spec.Agent, spec.WorkDir, spec.AssignedSID)

	var logPath string
	var logFile *os.File
	if m.logsDir != "" {
		if err := os.MkdirAll(m.logsDir, 0o755); err == nil {
			logPath = filepath.Join(m.logsDir, sid+".log")
			logFile, _ = os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		}
	}

	proc, err := pty.Start(ctx, pty.StartConfig{
		Binary:  spec.Binary,
		Args:    spec.Args,
		WorkDir: spec.WorkDir,
		Env:     spec.Env,
		Cols:    spec.Cols,
		Rows:    spec.Rows,
	})
	if err != nil {
		if logFile != nil {
			_ = logFile.Close()
		}
		return nil, fmt.Errorf("start session PTY: %w", err)
	}

	now := time.Now().UTC()
	sess := &ManagedSession{
		ID:              sid,
		DemandID:        spec.DemandID,
		Role:            spec.Role,
		Agent:           spec.Agent,
		Model:           spec.Model,
		WorkDir:         spec.WorkDir,
		LogPath:         logPath,
		StartedAt:       now,
		proc:            proc,
		ring:            NewRingBuffer(256 * 1024),
		logFile:         logFile,
		preSnap:         preSnap,
		doneCh:          make(chan struct{}),
		nativeSessionID: spec.AssignedSID,
		status:          "running",
		screen:          newTerminalScreen(spec.Cols, spec.Rows),
	}

	m.mu.Lock()
	m.sessions[sid] = sess
	if spec.DemandID != "" {
		m.byDemand[spec.DemandID] = append(m.byDemand[spec.DemandID], sess)
	}
	m.mu.Unlock()

	if m.store != nil && spec.DemandID != "" {
		_ = m.store.UpsertSession(context.Background(), &store.Session{
			ID:              sess.ID,
			DemandID:        sess.DemandID,
			Role:            sess.Role,
			Agent:           sess.Agent,
			Model:           sess.Model,
			NativeSessionID: sess.nativeSessionID,
			WorkDir:         sess.WorkDir,
			LogPath:         sess.LogPath,
			Status:          "running",
			StartedAt:       now,
		})
	}

	if m.bus != nil {
		m.bus.Publish(bus.Event{
			Type:      bus.EventSessionStarted,
			DemandID:  sess.DemandID,
			SessionID: sess.ID,
			Message:   fmt.Sprintf("session started (%s %s)", sess.Agent, sess.Model),
		})
	}

	go m.pumpSession(sess, spec.OnExit)
	return sess, nil
}

func (m *Manager) pumpSession(sess *ManagedSession, onExit func(*ManagedSession, int, error)) {
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 4096)
		lastEmit := time.Time{}
		for {
			n, err := sess.proc.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				_, _ = sess.ring.Write(chunk)
				if sess.logFile != nil {
					_, _ = sess.logFile.Write(chunk)
				}

				sess.mu.Lock()
				chunk = sess.screen.feed(chunk)
				if sess.Agent == "claude" && !sess.trustAnswered && (sess.status == "waiting_input" || time.Since(sess.StartedAt) < 2*time.Minute) {
					m.setWaiting(sess, claudeTrustPrompt(sess.screen.String()))
				}
				if sess.attachedOut != nil {
					sess.screen.forward(sess.attachedOut, chunk)
					sess.mu.Unlock()
				} else {
					sess.mu.Unlock()
					if bytes.Contains(chunk, dsrCursorQuery) {
						_, _ = sess.proc.Write([]byte("\x1b[1;1R"))
					}
					if bytes.Contains(chunk, daPrimaryQuery) {
						_, _ = sess.proc.Write([]byte("\x1b[?1;2c"))
					}
				}
				if m.bus != nil && time.Since(lastEmit) >= 80*time.Millisecond {
					lastEmit = time.Now()
					m.bus.Publish(bus.Event{
						Type:      bus.EventSessionOutput,
						DemandID:  sess.DemandID,
						SessionID: sess.ID,
					})
				}
			}
			if err != nil {
				return
			}
		}
	}()

	exitCode, waitErr := sess.proc.Wait()
	stopped := time.Now()
	<-readDone
	_ = sess.proc.Close()
	if sess.logFile != nil {
		_ = sess.logFile.Close()
	}

	// Zero-token capture of native CLI session_id for future Resume / Gate retries.
	if sid := DiscoverNativeSessionID(sess.preSnap); sid != "" {
		sess.mu.Lock()
		if sess.nativeSessionID == "" {
			sess.nativeSessionID = sid
		}
		sess.mu.Unlock()
	}

	ended := time.Now().UTC()
	sess.mu.Lock()
	sess.result = sess.processResult(exitCode, waitErr, stopped)
	sess.finalScreen = sess.screen.String()
	_ = sess.screen.Close()
	sess.screen = nil
	m.setWaiting(sess, false)
	if sess.status != "killed" {
		sess.status = "exited"
	}
	sess.exitCode = exitCode
	sess.endedAt = &ended
	finalStatus := sess.status
	nativeSID := sess.nativeSessionID
	sess.mu.Unlock()

	if m.store != nil && sess.DemandID != "" {
		_ = m.store.UpsertSession(context.Background(), &store.Session{
			ID:              sess.ID,
			DemandID:        sess.DemandID,
			Role:            sess.Role,
			Agent:           sess.Agent,
			Model:           sess.Model,
			NativeSessionID: nativeSID,
			WorkDir:         sess.WorkDir,
			LogPath:         sess.LogPath,
			Status:          finalStatus,
			ExitCode:        exitCode,
			StartedAt:       sess.StartedAt,
			EndedAt:         &ended,
		})
	}

	if m.bus != nil {
		m.bus.Publish(bus.Event{
			Type:      bus.EventSessionExited,
			DemandID:  sess.DemandID,
			SessionID: sess.ID,
			Message:   fmt.Sprintf("session exited (code=%d)", exitCode),
			Data:      map[string]any{"exit_code": exitCode, "native_session_id": nativeSID},
		})
	}

	close(sess.doneCh)
	if onExit != nil {
		onExit(sess, exitCode, waitErr)
	}
}

// Get returns a managed session by its ID.
func (m *Manager) Get(sessionID string) (*ManagedSession, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[sessionID]
	return s, ok
}

// LatestForDemand prioritizes a worker waiting for a human, then the
// newest running worker. Keep the latest completed session for Live Tail.
func (m *Manager) LatestForDemand(demandID string) (*ManagedSession, bool) {
	m.mu.RLock()
	workers := m.byDemand[demandID]
	m.mu.RUnlock()
	var running *ManagedSession
	for i := len(workers) - 1; i >= 0; i-- {
		switch workers[i].Status() {
		case "waiting_input":
			return workers[i], true
		case "running":
			if running == nil {
				running = workers[i]
			}
		}
	}
	if running != nil {
		return running, true
	}
	if len(workers) == 0 {
		return nil, false
	}
	return workers[len(workers)-1], true
}

// WaitForDemand drains all PTYs after cancelling their common context.
func (m *Manager) WaitForDemand(ctx context.Context, demandID string) {
	m.mu.RLock()
	workers := m.byDemand[demandID]
	m.mu.RUnlock()
	for _, sess := range workers {
		select {
		case <-sess.Done():
		case <-ctx.Done():
			return
		}
	}
}

// setWaiting is called under sess.mu. Only interactive startup prompts
// participate; approval and gate failures are separate demand states.
func (m *Manager) setWaiting(sess *ManagedSession, waiting bool) {
	if sess.status != "running" && sess.status != "waiting_input" {
		return
	}
	if (sess.status == "waiting_input") == waiting {
		return
	}
	sess.status = "running"
	event := bus.Event{Type: bus.EventSessionOutput, DemandID: sess.DemandID, SessionID: sess.ID}
	if waiting {
		sess.status = "waiting_input"
		event.Type = bus.EventSessionNeedsInput
		event.Message = "Claude aguarda a confirmação de confiança na pasta."
	}
	if m.store != nil && sess.DemandID != "" {
		_ = m.store.SetSessionInput(context.Background(), sess.ID, sess.DemandID, sess.status)
	}
	if m.bus != nil {
		m.bus.Publish(event)
	}
}

// SendInput writes raw bytes to a running session's PTY stdin.
func (m *Manager) SendInput(sessionID string, data []byte) error {
	sess, ok := m.Get(sessionID)
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	sess.mu.Lock()
	if len(data) > 0 {
		if data[len(data)-1] == 0x03 {
			sess.interruptAt = time.Now()
		} else if data[0] != 0x1b {
			sess.interruptAt = time.Time{}
		}
		if sess.status == "waiting_input" && bytes.ContainsAny(data, "\r\n") {
			sess.trustAnswered = true
			m.setWaiting(sess, false)
		}
	}
	sess.mu.Unlock()
	_, err := sess.proc.Write(data)
	return err
}

// Resize updates the PTY dimensions of a running session.
func (m *Manager) Resize(sessionID string, cols, rows int) error {
	sess, ok := m.Get(sessionID)
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.screen == nil || cols < 1 || rows < 1 || (sess.screen.Width() == cols && sess.screen.Height() == rows) {
		return nil
	}
	if err := sess.proc.Resize(cols, rows); err != nil {
		return err
	}
	sess.screen.Resize(cols, rows)
	return nil
}

// Kill gracefully terminates the session's process group (SIGTERM -> SIGKILL / Job Object).
func (m *Manager) Kill(sessionID string) error {
	sess, ok := m.Get(sessionID)
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	sess.mu.Lock()
	if sess.endedAt != nil {
		sess.mu.Unlock()
		return nil
	}
	m.setWaiting(sess, false)
	sess.status = "killed"
	sess.mu.Unlock()
	return sess.proc.Terminate(1500 * time.Millisecond)
}

// Attach connects stdin/stdout interactively to a live PTY session until:
//  1. the user presses the configured detach byte (default Ctrl+\ = 0x1c or Ctrl+] = 0x1d), OR
//  2. the session exits, OR
//  3. ctx is cancelled.
//
// On detach, the child process keeps running uninterrupted in background, any stdin reader
// goroutine is cancelled cleanly (preventing stdin hijack on Windows/Unix), and SafeTerminalReset
// is written to stdout so the caller's TUI (Bubble Tea) can restore cleanly.
func (m *Manager) Attach(ctx context.Context, sessionID string, stdin io.Reader, stdout io.Writer) error {
	sess, ok := m.Get(sessionID)
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}

	// Serialize the snapshot and hand-off with the PTY pump. Replaying raw
	// history would reissue old terminal queries and paint stale cursor deltas.
	sess.mu.Lock()
	if sess.screen == nil || sess.attachedOut != nil {
		sess.mu.Unlock()
		_, _ = io.WriteString(stdout, SafeTerminalReset)
		return errors.New("session ended or already attached")
	}
	sess.screen.paint(stdout)
	sess.attachedOut = stdout
	sess.mu.Unlock()

	if m.bus != nil {
		m.bus.Publish(bus.Event{
			Type:      bus.EventSessionAttached,
			DemandID:  sess.DemandID,
			SessionID: sess.ID,
		})
	}

	defer func() {
		sess.mu.Lock()
		sess.attachedOut = nil
		_, _ = io.WriteString(stdout, SafeTerminalReset)
		sess.mu.Unlock()
		if m.bus != nil {
			m.bus.Publish(bus.Event{
				Type:      bus.EventSessionDetached,
				DemandID:  sess.DemandID,
				SessionID: sess.ID,
			})
		}
	}()

	// Wrap *os.File stdin (real terminal) in a cancellable reader so the reader goroutine
	// terminates cleanly before returning control to Bubble Tea without hijacking os.Stdin.
	var (
		reader io.Reader = stdin
		cr     cancelreader.CancelReader
	)
	if f, ok := stdin.(*os.File); ok {
		if cReader, err := cancelreader.NewReader(f); err == nil {
			cr = cReader
			reader = cReader
		}
	}

	detachCh := make(chan struct{})
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 256)
		for {
			n, err := reader.Read(buf)
			if n > 0 {
				data := buf[:n]
				for i, b := range data {
					if b == m.detachByte || b == SecondaryDetachByte {
						if i > 0 {
							_ = m.SendInput(sessionID, data[:i])
						}
						close(detachCh)
						return
					}
				}
				_ = m.SendInput(sessionID, data)
			}
			if err != nil {
				select {
				case <-detachCh:
				default:
					close(detachCh)
				}
				return
			}
		}
	}()

	var retErr error
	select {
	case <-detachCh:
	case <-sess.doneCh:
	case <-ctx.Done():
		retErr = ctx.Err()
	}

	if cr != nil {
		if cr.Cancel() {
			<-readDone
		}
		_ = cr.Close()
	}
	return retErr
}
