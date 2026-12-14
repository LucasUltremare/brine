package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPlan(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if _, err := s.ActivePlan(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no plan yet: %v", err)
	}
	p, err := s.ReplacePlan(ctx, "Billing revamp", []PlanStep{{Text: "Map the routes"}, {Text: "Webhook", Session: "api-1", State: StepDoing}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Steps) != 2 || p.Steps[0].N != 1 || p.Steps[0].State != StepTodo || p.Steps[1].N != 2 {
		t.Fatalf("plan: %+v", p)
	}
	got, err := s.ActivePlan(ctx)
	if err != nil || got.ID != p.ID || got.Title != "Billing revamp" || got.Steps[1].Session != "api-1" {
		t.Fatalf("active: %+v %v", got, err)
	}

	before := got.Steps[1].UpdatedAt
	note := "waiting on review"
	st, err := s.UpdateStep(ctx, 2, StepChange{Note: &note})
	if err != nil || st.Note != note || !st.UpdatedAt.Equal(before) {
		t.Fatalf("a note keeps the state's time: %+v %v", st, err)
	}
	time.Sleep(5 * time.Millisecond)
	done := StepDone
	if st, err = s.UpdateStep(ctx, 2, StepChange{State: &done}); err != nil || st.State != StepDone || !st.UpdatedAt.After(before) {
		t.Fatalf("done: %+v %v", st, err)
	}
	bad := "finished"
	for _, c := range []struct {
		n int
		c StepChange
	}{{0, StepChange{State: &done}}, {3, StepChange{State: &done}}, {1, StepChange{State: &bad}}} {
		if _, err := s.UpdateStep(ctx, c.n, c.c); !errors.Is(err, ErrInvalid) {
			t.Errorf("step %d: %v", c.n, err)
		}
	}

	// Refused plans leave the active one in place.
	long := strings.Repeat("x", StepTextMax+1)
	for _, c := range []struct {
		title string
		steps []PlanStep
	}{
		{"", []PlanStep{{Text: "a"}}},
		{strings.Repeat("t", PlanTitleMax+1), []PlanStep{{Text: "a"}}},
		{"t", nil},
		{"t", make([]PlanStep, PlanStepsMax+1)},
		{"t", []PlanStep{{Text: ""}}},
		{"t", []PlanStep{{Text: long}}},
		{"t", []PlanStep{{Text: "a", State: "maybe"}}},
	} {
		if _, err := s.ReplacePlan(ctx, c.title, c.steps); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q %d steps: %v", c.title, len(c.steps), err)
		}
	}
	if cur, _ := s.ActivePlan(ctx); cur.ID != p.ID {
		t.Fatal("a refused plan replaced the active one")
	}

	// A new plan replaces it; clearing leaves none.
	p2, err := s.ReplacePlan(ctx, "Next", []PlanStep{{Text: "One"}})
	if err != nil {
		t.Fatal(err)
	}
	if cur, _ := s.ActivePlan(ctx); cur.ID != p2.ID || len(cur.Steps) != 1 {
		t.Fatalf("replaced: %+v", cur)
	}
	if err := s.ClearPlan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActivePlan(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cleared: %v", err)
	}
}

func TestAuditKinds(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	t0 := time.Now().Add(-time.Hour)
	add := func(e AuditEntry) int64 {
		id, err := s.AddAudit(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	add(AuditEntry{At: t0.Add(-time.Hour), Action: "send_input", Kind: KindAnswer, SessionID: "s-1", Outcome: "auto, ok"}) // before the window
	a1 := add(AuditEntry{At: t0.Add(time.Minute), Action: "send_input", Kind: KindAnswer, SessionID: "s-1", Checkpoint: "c1", Prompt: "Allow?", Outcome: "auto, ok"})
	add(AuditEntry{At: t0.Add(2 * time.Minute), Action: "send_input", Kind: KindAnswer, SessionID: "s-2", Outcome: "auto, failed: gone"})
	add(AuditEntry{At: t0.Add(3 * time.Minute), Action: "list_sessions", Outcome: "ok"}) // no kind
	add(AuditEntry{At: t0.Add(4 * time.Minute), Action: "publish_branch", Kind: KindPublish, Outcome: "approved, ok"})

	list, err := s.AuditKinds(ctx, t0, time.Now(), 10)
	if err != nil || len(list) != 3 || list[2].ID != a1 || list[2].Prompt != "Allow?" || list[2].Checkpoint != "c1" {
		t.Fatalf("kinds: %+v %v", list, err)
	}
	counts, total, err := s.AuditKindCounts(ctx, t0, time.Now())
	if err != nil || counts[KindAnswer] != 1 || counts[KindPublish] != 1 || total != 3 {
		t.Fatalf("counts: %v %d %v", counts, total, err)
	}
	last, err := s.LatestAnswer(ctx, "s-1")
	if err != nil || last.ID != a1 {
		t.Fatalf("latest: %+v %v", last, err)
	}
	if _, err := s.LatestAnswer(ctx, "s-9"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no answer: %v", err)
	}
	if u, _ := s.Undone(ctx, "c1"); u {
		t.Fatal("undone before any undo")
	}
	add(AuditEntry{Action: "undo", Kind: KindUndo, Checkpoint: "c1", Outcome: "failed: x"})
	if u, _ := s.Undone(ctx, "c1"); u {
		t.Fatal("a failed undo counts")
	}
	add(AuditEntry{Action: "undo", Kind: KindUndo, Checkpoint: "c1", Outcome: "ok"})
	if u, _ := s.Undone(ctx, "c1"); !u {
		t.Fatal("undo not seen")
	}
	if e, err := s.AuditEntry(ctx, a1); err != nil || e.SessionID != "s-1" {
		t.Fatalf("entry: %+v %v", e, err)
	}
	if _, err := s.AuditEntry(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing entry: %v", err)
	}
}
