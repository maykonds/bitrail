package bus

import (
	"testing"
	"time"
)

func TestBusFanOutAndUnsubscribe(t *testing.T) {
	b := New()
	defer b.Close()

	ch1, unsub1 := b.Subscribe(16)
	ch2, unsub2 := b.Subscribe(16)
	defer unsub2()

	pub := b.Publish(Event{
		Type:     EventDemandCreated,
		DemandID: "d-1",
		Message:  "created",
	})
	if pub.ID != 1 || pub.Timestamp.IsZero() {
		t.Fatalf("unexpected published event metadata: %+v", pub)
	}

	select {
	case ev := <-ch1:
		if ev.DemandID != "d-1" {
			t.Fatalf("sub1 got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("sub1 timed out")
	}

	select {
	case ev := <-ch2:
		if ev.DemandID != "d-1" {
			t.Fatalf("sub2 got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("sub2 timed out")
	}

	unsub1()
	if _, ok := <-ch1; ok {
		t.Fatal("expected unsubscribed channel to be closed")
	}

	// Publishing after unsub1 must not panic and must reach sub2.
	b.Publish(Event{Type: EventDemandPhase, DemandID: "d-1", Phase: "executing"})
	select {
	case ev := <-ch2:
		if ev.Phase != "executing" {
			t.Fatalf("sub2 got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("sub2 timed out after sub1 unsubscribed")
	}
}

func TestBusSlowSubscriberNeverBlocks(t *testing.T) {
	b := New()
	defer b.Close()

	ch, unsub := b.Subscribe(16)
	defer unsub()

	for i := 0; i < 64; i++ {
		b.Publish(Event{Type: EventSessionOutput, Message: "chunk"})
	}

	count := 0
	for len(ch) > 0 {
		<-ch
		count++
	}
	if count == 0 || count > 16 {
		t.Fatalf("expected bounded buffered events (1..16), got %d", count)
	}
}
