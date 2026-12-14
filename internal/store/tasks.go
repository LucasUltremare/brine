package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Task statuses.
const (
	TaskQueued    = "queued"
	TaskRunning   = "running"
	TaskNeedsYou  = "needs_you"
	TaskReview    = "review"
	TaskApproved  = "approved"
	TaskDiscarded = "discarded"
	TaskFailed    = "failed"
)

// Task limits.
const (
	TaskTitleMax      = 80
	TaskPromptMax     = 32 << 10
	TaskTimeoutMin    = 60 // default time limit, in minutes
	TaskTimeoutMinMax = 24 * 60
)

// ErrIllegalTransition is returned when a task cannot go from its status to
// the one asked for.
var ErrIllegalTransition = errors.New("illegal task transition")

// Task is a request with a beginning and an end: a prompt run in a sealed
// session, which comes back for review.
type Task struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"project_id"`
	Title      string     `json:"title"`
	Prompt     string     `json:"prompt"`
	CLI        string     `json:"cli"`
	Status     string     `json:"status"`
	SessionID  string     `json:"session_id"`
	TimeoutMin int        `json:"timeout_min"`
	PRURL      string     `json:"pr_url"`
	Summary    string     `json:"summary"`
	Error      string     `json:"error"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	UpdatedAt  time.Time  `json:"updated_at"`
	// Branches are brought into the task's clone to be merged: names of
	// sessions, or of branches on GitHub.
	Branches []string `json:"branches,omitempty"`
	// ToDefault makes Approve push straight to the default branch.
	ToDefault bool `json:"to_default,omitempty"`
	// Release is the tag Approve creates with that push ("v1.2.3"); until the
	// task starts it may be "patch", "minor" or "major".
	Release string `json:"release,omitempty"`
}

// taskMoves lists, for each status, where a task may go next.
var taskMoves = map[string][]string{
	TaskQueued:   {TaskRunning, TaskFailed, TaskDiscarded},
	TaskRunning:  {TaskReview, TaskNeedsYou, TaskFailed, TaskDiscarded},
	TaskNeedsYou: {TaskRunning, TaskReview, TaskFailed, TaskDiscarded},
	TaskReview:   {TaskRunning, TaskApproved, TaskFailed, TaskDiscarded},
	TaskFailed:   {TaskDiscarded},
}

// CanMoveTask reports whether a task may go from one status to another.
// Staying in the same status is not a move and is always allowed.
func CanMoveTask(from, to string) bool {
	if from == to {
		return true
	}
	for _, s := range taskMoves[from] {
		if s == to {
			return true
		}
	}
	return false
}

// TaskFinal reports whether a status is an end (nothing runs any more).
func TaskFinal(status string) bool {
	return status == TaskApproved || status == TaskDiscarded || status == TaskFailed
}

// TaskTitle is the default title for a prompt: its first non-empty line,
// cut to TaskTitleMax characters.
func TaskTitle(prompt string) string {
	for _, line := range strings.Split(prompt, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if utf8.RuneCountInString(line) > TaskTitleMax {
			line = strings.TrimSpace(string([]rune(line)[:TaskTitleMax-1])) + "…"
		}
		return line
	}
	return ""
}

const taskCols = `id,project_id,title,prompt,cli,status,session_id,timeout_min,pr_url,summary,error,created_at,started_at,finished_at,updated_at,branches,to_default,release`

func scanTask(sc interface{ Scan(...any) error }) (Task, error) {
	var t Task
	var c, u int64
	var started, finished sql.NullInt64
	var branches string
	err := sc.Scan(&t.ID, &t.ProjectID, &t.Title, &t.Prompt, &t.CLI, &t.Status, &t.SessionID, &t.TimeoutMin,
		&t.PRURL, &t.Summary, &t.Error, &c, &started, &finished, &u, &branches, &t.ToDefault, &t.Release)
	if branches != "" {
		t.Branches = strings.Split(branches, "\n")
	}
	t.CreatedAt, t.UpdatedAt = time.UnixMilli(c), time.UnixMilli(u)
	t.StartedAt, t.FinishedAt = msPtr(started), msPtr(finished)
	return t, err
}

func msPtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64)
	return &t
}

func ptrMs(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

// AddTask inserts a queued task. An empty title becomes TaskTitle(prompt)
// and a zero time limit the default.
func (s *Store) AddTask(ctx context.Context, t Task) (Task, error) {
	if t.ID == "" {
		t.ID = newTaskID()
	}
	if strings.TrimSpace(t.Prompt) == "" {
		return t, invalid("the prompt is empty")
	}
	if len(t.Prompt) > TaskPromptMax {
		return t, invalid("the prompt is longer than %d bytes", TaskPromptMax)
	}
	if t.Title == "" {
		t.Title = TaskTitle(t.Prompt)
	}
	if t.TimeoutMin <= 0 {
		t.TimeoutMin = TaskTimeoutMin
	}
	if t.TimeoutMin > TaskTimeoutMinMax {
		return t, invalid("the time limit is more than %d minutes", TaskTimeoutMinMax)
	}
	now := time.Now()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	t.UpdatedAt, t.Status = now, TaskQueued
	t.SessionID, t.StartedAt, t.FinishedAt = "", nil, nil
	_, err := s.db.ExecContext(ctx, `INSERT INTO tasks(`+taskCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.ProjectID, t.Title, t.Prompt, t.CLI, t.Status, t.SessionID, t.TimeoutMin, t.PRURL, t.Summary, t.Error,
		t.CreatedAt.UnixMilli(), nil, nil, t.UpdatedAt.UnixMilli(), strings.Join(t.Branches, "\n"), t.ToDefault, t.Release)
	if err != nil {
		return t, fmt.Errorf("adding task: %w", err)
	}
	return t, nil
}

func newTaskID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "t-" + hex.EncodeToString(b)
}

// Task finds a task by id.
func (s *Store) Task(ctx context.Context, id string) (Task, error) {
	t, err := scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// Tasks lists tasks, oldest first; with statuses, only those.
func (s *Store) Tasks(ctx context.Context, statuses ...string) ([]Task, error) {
	q := `SELECT ` + taskCols + ` FROM tasks`
	args := make([]any, len(statuses))
	if len(statuses) > 0 {
		q += ` WHERE status IN (?` + strings.Repeat(",?", len(statuses)-1) + `)`
		for i, st := range statuses {
			args[i] = st
		}
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY created_at, rowid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TaskChange is what UpdateTask sets besides the status; nil fields stay.
type TaskChange struct {
	SessionID *string
	Summary   *string
	Error     *string
	PRURL     *string
	Release   *string
}

// Str is a helper for TaskChange fields.
func Str(s string) *string { return &s }

// UpdateTask moves a task to status (refusing an illegal move with
// ErrIllegalTransition) and applies c. from, when given, must hold the
// task's current status: it guards against a race with another change.
// The start time is set on the first run; the finish time when the task
// comes back for review or ends, and cleared when it runs again.
func (s *Store) UpdateTask(ctx context.Context, id, status string, c TaskChange, from ...string) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer func() { _ = tx.Rollback() }()
	t, err := scanTask(tx.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	} else if err != nil {
		return t, err
	}
	if len(from) > 0 && !contains(from, t.Status) {
		return t, fmt.Errorf("%w: task %s is %s, not %s", ErrIllegalTransition, id, t.Status, strings.Join(from, " or "))
	}
	if !CanMoveTask(t.Status, status) {
		return t, fmt.Errorf("%w: task %s cannot go from %s to %s", ErrIllegalTransition, id, t.Status, status)
	}
	now := time.Now()
	if status == TaskRunning && t.StartedAt == nil {
		t.StartedAt = &now
	}
	switch {
	case status == TaskRunning || status == TaskNeedsYou || status == TaskQueued:
		t.FinishedAt = nil
	case status != t.Status:
		t.FinishedAt = &now
	}
	t.Status, t.UpdatedAt = status, now
	if c.SessionID != nil {
		t.SessionID = *c.SessionID
	}
	if c.Summary != nil {
		t.Summary = *c.Summary
	}
	if c.Error != nil {
		t.Error = *c.Error
	}
	if c.PRURL != nil {
		t.PRURL = *c.PRURL
	}
	if c.Release != nil {
		t.Release = *c.Release
	}
	_, err = tx.ExecContext(ctx, `UPDATE tasks SET status=?, session_id=?, summary=?, error=?, pr_url=?, release=?, started_at=?, finished_at=?, updated_at=? WHERE id=?`,
		t.Status, t.SessionID, t.Summary, t.Error, t.PRURL, t.Release, ptrMs(t.StartedAt), ptrMs(t.FinishedAt), t.UpdatedAt.UnixMilli(), id)
	if err != nil {
		return t, fmt.Errorf("updating task %s: %w", id, err)
	}
	return t, tx.Commit()
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
