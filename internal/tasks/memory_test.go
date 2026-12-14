package tasks

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

type fakeMemory struct {
	mu        sync.Mutex
	brief     string
	reviewed  []string // task id: summary
	discarded []string
}

func (m *fakeMemory) TaskReviewed(_ context.Context, t store.Task, summary string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reviewed = append(m.reviewed, t.ID+": "+summary)
}

func (m *fakeMemory) TaskDiscarded(_ context.Context, t store.Task) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.discarded = append(m.discarded, t.ID)
}

func (m *fakeMemory) TaskBrief(context.Context, store.Task, string) string { return m.brief }

func TestMemoryHook(t *testing.T) {
	s, f, _ := newScheduler(t, 3)
	mem := &fakeMemory{brief: "decision: Use Postgres. (m-1)\nUse memory_search for more."}
	s.Memory = mem
	x := queue(t, s, "Add rate limiting")
	tick(s)
	x = get(t, s, x.ID)
	if sent := f.sent[x.SessionID]; len(sent) != 1 || !strings.HasPrefix(sent[0], Preamble) || !strings.HasSuffix(sent[0], mem.brief) {
		t.Fatalf("sent %q", sent)
	}
	f.summary[x.SessionID] = "Added rate limiting to login."
	f.setAttn(x.SessionID, session.AttentionDone, time.Now().Add(time.Second))
	tick(s)
	if len(mem.reviewed) != 1 || mem.reviewed[0] != x.ID+": Added rate limiting to login." {
		t.Fatalf("reviewed %v", mem.reviewed)
	}
	if _, err := s.Discard(context.Background(), x.ID, "user"); err != nil {
		t.Fatal(err)
	}
	if len(mem.discarded) != 1 || mem.discarded[0] != x.ID {
		t.Fatalf("discarded %v", mem.discarded)
	}
}

// Without memory nothing changes: the prompt is the preamble and the task.
func TestNoMemoryNoBrief(t *testing.T) {
	s, f, _ := newScheduler(t, 3)
	x := queue(t, s, "Add rate limiting")
	tick(s)
	x = get(t, s, x.ID)
	if sent := f.sent[x.SessionID]; len(sent) != 1 || sent[0] != Prompt("Add rate limiting") {
		t.Fatalf("sent %q", sent)
	}
}
