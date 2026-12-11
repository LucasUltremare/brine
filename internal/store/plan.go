package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"
)

// Step states.
const (
	StepTodo    = "todo"
	StepDoing   = "doing"
	StepBlocked = "blocked"
	StepDone    = "done"
)

// Plan limits.
const (
	PlanTitleMax = 120
	PlanStepsMax = 50
	StepTextMax  = 300
	StepNoteMax  = 300
	StepSessMax  = 64
)

// Plan is the work Autopilot follows: a title and numbered steps.
type Plan struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	CreatedAt time.Time  `json:"created_at"`
	Steps     []PlanStep `json:"steps"`
}

// PlanStep is one step; N counts from 1.
type PlanStep struct {
	N         int       `json:"n"`
	Text      string    `json:"text"`
	Session   string    `json:"session,omitempty"`
	State     string    `json:"state"`
	Note      string    `json:"note,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ValidState reports whether s is a step state.
func ValidState(s string) bool {
	switch s {
	case StepTodo, StepDoing, StepBlocked, StepDone:
		return true
	}
	return false
}

func tooLong(s string, n int) bool { return utf8.RuneCountInString(s) > n }

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...)
}

func validStep(st PlanStep) error {
	switch {
	case st.Text == "":
		return invalid("step %d is empty", st.N)
	case tooLong(st.Text, StepTextMax):
		return invalid("step %d is longer than %d characters", st.N, StepTextMax)
	case tooLong(st.Note, StepNoteMax):
		return invalid("the note on step %d is longer than %d characters", st.N, StepNoteMax)
	case tooLong(st.Session, StepSessMax):
		return invalid("the session on step %d is too long", st.N)
	case !ValidState(st.State):
		return invalid("step %d: state must be todo, doing, blocked or done", st.N)
	}
	return nil
}

// ActivePlan returns the plan in use, or ErrNotFound.
func (s *Store) ActivePlan(ctx context.Context) (Plan, error) {
	var p Plan
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT id,title,created_at FROM plans WHERE active=1 ORDER BY created_at DESC LIMIT 1`).Scan(&p.ID, &p.Title, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	} else if err != nil {
		return p, err
	}
	p.CreatedAt = time.UnixMilli(created)
	rows, err := s.db.QueryContext(ctx, `SELECT position,text,session,state,note,updated_at FROM plan_steps WHERE plan_id=? ORDER BY position`, p.ID)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	p.Steps = []PlanStep{}
	for rows.Next() {
		var st PlanStep
		var at int64
		if err := rows.Scan(&st.N, &st.Text, &st.Session, &st.State, &st.Note, &at); err != nil {
			return p, err
		}
		st.UpdatedAt = time.UnixMilli(at)
		p.Steps = append(p.Steps, st)
	}
	return p, rows.Err()
}

// ReplacePlan makes a new plan the active one. Steps are numbered in order;
// an empty state is todo.
func (s *Store) ReplacePlan(ctx context.Context, title string, steps []PlanStep) (Plan, error) {
	if title == "" || tooLong(title, PlanTitleMax) {
		return Plan{}, invalid("the title must have 1 to %d characters", PlanTitleMax)
	}
	if len(steps) == 0 || len(steps) > PlanStepsMax {
		return Plan{}, invalid("a plan has 1 to %d steps", PlanStepsMax)
	}
	now := time.Now()
	for i := range steps {
		steps[i].N = i + 1
		if steps[i].State == "" {
			steps[i].State = StepTodo
		}
		if err := validStep(steps[i]); err != nil {
			return Plan{}, err
		}
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	p := Plan{ID: "pl-" + hex.EncodeToString(b), Title: title, CreatedAt: now}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Plan{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE plans SET active=0 WHERE active=1`); err != nil {
		return Plan{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO plans(id,title,created_at,active) VALUES(?,?,?,1)`, p.ID, p.Title, now.UnixMilli()); err != nil {
		return Plan{}, err
	}
	for _, st := range steps {
		// A step kept from the previous plan keeps the time it got its state.
		if st.UpdatedAt.IsZero() || st.UpdatedAt.After(now) {
			st.UpdatedAt = now
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO plan_steps(plan_id,position,text,session,state,note,updated_at) VALUES(?,?,?,?,?,?,?)`,
			p.ID, st.N, st.Text, st.Session, st.State, st.Note, st.UpdatedAt.UnixMilli()); err != nil {
			return Plan{}, err
		}
		p.Steps = append(p.Steps, st)
	}
	return p, tx.Commit()
}

// StepChange is what UpdateStep changes; nil fields stay.
type StepChange struct {
	State   *string
	Session *string
	Note    *string
}

// UpdateStep changes step n of the active plan.
func (s *Store) UpdateStep(ctx context.Context, n int, c StepChange) (PlanStep, error) {
	p, err := s.ActivePlan(ctx)
	if err != nil {
		return PlanStep{}, err
	}
	if n < 1 || n > len(p.Steps) {
		return PlanStep{}, invalid("the plan has no step %d", n)
	}
	st := p.Steps[n-1]
	// UpdatedAt is when the step got its state ("in progress for 1 h 48 m").
	if c.State != nil && *c.State != st.State {
		st.State = *c.State
		st.UpdatedAt = time.Now()
	}
	if c.Session != nil {
		st.Session = *c.Session
	}
	if c.Note != nil {
		st.Note = *c.Note
	}
	if err := validStep(st); err != nil {
		return PlanStep{}, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE plan_steps SET state=?, session=?, note=?, updated_at=? WHERE plan_id=? AND position=?`,
		st.State, st.Session, st.Note, st.UpdatedAt.UnixMilli(), p.ID, n)
	return st, err
}

// ClearPlan leaves no plan active.
func (s *Store) ClearPlan(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE plans SET active=0 WHERE active=1`)
	return err
}
