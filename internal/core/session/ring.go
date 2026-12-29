package session

import (
	"regexp"
	"strings"
	"sync"
)

var ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

// RingBuffer is a bounded thread-safe byte buffer retaining the most recent output of a PTY session.
type RingBuffer struct {
	mu  sync.RWMutex
	max int
	buf []byte
}

// NewRingBuffer creates a ring buffer with capacity maxBytes (default 256 KiB).
func NewRingBuffer(maxBytes int) *RingBuffer {
	if maxBytes <= 0 {
		maxBytes = 256 * 1024
	}
	return &RingBuffer{
		max: maxBytes,
		buf: make([]byte, 0, min(maxBytes, 8192)),
	}
}

// Write appends p, discarding oldest bytes once capacity is exceeded.
func (r *RingBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(p)
	if n >= r.max {
		r.buf = append(r.buf[:0], p[n-r.max:]...)
		return n, nil
	}
	if overflow := len(r.buf) + n - r.max; overflow > 0 {
		copy(r.buf, r.buf[overflow:])
		r.buf = r.buf[:len(r.buf)-overflow]
	}
	r.buf = append(r.buf, p...)
	return n, nil
}

// Snapshot returns a copy of the raw buffered bytes (used to repaint on PTY Attach).
func (r *RingBuffer) Snapshot() []byte {
	r.mu.RLock()
	defer r.mu.RUnlock()
	cp := make([]byte, len(r.buf))
	copy(cp, r.buf)
	return cp
}

// TailLines returns the last maxLines clean (ANSI-stripped) lines for the Cockpit tail panel.
func (r *RingBuffer) TailLines(maxLines int) []string {
	if maxLines <= 0 {
		maxLines = 20
	}
	raw := string(r.Snapshot())
	clean := ansiEscapeRe.ReplaceAllString(raw, "")
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")
	lines := strings.Split(strings.TrimRight(clean, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines
}
