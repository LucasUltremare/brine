package events

import "testing"

func TestBacklogAndLive(t *testing.T) {
	h := New(3)
	for i := 0; i < 5; i++ {
		h.Publish("x", i)
	}
	// seq 1..5 published, ring keeps 3..5
	if b, ok, _, cancel := h.Subscribe(3); !ok || len(b) != 2 || b[0].Seq != 4 {
		t.Fatalf("since=3: ok=%v backlog=%v", ok, b)
	} else {
		cancel()
	}
	if _, ok, _, cancel := h.Subscribe(1); ok {
		t.Fatal("since=1 left the ring: must resync")
	} else {
		cancel()
	}
	if _, ok, _, cancel := h.Subscribe(99); ok {
		t.Fatal("since beyond seq (daemon restart): must resync")
	} else {
		cancel()
	}
	b, ok, ch, cancel := h.Subscribe(0)
	defer cancel()
	if !ok || len(b) != 0 {
		t.Fatal("since=0 is live-only")
	}
	h.Publish("y", nil)
	if e := <-ch; e.Type != "y" || e.Seq != 6 {
		t.Fatalf("live event %+v", e)
	}
}

func TestSlowSubscriberDropped(t *testing.T) {
	h := New(10)
	_, _, ch, cancel := h.Subscribe(0)
	defer cancel()
	for i := 0; i < SubscriberBuffer+5; i++ {
		h.Publish("x", nil)
	}
	n := 0
	for range ch {
		n++
	}
	if n != SubscriberBuffer {
		t.Fatalf("got %d events before close", n)
	}
	cancel() // double cancel after drop is safe
}
