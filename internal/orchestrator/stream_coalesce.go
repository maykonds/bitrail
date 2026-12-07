package orchestrator

import (
	"strings"
	"time"

	"bitrail/internal/agents"
)

const (
	// streamCoalesceWindow is the longest a text delta waits before being emitted.
	streamCoalesceWindow = 50 * time.Millisecond
	// streamCoalesceMaxBytes flushes a batch early once it reaches this size.
	streamCoalesceMaxBytes = 4 * 1024
)

// pendingStream accumulates consecutive text deltas of the same phase/project so a chatty
// agent produces a few batched EventAgentStream events instead of one per token. Every
// non-text event (state, artifact, error, tool, stderr, ...) flushes it first, so the
// relative order of events is never changed and nothing is dropped.
type pendingStream struct {
	phase, project string
	first          time.Time
	text           strings.Builder
	timer          *time.Timer
}

// emitStreamText buffers a text delta, flushing when the batch is full or the key changes.
func (s *RunSession) emitStreamText(phase, project string, ev agents.StreamEvent) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if s.eventsClosed {
		return
	}
	p := s.pending
	if p != nil && (p.phase != phase || p.project != project) {
		s.flushPendingLocked()
		p = nil
	}
	if p == nil {
		p = &pendingStream{phase: phase, project: project, first: ev.Timestamp}
		if p.first.IsZero() {
			p.first = time.Now().UTC()
		}
		s.pending = p
		p.timer = time.AfterFunc(streamCoalesceWindow, s.flushStream)
	}
	p.text.WriteString(ev.Text)
	if p.text.Len() >= streamCoalesceMaxBytes {
		s.flushPendingLocked()
	}
}

// flushStream emits any buffered text immediately (timer callback / end of phase).
func (s *RunSession) flushStream() {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	s.flushPendingLocked()
}

// flushPendingLocked sends the buffered batch; s.sendMu must be held.
func (s *RunSession) flushPendingLocked() {
	p := s.pending
	if p == nil {
		return
	}
	s.pending = nil
	if p.timer != nil {
		p.timer.Stop()
	}
	if s.eventsClosed || p.text.Len() == 0 {
		return
	}
	text := p.text.String()
	s.sendLocked(Event{
		Timestamp: p.first,
		RunID:     s.runID,
		Type:      EventAgentStream,
		State:     s.State(),
		Phase:     p.phase,
		Project:   p.project,
		Stream:    &agents.StreamEvent{Timestamp: p.first, Type: agents.EventText, Text: text},
		Message:   text,
	})
}

// sendLocked delivers ev to the consumer (blocking, aborted by cancellation); s.sendMu must be held.
func (s *RunSession) sendLocked(ev Event) {
	if s.eventsClosed {
		return
	}
	select {
	case s.events <- ev:
	case <-s.ctx.Done():
	}
}
