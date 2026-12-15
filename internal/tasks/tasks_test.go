package tasks

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/events"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// fakeSessions keeps sessions in memory.
type fakeSessions struct {
	mu       sync.Mutex
	max      int
	n        int
	sess     map[string]store.Session
	attn     map[string]attn
	sent     map[string][]string
	summary  map[string]string
	trashed  []string
	peak     int
	failNext error
	// gate, when set, holds Create until it is closed.
	gate chan struct{}
	// leftovers: uncommitted work in every session; commits: messages used.
	leftovers bool
	commits   []string
	commitErr error
	sendErr   error
}

func (f *fakeSessions) Stop(_ context.Context, id string) error {
	f.setStatus(id, store.StatusStopped)
	return nil
}

func (f *fakeSessions) Commit(_ context.Context, id, msg string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.commitErr != nil {
		return false, f.commitErr
	}
	if !f.leftovers {
		return false, nil
	}
	f.commits = append(f.commits, msg)
	return true, nil
}

func (f *fakeSessions) PRDraft(context.Context, string) (string, string, error) {
	return "Fix the login bug", "- Fix the login bug", nil
}

type attn struct {
	state string
	at    time.Time
}

func newFakeSessions(max int) *fakeSessions {
	return &fakeSessions{max: max, sess: map[string]store.Session{}, attn: map[string]attn{},
		sent: map[string][]string{}, summary: map[string]string{}}
}

func (f *fakeSessions) active() int {
	n := 0
	for _, x := range f.sess {
		if x.Status == store.StatusRunning || x.Status == store.StatusCreating || x.Status == store.StatusPaused {
			n++
		}
	}
	return n
}

func (f *fakeSessions) Create(_ context.Context, t store.Task) (store.Session, error) {
	f.mu.Lock()
	if err := f.failNext; err != nil {
		f.failNext = nil
		f.mu.Unlock()
		return store.Session{}, err
	}
	if f.active() >= f.max {
		f.mu.Unlock()
		return store.Session{}, fmt.Errorf("%w: full", session.ErrLimit)
	}
	f.n++
	x := store.Session{ID: fmt.Sprintf("s-%d", f.n), Name: fmt.Sprintf("api-%d", f.n), ProjectID: t.ProjectID, CLI: t.CLI,
		Status: store.StatusCreating, Branch: fmt.Sprintf("brine/api-%d", f.n), CreatedBy: session.CreatedByTask}
	f.sess[x.ID] = x
	f.peak = max(f.peak, f.active())
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	f.mu.Lock()
	x.Status = store.StatusRunning
	f.sess[x.ID] = x
	f.mu.Unlock()
	return x, nil
}

func (f *fakeSessions) Prepare(context.Context, string) error { return nil }

func (f *fakeSessions) Send(_ context.Context, id, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sendErr != nil {
		return f.sendErr
	}
	f.sent[id] = append(f.sent[id], text)
	return nil
}

func (f *fakeSessions) Attention(id string) (string, time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.attn[id]
	return a.state, a.at
}

func (f *fakeSessions) setAttn(id, state string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.attn[id] = attn{state, at}
}

func (f *fakeSessions) Session(_ context.Context, id string) (store.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	x, ok := f.sess[id]
	if !ok {
		return x, store.ErrNotFound
	}
	return x, nil
}

func (f *fakeSessions) Slots(context.Context) (int, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active(), f.max, nil
}

func (f *fakeSessions) Summary(_ context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.summary[id], nil
}

func (f *fakeSessions) Trash(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	x, ok := f.sess[id]
	if !ok {
		return store.ErrNotFound
	}
	x.Status = store.StatusTrashed
	f.sess[id] = x
	f.trashed = append(f.trashed, id)
	return nil
}

func (f *fakeSessions) setStatus(id, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	x := f.sess[id]
	x.Status = status
	f.sess[id] = x
}

type recorder struct {
	mu  sync.Mutex
	got []Event
}

func (r *recorder) Publish(typ string, data any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if typ == EventTaskChanged {
		r.got = append(r.got, data.(Event))
	}
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.AddProject(context.Background(), store.Project{ID: "p-1", Name: "api", HostPath: "/src/api", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return st
}

func newScheduler(t *testing.T, max int) (*Scheduler, *fakeSessions, *recorder) {
	t.Helper()
	f := newFakeSessions(max)
	r := &recorder{}
	return &Scheduler{St: newTestStore(t), S: f, Events: pubFunc(r.Publish)}, f, r
}

type pubFunc func(string, any)

func (p pubFunc) Publish(typ string, data any) events.Event {
	p(typ, data)
	return events.Event{Type: typ, Data: data}
}

func tick(s *Scheduler) {
	s.Tick(context.Background())
	s.Wait()
}

func queue(t *testing.T, s *Scheduler, prompt string) store.Task {
	t.Helper()
	x, err := s.Queue(context.Background(), QueueRequest{Project: "api", Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func get(t *testing.T, s *Scheduler, id string) store.Task {
	t.Helper()
	x, err := s.St.Task(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func count(t *testing.T, s *Scheduler, status string) int {
	t.Helper()
	l, err := s.St.Tasks(context.Background(), status)
	if err != nil {
		t.Fatal(err)
	}
	return len(l)
}

func TestQueueBadInput(t *testing.T) {
	s, _, _ := newScheduler(t, 3)
	ctx := context.Background()
	for _, r := range []QueueRequest{
		{Project: "api", Prompt: "  "},
		{Project: "nope", Prompt: "x"},
		{Project: "api", Prompt: "x", CLI: "vim"},
		{Project: "api", Prompt: "x", CLI: "shell"},
		{Project: "api", Prompt: "x", CLI: "local"},
		{Project: "api", Prompt: "x", TimeoutMin: -1},
		{Project: "api", Prompt: "x", TimeoutMin: 100000},
		{Project: "api", Prompt: "x", Title: "two\nlines"},
	} {
		if _, err := s.Queue(ctx, r); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	x, err := s.Queue(ctx, QueueRequest{Project: "api", Prompt: "Fix it\nplease"})
	if err != nil || x.CLI != DefaultCLI || x.Title != "Fix it" || x.Status != store.TaskQueued {
		t.Fatalf("%+v, %v", x, err)
	}
}

func TestCapIsRespected(t *testing.T) {
	s, f, _ := newScheduler(t, 3)
	for i := range 10 {
		queue(t, s, fmt.Sprintf("task %d", i))
	}
	for range 3 {
		tick(s)
	}
	if n := count(t, s, store.TaskRunning); n != 3 {
		t.Fatalf("running = %d", n)
	}
	if n := count(t, s, store.TaskQueued); n != 7 {
		t.Fatalf("queued = %d", n)
	}
	// Finish the tasks one by one: never more than three at once.
	for round := 0; round < 10; round++ {
		running, _ := s.St.Tasks(context.Background(), store.TaskRunning)
		if len(running) == 0 {
			break
		}
		x := running[0]
		f.setAttn(x.SessionID, session.AttentionDone, time.Now().Add(time.Second))
		tick(s)
		f.setStatus(x.SessionID, store.StatusTrashed) // approved or discarded
		tick(s)
	}
	if f.peak > 3 {
		t.Fatalf("peak = %d sessions", f.peak)
	}
	if n := count(t, s, store.TaskReview); n != 10 {
		t.Fatalf("review = %d", n)
	}
}

func TestCapCountsStartsInFlight(t *testing.T) {
	s, f, _ := newScheduler(t, 2)
	f.gate = make(chan struct{})
	for i := range 5 {
		queue(t, s, fmt.Sprintf("task %d", i))
	}
	// Two creations block; ticks meanwhile must not start more.
	s.Tick(context.Background())
	s.Tick(context.Background())
	s.Tick(context.Background())
	close(f.gate)
	s.Wait()
	if f.peak > 2 || count(t, s, store.TaskRunning) != 2 {
		t.Fatalf("peak %d, running %d", f.peak, count(t, s, store.TaskRunning))
	}
}

func TestQueuedStartsWhenSlotFrees(t *testing.T) {
	s, f, _ := newScheduler(t, 1)
	a := queue(t, s, "first")
	b := queue(t, s, "second")
	tick(s)
	if get(t, s, a.ID).Status != store.TaskRunning || get(t, s, b.ID).Status != store.TaskQueued {
		t.Fatal("first should run, second wait")
	}
	tick(s)
	if get(t, s, b.ID).Status != store.TaskQueued {
		t.Fatal("second started without a slot")
	}
	f.setStatus(get(t, s, a.ID).SessionID, store.StatusStopped)
	tick(s)
	bt := get(t, s, b.ID)
	if bt.Status != store.TaskRunning || bt.SessionID == "" {
		t.Fatalf("second: %+v", bt)
	}
	if at := get(t, s, a.ID); at.Status != store.TaskFailed || !strings.Contains(at.Error, "stopped") {
		t.Fatalf("first: %+v", at)
	}
}

func TestPromptSentWithPreamble(t *testing.T) {
	s, f, _ := newScheduler(t, 3)
	x := queue(t, s, "Add a health check")
	tick(s)
	x = get(t, s, x.ID)
	sent := f.sent[x.SessionID]
	if len(sent) != 1 || !strings.HasPrefix(sent[0], Preamble) || !strings.HasSuffix(sent[0], "Add a health check") {
		t.Fatalf("sent %q", sent)
	}
	if !strings.Contains(Preamble, ".brine/summary.md") || !strings.Contains(Preamble, "/workspace") {
		t.Fatal("preamble lost its rules")
	}
}

func TestDoneGoesToReview(t *testing.T) {
	s, f, r := newScheduler(t, 3)
	x := queue(t, s, "do it")
	tick(s)
	x = get(t, s, x.ID)
	// The CLI's idle state from before the prompt does not count.
	f.setAttn(x.SessionID, session.AttentionDone, x.UpdatedAt.Add(-time.Second))
	tick(s)
	if get(t, s, x.ID).Status != store.TaskRunning {
		t.Fatal("stale done taken for the end")
	}
	f.summary[x.SessionID] = "Did it."
	f.setAttn(x.SessionID, session.AttentionDone, time.Now().Add(time.Second))
	tick(s)
	got := get(t, s, x.ID)
	if got.Status != store.TaskReview || got.Summary != "Did it." || got.FinishedAt == nil {
		t.Fatalf("%+v", got)
	}
	last := r.got[len(r.got)-1]
	if last.ID != x.ID || last.Status != store.TaskReview || last.From != store.TaskRunning {
		t.Fatalf("event %+v", last)
	}
}

func TestWaitingNeedsYou(t *testing.T) {
	s, f, _ := newScheduler(t, 3)
	x := queue(t, s, "do it")
	tick(s)
	x = get(t, s, x.ID)
	f.setAttn(x.SessionID, session.AttentionWaiting, time.Now().Add(time.Second))
	tick(s)
	got := get(t, s, x.ID)
	if got.Status != store.TaskNeedsYou {
		t.Fatalf("%+v", got)
	}
	// The user answers in the session: back to running, then done.
	f.setAttn(x.SessionID, session.AttentionWorking, time.Now().Add(2*time.Second))
	tick(s)
	if got := get(t, s, x.ID); got.Status != store.TaskRunning {
		t.Fatalf("%+v", got)
	}
	f.setAttn(x.SessionID, session.AttentionDone, time.Now().Add(3*time.Second))
	tick(s)
	if got := get(t, s, x.ID); got.Status != store.TaskReview {
		t.Fatalf("%+v", got)
	}
}

func TestTimeout(t *testing.T) {
	s, f, _ := newScheduler(t, 3)
	x, err := s.Queue(context.Background(), QueueRequest{Project: "api", Prompt: "slow", TimeoutMin: 5})
	if err != nil {
		t.Fatal(err)
	}
	tick(s)
	x = get(t, s, x.ID)
	f.setAttn(x.SessionID, session.AttentionWorking, time.Now())
	s.Now = func() time.Time { return x.UpdatedAt.Add(4 * time.Minute) }
	tick(s)
	if get(t, s, x.ID).Status != store.TaskRunning {
		t.Fatal("timed out early")
	}
	s.Now = func() time.Time { return x.UpdatedAt.Add(6 * time.Minute) }
	tick(s)
	got := get(t, s, x.ID)
	if got.Status != store.TaskNeedsYou || got.Error != TimedOut {
		t.Fatalf("%+v", got)
	}
	// Still working (every tool use says so): it stays with the user...
	f.setAttn(x.SessionID, session.AttentionWorking, time.Now().Add(time.Minute))
	tick(s)
	if get(t, s, x.ID).Status != store.TaskNeedsYou {
		t.Fatal("a timed-out task went back to running on its own")
	}
	// ...until it finishes.
	f.setAttn(x.SessionID, session.AttentionDone, time.Now().Add(2*time.Minute))
	tick(s)
	if got := get(t, s, x.ID); got.Status != store.TaskReview || got.Error != "" {
		t.Fatalf("%+v", got)
	}
}

func TestRestartResumes(t *testing.T) {
	s, f, _ := newScheduler(t, 1)
	a := queue(t, s, "first")
	b := queue(t, s, "second")
	tick(s)
	a = get(t, s, a.ID)
	// The daemon restarts: a new scheduler on the same store and sessions.
	s2 := &Scheduler{St: s.St, S: f}
	f.setAttn(a.SessionID, session.AttentionDone, time.Now().Add(time.Second))
	tick(s2)
	if got := get(t, s2, a.ID); got.Status != store.TaskReview {
		t.Fatalf("running task not resumed: %+v", got)
	}
	f.setStatus(a.SessionID, store.StatusTrashed)
	tick(s2)
	if got := get(t, s2, b.ID); got.Status != store.TaskRunning {
		t.Fatalf("queued task not picked up: %+v", got)
	}
}

func TestStartFailures(t *testing.T) {
	s, f, _ := newScheduler(t, 3)
	f.failNext = errors.New("no image")
	x := queue(t, s, "x")
	tick(s)
	if got := get(t, s, x.ID); got.Status != store.TaskFailed || !strings.Contains(got.Error, "no image") {
		t.Fatalf("%+v", got)
	}
	// A slot taken in between (ErrLimit) leaves the task queued.
	f.failNext = fmt.Errorf("%w: full", session.ErrLimit)
	y := queue(t, s, "y")
	tick(s)
	if got := get(t, s, y.ID); got.Status != store.TaskQueued {
		t.Fatalf("%+v", got)
	}
	tick(s)
	if got := get(t, s, y.ID); got.Status != store.TaskRunning {
		t.Fatalf("%+v", got)
	}
}

func TestSessionGone(t *testing.T) {
	s, f, _ := newScheduler(t, 3)
	x := queue(t, s, "x")
	tick(s)
	x = get(t, s, x.ID)
	f.mu.Lock()
	delete(f.sess, x.SessionID)
	f.mu.Unlock()
	tick(s)
	if got := get(t, s, x.ID); got.Status != store.TaskFailed || got.Error == "" {
		t.Fatalf("%+v", got)
	}
}
