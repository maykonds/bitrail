package bus

import (
	"sync"
	"time"
)

// EventType identifies domain events emitted by the BitRail Control Plane.
// All consumers (Bubble Tea TUI, CLI, future HTTP/SSE server) subscribe to these events.
type EventType string

const (
	EventDemandCreated    EventType = "demand.created"
	EventDemandPhase      EventType = "demand.phase"
	EventDemandPlanReady  EventType = "demand.plan_ready"
	EventDemandDone       EventType = "demand.done"
	EventDemandBlocked    EventType = "demand.blocked"
	EventDemandFailed     EventType = "demand.failed"
	EventDemandCancelled  EventType = "demand.cancelled"
	EventSessionStarted   EventType = "session.started"
	EventSessionOutput    EventType = "session.output"
	EventSessionAttached  EventType = "session.attached"
	EventSessionDetached  EventType = "session.detached"
	EventSessionExited    EventType = "session.exited"
	EventSessionNeedsInput EventType = "session.needs_input"
	EventGateStarted      EventType = "gate.started"
	EventGateResult       EventType = "gate.result"
	EventNotification     EventType = "notification"
	EventLog              EventType = "log"
)

// Event is a lightweight immutable notification published on the Control Plane EventBus.
type Event struct {
	ID        int64          `json:"id"`
	Timestamp time.Time      `json:"timestamp"`
	Type      EventType      `json:"type"`
	DemandID  string         `json:"demand_id,omitempty"`
	SessionID string         `json:"session_id,omitempty"`
	Project   string         `json:"project,omitempty"`
	Phase     string         `json:"phase,omitempty"`
	Message   string         `json:"message,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
}

// Bus is a thread-safe, non-blocking fan-out pub/sub event bus.
// Slow subscribers drop oldest/excess messages rather than stalling the Core Engine.
type Bus struct {
	mu      sync.RWMutex
	nextID  int64
	subs    map[int64]chan Event
	nextSub int64
	closed  bool
}

// New creates a ready-to-use EventBus.
func New() *Bus {
	return &Bus{
		subs: make(map[int64]chan Event),
	}
}

// Subscribe registers a new consumer channel with the given buffer size (minimum 16).
// Call the returned unsubscribe function to detach and close the channel cleanly.
func (b *Bus) Subscribe(bufSize int) (<-chan Event, func()) {
	if bufSize < 16 {
		bufSize = 16
	}
	ch := make(chan Event, bufSize)

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	b.nextSub++
	subID := b.nextSub
	b.subs[subID] = ch
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			if c, ok := b.subs[subID]; ok {
				delete(b.subs, subID)
				close(c)
			}
			b.mu.Unlock()
		})
	}
	return ch, unsub
}

// Publish broadcasts ev to every active subscriber without blocking the publisher.
func (b *Bus) Publish(ev Event) Event {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ev
	}
	b.nextID++
	ev.ID = b.nextID
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}

	// Copy subscriber slice while holding lock to avoid sending on closed channels.
	for _, ch := range b.subs {
		select {
		case ch <- ev:
		default:
			// Drop oldest event to prioritize fresh live updates for slow UI/SSE clients.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
	b.mu.Unlock()
	return ev
}

// Close terminates the bus and closes all subscriber channels.
func (b *Bus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for id, ch := range b.subs {
		delete(b.subs, id)
		close(ch)
	}
}
