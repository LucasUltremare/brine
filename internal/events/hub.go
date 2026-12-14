// Package events is the in-memory event feed behind the live UI: every state
// change is published with a sequence number, kept in a ring, and fanned out
// to subscribers. A client that reconnects asks for events since the last
// seq it saw; if they have left the ring it is told to resync (refetch the
// snapshot) instead.
package events

import (
	"sync"
	"time"
)

// Event is one change.
type Event struct {
	Seq  uint64    `json:"seq"`
	Type string    `json:"type"`
	Time time.Time `json:"time"`
	Data any       `json:"data,omitempty"`
}

// Publisher is what producers need.
type Publisher interface {
	Publish(typ string, data any) Event
}

// Hub is safe for concurrent use.
type Hub struct {
	mu   sync.Mutex
	seq  uint64
	ring []Event
	max  int
	subs map[*sub]struct{}
}

type sub struct {
	ch     chan Event
	closed bool
}

// SubscriberBuffer is how far a subscriber may lag before it is dropped
// (and must resync).
const SubscriberBuffer = 256

// New returns a hub keeping the last max events.
func New(max int) *Hub {
	if max <= 0 {
		max = 1000
	}
	return &Hub{max: max, subs: map[*sub]struct{}{}}
}

// Seq is the last published sequence number.
func (h *Hub) Seq() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seq
}

// Publish records and fans out an event.
func (h *Hub) Publish(typ string, data any) Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	e := Event{Seq: h.seq, Type: typ, Time: time.Now().UTC(), Data: data}
	h.ring = append(h.ring, e)
	if len(h.ring) > h.max {
		h.ring = h.ring[len(h.ring)-h.max:]
	}
	for s := range h.subs {
		select {
		case s.ch <- e:
		default:
			// Too slow: drop it; the client reconnects and resyncs.
			s.closed = true
			close(s.ch)
			delete(h.subs, s)
		}
	}
	return e
}

// Subscribe returns the events after since (if still in the ring), a live
// channel and a cancel func. ok is false when the client must resync.
// since = 0 means "only live events from now".
func (h *Hub) Subscribe(since uint64) (backlog []Event, ok bool, ch <-chan Event, cancel func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ok = true
	if since > 0 && since < h.seq {
		oldest := h.seq + 1
		if len(h.ring) > 0 {
			oldest = h.ring[0].Seq
		}
		if since+1 < oldest {
			ok = false
		} else {
			for _, e := range h.ring {
				if e.Seq > since {
					backlog = append(backlog, e)
				}
			}
		}
	} else if since > h.seq {
		ok = false // the daemon restarted; seq numbers began again
	}
	s := &sub{ch: make(chan Event, SubscriberBuffer)}
	h.subs[s] = struct{}{}
	cancel = func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if !s.closed {
			s.closed = true
			close(s.ch)
			delete(h.subs, s)
		}
	}
	return backlog, ok, s.ch, cancel
}
