package tasks

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

type published struct {
	session     string
	direct      bool
	title, body string
	tag         string
}

type fakePublisher struct {
	calls []published
	err   error
}

func (p *fakePublisher) Publish(_ context.Context, x store.Session, o PublishOptions) (string, error) {
	if p.err != nil {
		return "", p.err
	}
	p.calls = append(p.calls, published{x.ID, o.Direct, o.Title, o.Body, o.Tag})
	if o.Direct {
		return "", nil
	}
	return "https://github.com/o/r/pull/7", nil
}

// inReview queues a task and brings it to review with a summary.
func inReview(t *testing.T, s *Scheduler, f *fakeSessions) store.Task {
	t.Helper()
	x := queue(t, s, "Fix the login bug\nwith a test")
	tick(s)
	x = get(t, s, x.ID)
	f.summary[x.SessionID] = "Fixed it. Left out: the docs."
	f.setAttn(x.SessionID, session.AttentionDone, x.UpdatedAt.Add(time.Millisecond))
	time.Sleep(3 * time.Millisecond)
	tick(s)
	time.Sleep(3 * time.Millisecond)
	x = get(t, s, x.ID)
	if x.Status != store.TaskReview {
		t.Fatalf("not in review: %+v", x)
	}
	return x
}

func withPublisher(s *Scheduler) (*fakePublisher, *[]store.AuditEntry) {
	p := &fakePublisher{}
	var audit []store.AuditEntry
	s.Publisher = p
	s.Audit = func(_ context.Context, e store.AuditEntry) { audit = append(audit, e) }
	return p, &audit
}

func TestApproveOpensPR(t *testing.T) {
	s, f, _ := newScheduler(t, 3)
	p, audit := withPublisher(s)
	f.leftovers = true
	x := inReview(t, s, f)
	got, err := s.Approve(context.Background(), x.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.TaskApproved || got.PRURL != "https://github.com/o/r/pull/7" {
		t.Fatalf("%+v", got)
	}
	if len(f.commits) != 1 || f.commits[0] != "Fix the login bug" {
		t.Fatalf("leftovers not committed with the title: %q", f.commits)
	}
	if len(p.calls) != 1 || p.calls[0].direct || p.calls[0].title != "Fix the login bug" || p.calls[0].body != "Fixed it. Left out: the docs." {
		t.Fatalf("publish: %+v", p.calls)
	}
	if xs, _ := f.Session(context.Background(), x.SessionID); xs.Status != store.StatusStopped {
		t.Fatalf("session after approve: %s", xs.Status)
	}
	if len(*audit) != 1 || (*audit)[0].Action != "approve_task" || !strings.HasPrefix((*audit)[0].Outcome, "ok") {
		t.Fatalf("audit: %+v", *audit)
	}
	if _, err := s.Approve(context.Background(), x.ID, "web"); !errors.Is(err, ErrConflict) {
		t.Fatalf("approved twice: %v", err)
	}
}

func TestApproveDirectOnlyWithSetting(t *testing.T) {
	ctx := context.Background()
	s, f, _ := newScheduler(t, 3)
	p, _ := withPublisher(s)
	if s.PushDefault(ctx, "p-1") {
		t.Fatal("direct push is on by default")
	}
	if err := s.SetPushDefault(ctx, "p-1", true); err != nil {
		t.Fatal(err)
	}
	x := inReview(t, s, f)
	got, err := s.Approve(ctx, x.ID, "web")
	if err != nil || got.Status != store.TaskApproved || got.PRURL != "" {
		t.Fatalf("%+v, %v", got, err)
	}
	if len(p.calls) != 1 || !p.calls[0].direct || len(f.commits) != 0 {
		t.Fatalf("publish %+v commits %q", p.calls, f.commits)
	}
	_ = s.SetPushDefault(ctx, "p-1", false)
	if s.PushDefault(ctx, "p-1") {
		t.Fatal("could not turn it off")
	}
}

func TestApproveFailureStaysInReview(t *testing.T) {
	ctx := context.Background()
	s, f, _ := newScheduler(t, 3)
	p, _ := withPublisher(s)
	x := inReview(t, s, f)
	p.err = errors.New("GitHub is not connected")
	got, err := s.Approve(ctx, x.ID, "web")
	if !errors.Is(err, ErrConflict) || got.Status != store.TaskReview || !strings.Contains(got.Error, "GitHub") {
		t.Fatalf("%+v, %v", got, err)
	}
	f.commitErr = errors.New("disk full")
	p.err = nil
	if _, err := s.Approve(ctx, x.ID, "web"); err == nil || len(p.calls) != 0 {
		t.Fatalf("published after a failed commit: %v", err)
	}
	f.commitErr = nil
	if got, err := s.Approve(ctx, x.ID, "web"); err != nil || got.Status != store.TaskApproved || got.Error != "" {
		t.Fatalf("retry: %+v, %v", got, err)
	}
	// Only a task in review can be approved.
	y := queue(t, s, "other")
	if _, err := s.Approve(ctx, y.ID, "web"); !errors.Is(err, ErrConflict) {
		t.Fatalf("approved a queued task: %v", err)
	}
	s.Publisher = nil
	if _, err := s.Approve(ctx, "t-nope", "web"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing task: %v", err)
	}
}

func TestAskChanges(t *testing.T) {
	ctx := context.Background()
	s, f, _ := newScheduler(t, 3)
	withPublisher(s)
	x := inReview(t, s, f)
	if _, err := s.AskChanges(ctx, x.ID, "   ", "web"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("empty text: %v", err)
	}
	got, err := s.AskChanges(ctx, x.ID, "Also update the docs.", "web")
	if err != nil || got.Status != store.TaskRunning || got.SessionID != x.SessionID {
		t.Fatalf("%+v, %v", got, err)
	}
	sent := f.sent[x.SessionID]
	if len(sent) != 2 || !strings.HasPrefix(sent[1], "Also update the docs.") || !strings.Contains(sent[1], ChangesNote) {
		t.Fatalf("sent %q", sent)
	}
	// The old "done" does not count; a new one brings it back to review.
	tick(s)
	if get(t, s, x.ID).Status != store.TaskRunning {
		t.Fatal("old done counted")
	}
	f.summary[x.SessionID] = "Docs too."
	f.setAttn(x.SessionID, session.AttentionDone, time.Now().Add(time.Minute))
	tick(s)
	if got := get(t, s, x.ID); got.Status != store.TaskReview || got.Summary != "Docs too." {
		t.Fatalf("%+v", got)
	}
	// A send that fails puts the task back where it was.
	f.sendErr = errors.New("tmux gone")
	if got, err := s.AskChanges(ctx, x.ID, "more", "web"); err == nil || got.Status != store.TaskReview || got.Error == "" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestDiscard(t *testing.T) {
	ctx := context.Background()
	s, f, _ := newScheduler(t, 1)
	withPublisher(s)
	x := inReview(t, s, f)
	q := queue(t, s, "waiting for a slot")
	got, err := s.Discard(ctx, x.ID, "web")
	if err != nil || got.Status != store.TaskDiscarded {
		t.Fatalf("%+v, %v", got, err)
	}
	if len(f.trashed) != 1 || f.trashed[0] != x.SessionID {
		t.Fatalf("trashed %q", f.trashed)
	}
	if _, err := s.Discard(ctx, x.ID, "web"); !errors.Is(err, ErrConflict) {
		t.Fatalf("discarded twice: %v", err)
	}
	// The freed slot goes to the queued task.
	tick(s)
	if got := get(t, s, q.ID); got.Status != store.TaskRunning {
		t.Fatalf("%+v", got)
	}
	// A queued task has no session to trash.
	r := queue(t, s, "never mind")
	if got, err := s.Discard(ctx, r.ID, "web"); err != nil || got.Status != store.TaskDiscarded {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestBusyTaskRefusesActions(t *testing.T) {
	s, f, _ := newScheduler(t, 3)
	withPublisher(s)
	x := inReview(t, s, f)
	if !s.hold(x.ID) {
		t.Fatal("hold")
	}
	defer s.release(x.ID)
	if _, err := s.Discard(context.Background(), x.ID, "web"); !errors.Is(err, ErrConflict) {
		t.Fatalf("%v", err)
	}
}

type fakeImporter struct {
	refuse  error
	imports [][]string
	fresh   []bool
}

func (f *fakeImporter) Check(context.Context, string, []string) error { return f.refuse }

func (f *fakeImporter) Import(_ context.Context, _ store.Session, b []string, fresh bool) (orch.Imported, error) {
	f.imports, f.fresh = append(f.imports, b), append(f.fresh, fresh)
	return orch.Imported{Default: "main", Tags: []string{"v0.1.11", "v0.1.9"}}, nil
}

// "Merge these, push to main, release": one task, one approval.
func TestMergeAndRelease(t *testing.T) {
	ctx := context.Background()
	s, f, _ := newScheduler(t, 3)
	p, _ := withPublisher(s)
	req := QueueRequest{Project: "api", Prompt: "Put it together", Branches: []string{"brine/memory", "docs"}, Release: "minor"}
	if _, err := s.Queue(ctx, req); !errors.Is(err, ErrConflict) {
		t.Fatalf("queued without an importer: %v", err)
	}
	im := &fakeImporter{refuse: ErrConflict}
	s.Importer = im
	if _, err := s.Queue(ctx, req); !errors.Is(err, ErrConflict) {
		t.Fatalf("a busy branch was queued: %v", err)
	}
	im.refuse = nil
	bad := req
	bad.Release = "latest"
	if _, err := s.Queue(ctx, bad); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad release: %v", err)
	}
	x, err := s.Queue(ctx, req)
	if err != nil || !x.ToDefault {
		t.Fatalf("%+v %v", x, err)
	}
	tick(s)
	x = get(t, s, x.ID)
	if x.Status != store.TaskRunning || x.Release != "v0.2.0" || len(x.Branches) != 2 || len(im.imports) != 1 || !im.fresh[0] {
		t.Fatalf("started: %+v %+v", x, im)
	}
	if sent := f.sent[x.SessionID][0]; !strings.Contains(sent, "- from/memory\n- from/docs\n") || !strings.Contains(sent, "Put it together") {
		t.Fatalf("prompt: %s", sent)
	}
	f.setAttn(x.SessionID, session.AttentionDone, x.UpdatedAt.Add(time.Millisecond))
	tick(s)
	if _, err := s.AskChanges(ctx, x.ID, "again", "web"); err != nil {
		t.Fatal(err)
	}
	if len(im.imports) != 2 || im.fresh[1] || im.imports[1] != nil {
		t.Fatalf("the default branch was not refreshed: %+v", im)
	}
	x = get(t, s, x.ID)
	f.setAttn(x.SessionID, session.AttentionDone, x.UpdatedAt.Add(time.Millisecond))
	tick(s)
	if _, err := s.Approve(ctx, x.ID, "web"); err != nil {
		t.Fatal(err)
	}
	if len(p.calls) != 1 || !p.calls[0].direct || p.calls[0].tag != "v0.2.0" {
		t.Fatalf("publish: %+v", p.calls)
	}
}
