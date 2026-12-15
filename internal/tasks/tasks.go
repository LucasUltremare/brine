// Package tasks runs Brine's tasks: a prompt sent to a sealed session that
// comes back as a summary and a diff to review. The scheduler starts queued
// tasks while sessions are under the cap, watches the CLI's attention to
// tell when a task is done or needs the user, and picks everything back up
// after a daemon restart (the store is the only state that matters).
package tasks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/LucasUltremare/brine/internal/events"
	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// EventTaskChanged fires on every change to a task. Data: Event.
const EventTaskChanged = "task.changed"

// Event is the data of EventTaskChanged: the task as it is now, and the
// status it had before ("" for a new task).
type Event struct {
	store.Task
	From string `json:"from,omitempty"`
}

// Errors surfaced to API clients (they wrap the session package's, so the
// API maps them to the same HTTP codes).
var (
	ErrBadRequest = session.ErrBadRequest
	ErrConflict   = session.ErrConflict
)

// TimedOut is the error kept on a task that ran past its time limit.
const TimedOut = "timed out"

// Preamble goes before every task's prompt.
const Preamble = `You are running as a Brine task: nobody is watching, and your work will be reviewed when you finish.
- Work only inside /workspace.
- Commit your work as you go, with clear commit messages.
- When you are done, write a short summary to .brine/summary.md (create the folder if needed): what you did, what you left out, and anything you are unsure about. Do not commit that file.

The task:`

// Prompt is the text sent to a task's CLI.
func Prompt(task string) string { return Preamble + "\n\n" + strings.TrimSpace(task) }

// importNote tells the CLI what was brought into its clone.
func importNote(t store.Task, def string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n\nYour branch starts at github/%s, the latest %s on GitHub.", def, def)
	if len(t.Branches) > 0 {
		b.WriteString(" These branches are in this clone, to be merged into yours:\n")
		for _, n := range t.Branches {
			b.WriteString("- from/" + sourceName(n) + "\n")
		}
		b.WriteString("Merge them one at a time with git merge. Resolve conflicts so that what each side meant still works, and say in the summary which conflicts there were.")
	}
	b.WriteString(" Run the project's checks (build, tests, formatting) and fix what fails. Do not push and do not create tags: Brine does that when the user approves.")
	return b.String()
}

// Importer brings other branches, and the latest default branch, into a
// task's clone.
type Importer interface {
	// Check refuses branches that cannot be merged now, when a task is queued.
	Check(ctx context.Context, projectID string, branches []string) error
	// Import brings them into the session; fresh starts its branch at the
	// default one.
	Import(ctx context.Context, x store.Session, branches []string, fresh bool) (orch.Imported, error)
}

// imports reports whether a task needs the Importer.
func imports(t store.Task) bool { return t.ToDefault || len(t.Branches) > 0 }

// Sessions is what the scheduler needs from sessions (ManagerSessions in
// the daemon, a fake in tests).
type Sessions interface {
	// Create starts a session for the task and waits until its CLI is ready.
	Create(ctx context.Context, t store.Task) (store.Session, error)
	// Prepare readies the session's clone (.brine/ is never committed).
	Prepare(ctx context.Context, sessionID string) error
	// Send types text into the session's CLI and presses Enter.
	Send(ctx context.Context, sessionID, text string) error
	// Attention is the CLI's state and when it changed ("" when unknown).
	Attention(sessionID string) (string, time.Time)
	// Session reads a session; store.ErrNotFound once it is deleted.
	Session(ctx context.Context, id string) (store.Session, error)
	// Slots reports the active sessions and the cap.
	Slots(ctx context.Context) (active, max int, err error)
	// Summary reads the summary the CLI wrote ("" when none).
	Summary(ctx context.Context, sessionID string) (string, error)
	// Trash moves the session to the trash.
	Trash(ctx context.Context, sessionID string) error
	// Stop stops the session's container (its clone and branch stay).
	Stop(ctx context.Context, sessionID string) error
	// Commit commits what the CLI left uncommitted; false when nothing was.
	Commit(ctx context.Context, sessionID, message string) (bool, error)
	// PRDraft suggests a pull request title and body from the commits.
	PRDraft(ctx context.Context, sessionID string) (title, body string, err error)
}

// Memory is what tasks tell Brine's memory (docs/memory-design.md). The
// daemon connects it to internal/memory; this package does not import it.
type Memory interface {
	// TaskReviewed: the task came back for review with its summary.
	TaskReviewed(ctx context.Context, t store.Task, summary string)
	// TaskDiscarded: the work is not kept, nor is its memory.
	TaskDiscarded(ctx context.Context, t store.Task)
	// TaskBrief is what the project's memory tells a starting task ("" for
	// nothing).
	TaskBrief(ctx context.Context, t store.Task, sessionID string) string
}

// Scheduler is safe for concurrent use.
type Scheduler struct {
	St     *store.Store
	S      Sessions
	Events events.Publisher
	Log    *slog.Logger
	// Publisher publishes approved tasks (nil: Approve is refused).
	Publisher Publisher
	// Importer serves tasks that merge branches or land on the default branch
	// (nil: those are refused).
	Importer Importer
	// Audit records the user's actions on tasks (nil: not recorded).
	Audit func(ctx context.Context, e store.AuditEntry)
	// Memory remembers finished tasks (nil: memory is absent or off, and
	// nothing happens).
	Memory Memory
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time

	mu       sync.Mutex
	starting map[string]bool // task ids being started
	busy     map[string]bool // task ids an action holds (approve, discard...)
	wg       sync.WaitGroup
	wake     chan struct{}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Scheduler) warn(msg string, args ...any) {
	if s.Log != nil {
		s.Log.Warn(msg, args...)
	}
}

func (s *Scheduler) emit(t store.Task, from string) {
	if s.Events != nil {
		s.Events.Publish(EventTaskChanged, Event{Task: t, From: from})
	}
}

// update moves a task and announces the change.
func (s *Scheduler) update(ctx context.Context, id, status string, c store.TaskChange, from ...string) (store.Task, error) {
	before, err := s.St.Task(ctx, id)
	if err != nil {
		return before, err
	}
	t, err := s.St.UpdateTask(ctx, id, status, c, from...)
	if err != nil {
		return t, err
	}
	s.emit(t, before.Status)
	return t, nil
}

// QueueRequest asks for a new task.
type QueueRequest struct {
	Project    string `json:"project"`
	Prompt     string `json:"prompt"`
	CLI        string `json:"cli,omitempty"`
	Title      string `json:"title,omitempty"`
	TimeoutMin int    `json:"timeout_min,omitempty"`
	// Branches to merge: sessions of the project, or branches on GitHub.
	Branches []string `json:"branches,omitempty"`
	// ToDefault: Approve pushes to the default branch, not a pull request.
	ToDefault bool `json:"to_default,omitempty"`
	// Release: Approve also creates this tag (v1.2.3, or patch, minor or
	// major from the latest one). Implies ToDefault.
	Release string `json:"release,omitempty"`
}

// BranchesMax bounds how many branches one task merges.
const BranchesMax = 20

// DefaultCLI runs a task that names none.
const DefaultCLI = "claude"

// Queue validates and stores a new task; the scheduler starts it when a
// session slot is free.
func (s *Scheduler) Queue(ctx context.Context, req QueueRequest) (store.Task, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return store.Task{}, fmt.Errorf("%w: the prompt is empty", ErrBadRequest)
	}
	if req.CLI == "" {
		req.CLI = DefaultCLI
	}
	if !session.CLIs[req.CLI] || req.CLI == "shell" {
		return store.Task{}, fmt.Errorf("%w: unknown cli %q", ErrBadRequest, req.CLI)
	}
	if req.CLI == session.CLILocal { // it needs a model, which tasks do not carry
		return store.Task{}, fmt.Errorf("%w: tasks cannot run on a local model yet", ErrBadRequest)
	}
	if req.Project == session.AgentProject {
		return store.Task{}, fmt.Errorf("%w: tasks cannot run in the Brine agent's own project", ErrBadRequest)
	}
	p, err := s.St.Project(ctx, req.Project)
	if errors.Is(err, store.ErrNotFound) {
		return store.Task{}, fmt.Errorf("%w: unknown project %q", ErrBadRequest, req.Project)
	} else if err != nil {
		return store.Task{}, err
	}
	if req.TimeoutMin < 0 {
		return store.Task{}, fmt.Errorf("%w: the time limit must be positive", ErrBadRequest)
	}
	title := strings.TrimSpace(req.Title)
	if strings.ContainsAny(title, "\r\n\x00") || len([]rune(title)) > store.TaskTitleMax {
		return store.Task{}, fmt.Errorf("%w: the title must be one line of at most %d characters", ErrBadRequest, store.TaskTitleMax)
	}
	nt := store.Task{ProjectID: p.ID, Title: title, Prompt: req.Prompt, CLI: req.CLI, TimeoutMin: req.TimeoutMin,
		Branches: req.Branches, ToDefault: req.ToDefault || req.Release != "", Release: req.Release}
	if req.Release != "" && !orch.ValidRelease(req.Release) {
		return store.Task{}, fmt.Errorf("%w: release must be a version like v1.2.3, or patch, minor or major", ErrBadRequest)
	}
	if len(req.Branches) > BranchesMax {
		return store.Task{}, fmt.Errorf("%w: at most %d branches", ErrBadRequest, BranchesMax)
	}
	for _, b := range req.Branches {
		if sourceName(b) == "" || strings.ContainsAny(b, "\r\n\x00") {
			return store.Task{}, fmt.Errorf("%w: bad branch name %q", ErrBadRequest, b)
		}
	}
	if imports(nt) {
		if s.Importer == nil {
			return store.Task{}, fmt.Errorf("%w: merging and releasing are not available", ErrConflict)
		}
		if err := s.Importer.Check(ctx, p.ID, req.Branches); err != nil {
			return store.Task{}, err
		}
	}
	t, err := s.St.AddTask(ctx, nt)
	if errors.Is(err, store.ErrInvalid) {
		return t, fmt.Errorf("%w: %v", ErrBadRequest, err)
	} else if err != nil {
		return t, err
	}
	s.emit(t, "")
	s.Wake()
	return t, nil
}

// Wake makes the scheduler look at the queue now.
func (s *Scheduler) Wake() {
	s.mu.Lock()
	ch := s.wake
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Run ticks every interval (and when woken) until ctx ends. Tasks left
// queued or running by a previous daemon are picked up on the first tick.
func (s *Scheduler) Run(ctx context.Context, every time.Duration) {
	s.mu.Lock()
	if s.wake == nil {
		s.wake = make(chan struct{}, 1)
	}
	ch := s.wake
	s.mu.Unlock()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			s.wg.Wait()
			return
		case <-t.C:
		case <-ch:
		}
	}
}

// Wait blocks until the tasks being started are started (tests).
func (s *Scheduler) Wait() { s.wg.Wait() }

// Tick watches the running tasks once, then starts queued ones while there
// are free session slots.
func (s *Scheduler) Tick(ctx context.Context) {
	live, err := s.St.Tasks(ctx, store.TaskRunning, store.TaskNeedsYou)
	if err != nil {
		s.warn("tasks: listing", "err", err)
		return
	}
	for _, t := range live {
		if !s.held(t.ID) {
			s.watch(ctx, t)
		}
	}
	s.startQueued(ctx)
}

// held reports whether an action or a start holds the task.
func (s *Scheduler) held(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy[id] || s.starting[id]
}

// hold marks a task busy for an action; false when something else holds it.
func (s *Scheduler) hold(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[id] || s.starting[id] {
		return false
	}
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	s.busy[id] = true
	return true
}

func (s *Scheduler) release(id string) {
	s.mu.Lock()
	delete(s.busy, id)
	s.mu.Unlock()
}

// startQueued starts the oldest queued tasks that fit under the cap.
func (s *Scheduler) startQueued(ctx context.Context) {
	queued, err := s.St.Tasks(ctx, store.TaskQueued)
	if err != nil || len(queued) == 0 {
		return
	}
	active, max, err := s.S.Slots(ctx)
	if err != nil {
		s.warn("tasks: counting sessions", "err", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.starting == nil {
		s.starting = map[string]bool{}
	}
	// A start in flight may not have reserved its session yet: count it.
	free := max - active - len(s.starting)
	for _, t := range queued {
		if free <= 0 {
			return
		}
		if s.starting[t.ID] || s.busy[t.ID] {
			continue
		}
		s.starting[t.ID] = true
		free--
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.start(context.WithoutCancel(ctx), t)
			s.mu.Lock()
			delete(s.starting, t.ID)
			s.mu.Unlock()
		}()
	}
}

// start creates the task's session and sends the prompt. A full house
// (another session took the slot) leaves the task queued.
func (s *Scheduler) start(ctx context.Context, t store.Task) {
	x, err := s.S.Create(ctx, t)
	if errors.Is(err, session.ErrLimit) {
		return
	}
	if err != nil {
		_, _ = s.update(ctx, t.ID, store.TaskFailed, store.TaskChange{SessionID: store.Str(x.ID), Error: store.Str("starting the session: " + err.Error())}, store.TaskQueued)
		return
	}
	// The task may have been discarded while its session was being made.
	if cur, err := s.St.Task(ctx, t.ID); err != nil || cur.Status != store.TaskQueued {
		_ = s.S.Trash(ctx, x.ID)
		return
	}
	fail := func(stage string, err error) {
		_, _ = s.update(ctx, t.ID, store.TaskFailed, store.TaskChange{Error: store.Str(stage + ": " + err.Error())})
	}
	if err := s.S.Prepare(ctx, x.ID); err != nil {
		_, _ = s.update(ctx, t.ID, store.TaskFailed, store.TaskChange{SessionID: store.Str(x.ID), Error: store.Str("preparing the session: " + err.Error())}, store.TaskQueued)
		return
	}
	prompt := Prompt(t.Prompt)
	change := store.TaskChange{SessionID: store.Str(x.ID), Error: store.Str("")}
	if imports(t) {
		got, tag, err := s.bringIn(ctx, x, t)
		if err != nil {
			_, _ = s.update(ctx, t.ID, store.TaskFailed, store.TaskChange{SessionID: store.Str(x.ID), Error: store.Str(err.Error())}, store.TaskQueued)
			return
		}
		prompt += importNote(t, got.Default)
		change.Release = store.Str(tag)
	}
	if s.Memory != nil {
		if b := s.Memory.TaskBrief(ctx, t, x.ID); b != "" {
			prompt += "\n\nWhat Brine remembers about this project, from earlier sessions:\n" + b
		}
	}
	// Running first, then the prompt: only attention changes after this
	// moment count, so the CLI's idle state at start is not taken for "done".
	if _, err := s.update(ctx, t.ID, store.TaskRunning, change, store.TaskQueued); err != nil {
		_ = s.S.Trash(ctx, x.ID)
		return
	}
	if err := s.S.Send(ctx, x.ID, prompt); err != nil {
		fail("sending the prompt", err)
	}
}

// bringIn imports a task's branches into its new session and settles the
// release's tag ("" for none).
func (s *Scheduler) bringIn(ctx context.Context, x store.Session, t store.Task) (orch.Imported, string, error) {
	if s.Importer == nil {
		return orch.Imported{}, "", errors.New("merging and releasing are not available")
	}
	got, err := s.Importer.Import(ctx, x, t.Branches, true)
	if err != nil || t.Release == "" {
		return got, "", err
	}
	tag, err := orch.NextRelease(t.Release, got.Tags)
	return got, tag, err
}

// watch moves one running or waiting task on from its session's state.
// The task's updated_at is when it entered its status; only attention
// changes after it count.
func (s *Scheduler) watch(ctx context.Context, t store.Task) {
	x, err := s.S.Session(ctx, t.SessionID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		_, _ = s.update(ctx, t.ID, store.TaskFailed, store.TaskChange{Error: store.Str("the session is gone")}, t.Status)
		return
	case err != nil:
		return
	case x.Status == store.StatusPaused || x.Status == store.StatusCreating:
		return
	case x.Status != store.StatusRunning:
		msg := "the session is " + x.Status
		if x.Error != "" {
			msg += ": " + x.Error
		}
		_, _ = s.update(ctx, t.ID, store.TaskFailed, store.TaskChange{Error: store.Str(msg)}, t.Status)
		return
	}
	state, at := s.S.Attention(x.ID)
	fresh := at.After(t.UpdatedAt)
	switch {
	case state == session.AttentionDone && fresh:
		s.toReview(ctx, t)
	case t.Status == store.TaskRunning && state == session.AttentionWaiting && fresh:
		_, _ = s.update(ctx, t.ID, store.TaskNeedsYou, store.TaskChange{}, store.TaskRunning)
	case t.Status == store.TaskRunning && s.now().Sub(t.UpdatedAt) > time.Duration(t.TimeoutMin)*time.Minute:
		_, _ = s.update(ctx, t.ID, store.TaskNeedsYou, store.TaskChange{Error: store.Str(TimedOut)}, store.TaskRunning)
	case t.Status == store.TaskNeedsYou && t.Error != TimedOut && state == session.AttentionWorking && fresh:
		// The user answered the question: back to work.
		_, _ = s.update(ctx, t.ID, store.TaskRunning, store.TaskChange{Error: store.Str("")}, store.TaskNeedsYou)
	}
}

// toReview reads the summary and hands the task back for review.
func (s *Scheduler) toReview(ctx context.Context, t store.Task) {
	sum, err := s.S.Summary(ctx, t.SessionID)
	if err != nil {
		s.warn("tasks: reading the summary", "task", t.ID, "err", err)
	}
	nt, err := s.update(ctx, t.ID, store.TaskReview, store.TaskChange{Summary: store.Str(sum), Error: store.Str("")}, t.Status)
	if err == nil && s.Memory != nil {
		s.Memory.TaskReviewed(ctx, nt, sum)
	}
}

// QueueTask queues a task for the MCP tools (orch.TaskQueue).
func (s *Scheduler) QueueTask(ctx context.Context, r orch.TaskRequest) (store.Task, error) {
	return s.Queue(ctx, QueueRequest{Project: r.Project, Prompt: r.Prompt, CLI: r.CLI, TimeoutMin: r.TimeoutMin,
		Branches: r.Branches, ToDefault: r.ToDefault, Release: r.Release})
}

// ListTasks lists every task, oldest first (orch.TaskQueue).
func (s *Scheduler) ListTasks(ctx context.Context) ([]store.Task, error) { return s.St.Tasks(ctx) }
