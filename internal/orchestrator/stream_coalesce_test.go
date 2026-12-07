package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"bitrail/internal/agents"
	"bitrail/internal/store"
)

func TestStreamCoalescingBatchesAndPreservesOrder(t *testing.T) {
	s := &RunSession{ctx: context.Background(), runID: "r", events: make(chan Event, 8)}
	var got []Event
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range s.events {
			got = append(got, ev)
			time.Sleep(10 * time.Microsecond) // slow consumer
		}
	}()

	forward := s.streamForwarder("execute", "api")
	var want strings.Builder
	const n = 10000
	for i := 0; i < n; i++ {
		delta := fmt.Sprintf("t%d ", i)
		want.WriteString(delta)
		forward(agents.StreamEvent{Type: agents.EventText, Text: delta})
		if i == n/2 {
			s.emit(Event{Type: EventStateChanged, State: store.StateGate1, Message: "MIDDLE"})
		}
	}
	// Deltas left in the buffer must be flushed by the timer even without further events.
	time.Sleep(3 * streamCoalesceWindow)
	s.sendMu.Lock()
	s.flushPendingLocked()
	s.eventsClosed = true
	close(s.events)
	s.sendMu.Unlock()
	<-done

	var text strings.Builder
	middleIdx, beforeMiddle := -1, ""
	streamEvents := 0
	for i, ev := range got {
		switch ev.Type {
		case EventAgentStream:
			streamEvents++
			text.WriteString(ev.Stream.Text)
		case EventStateChanged:
			middleIdx = i
			beforeMiddle = text.String()
		}
	}
	if streamEvents >= n/10 {
		t.Fatalf("expected far fewer than %d stream events, got %d", n, streamEvents)
	}
	if text.String() != want.String() {
		t.Fatal("concatenated coalesced text differs from the original deltas")
	}
	if middleIdx < 0 {
		t.Fatal("state event lost")
	}
	wantBefore := want.String()[:strings.Index(want.String(), fmt.Sprintf("t%d ", n/2+1))]
	if beforeMiddle != wantBefore {
		t.Fatalf("state event reordered: %d bytes before it, want %d", len(beforeMiddle), len(wantBefore))
	}
}

func TestStreamCoalescingTimerFlushesIdleBuffer(t *testing.T) {
	s := &RunSession{ctx: context.Background(), runID: "r", events: make(chan Event, 8)}
	s.streamForwarder("spec", "")(agents.StreamEvent{Type: agents.EventText, Text: "lonely"})
	select {
	case ev := <-s.events:
		if ev.Stream.Text != "lonely" {
			t.Fatalf("got %q", ev.Stream.Text)
		}
	case <-time.After(time.Second):
		t.Fatal("idle buffered text was not flushed by the coalescing window")
	}
}
