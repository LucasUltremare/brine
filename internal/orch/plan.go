package orch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/LucasUltremare/brine/internal/store"
)

// EventPlanUpdated fires when the plan changes. Data: the plan, or nil.
const EventPlanUpdated = "plan.updated"

var stateSchema = map[string]any{"type": "string", "enum": []string{store.StepTodo, store.StepDoing, store.StepBlocked, store.StepDone}}

// cleanLine keeps one line of printable text (no control or bidi
// characters), at most n characters: text from agents and containers is
// shown to the user and must not be able to fake what is around it.
func cleanLine(s string, n int) string {
	var b strings.Builder
	count := 0
	space := false
	for _, r := range s {
		if r == '\t' || r == '\n' || r == '\r' {
			r = ' '
		}
		if !unicode.IsPrint(r) {
			continue
		}
		if r == ' ' {
			if space || b.Len() == 0 {
				continue
			}
			space = true
		} else {
			space = false
		}
		if count == n {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

// StepIn is a step as written by the agent or the user.
type StepIn struct {
	Text    string `json:"text"`
	Session string `json:"session,omitempty"`
	State   string `json:"state,omitempty"`
	Note    string `json:"note,omitempty"`
	// Keep, from the user's edits: the number the step had, so it keeps the
	// time it got its state.
	Was int `json:"was,omitempty"`
}

// PlanOut is the plan as tools and the API show it.
type PlanOut struct {
	*store.Plan
	Done  int `json:"done"`
	Total int `json:"total"`
}

func planOut(p *store.Plan) PlanOut {
	o := PlanOut{Plan: p}
	if p != nil {
		o.Total = len(p.Steps)
		for _, s := range p.Steps {
			if s.State == store.StepDone {
				o.Done++
			}
		}
	}
	return o
}

// Plan reads the active plan (nil when none).
func (o *Orchestrator) Plan(ctx context.Context) (*store.Plan, error) {
	p, err := o.Gate.St.ActivePlan(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func cleanSteps(cur *store.Plan, in []StepIn) []store.PlanStep {
	out := make([]store.PlanStep, 0, len(in))
	for _, s := range in {
		st := store.PlanStep{Text: cleanLine(s.Text, store.StepTextMax), Session: cleanLine(s.Session, store.StepSessMax),
			State: s.State, Note: cleanLine(s.Note, store.StepNoteMax)}
		if cur != nil && s.Was >= 1 && s.Was <= len(cur.Steps) {
			if old := cur.Steps[s.Was-1]; old.State == st.State || st.State == "" {
				st.State, st.UpdatedAt = old.State, old.UpdatedAt
			}
		}
		out = append(out, st)
	}
	return out
}

// SetPlan replaces the plan and announces it. The caller has passed the
// gate (or is the user) and audits it.
func (o *Orchestrator) SetPlan(ctx context.Context, title string, steps []StepIn) (store.Plan, error) {
	cur, err := o.Plan(ctx)
	if err != nil {
		return store.Plan{}, err
	}
	p, err := o.Gate.St.ReplacePlan(ctx, cleanLine(title, store.PlanTitleMax), cleanSteps(cur, steps))
	if err != nil {
		return p, err
	}
	o.announcePlan(&p)
	return p, nil
}

// MarkStep changes one step of the plan and audits it.
func (o *Orchestrator) MarkStep(ctx context.Context, by string, n int, c store.StepChange) (store.PlanStep, error) {
	if c.Session != nil {
		v := cleanLine(*c.Session, store.StepSessMax)
		c.Session = &v
	}
	if c.Note != nil {
		v := cleanLine(*c.Note, store.StepNoteMax)
		c.Note = &v
	}
	st, err := o.Gate.St.UpdateStep(ctx, n, c)
	if errors.Is(err, store.ErrNotFound) {
		err = fmt.Errorf("%w: there is no plan, write one with set_plan first", store.ErrNotFound)
	}
	outcome := "ok"
	if err != nil {
		outcome = "failed: " + err.Error()
	}
	o.Gate.Audit(ctx, store.AuditEntry{Actor: by, Action: "update_step", Target: fmt.Sprintf("step %d", n), Kind: store.KindPlan, Step: n,
		Detail: stepDetail(c), Outcome: outcome})
	if err != nil {
		return st, err
	}
	if p, err := o.Plan(ctx); err == nil {
		o.announcePlan(p)
	}
	return st, nil
}

func stepDetail(c store.StepChange) string {
	var parts []string
	if c.State != nil {
		parts = append(parts, *c.State)
	}
	if c.Session != nil && *c.Session != "" {
		parts = append(parts, *c.Session)
	}
	if c.Note != nil && *c.Note != "" {
		parts = append(parts, *c.Note)
	}
	return strings.Join(parts, " · ")
}

// ClearPlan drops the plan and audits it.
func (o *Orchestrator) ClearPlan(ctx context.Context, by string) error {
	err := o.Gate.St.ClearPlan(ctx)
	outcome := "ok"
	if err != nil {
		outcome = "failed: " + err.Error()
	}
	o.Gate.Audit(ctx, store.AuditEntry{Actor: by, Action: "clear_plan", Kind: store.KindPlan, Outcome: outcome})
	if err == nil {
		o.announcePlan(nil)
	}
	return err
}

func (o *Orchestrator) announcePlan(p *store.Plan) {
	if o.Gate.Pub != nil {
		o.Gate.Pub.Publish(EventPlanUpdated, planOut(p))
	}
}

func (o *Orchestrator) getPlan(ctx context.Context, _ Caller, _ json.RawMessage) (string, error) {
	p, err := o.Plan(ctx)
	if err != nil {
		return "", err
	}
	out := map[string]any{"mode": o.Gate.Mode(ctx), "plan": planOut(p)}
	if p == nil {
		out["plan"] = nil
		out["hint"] = "There is no plan. Write one with set_plan when the user gives you work with several steps."
	}
	return asJSON(out)
}

func (o *Orchestrator) setPlan(ctx context.Context, c Caller, args json.RawMessage) (string, error) {
	var a struct {
		Title string   `json:"title"`
		Steps []StepIn `json:"steps"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	for i := range a.Steps {
		a.Steps[i].Was, a.Steps[i].Note = 0, ""
	}
	title := cleanLine(a.Title, store.PlanTitleMax)
	// Checked before asking: the user should not approve a plan that cannot be stored.
	if title == "" || len(a.Steps) == 0 || len(a.Steps) > store.PlanStepsMax {
		return "", fmt.Errorf("a plan needs a title and 1 to %d steps", store.PlanStepsMax)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Replace the plan with %q:", title)
	for i, s := range a.Steps {
		fmt.Fprintf(&b, "\n%d. %s", i+1, cleanLine(s.Text, store.StepTextMax))
	}
	// Replacing the plan asks in Ask me and Assist; it is free in Autopilot.
	r := Request{Action: "set_plan", Target: "plan", Risk: RiskChange, Args: a, Summary: b.String(), Kind: store.KindPlan}
	return o.gated(ctx, c, r, func(string, *store.AuditEntry) (string, error) {
		p, err := o.SetPlan(ctx, a.Title, a.Steps)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("The plan is now %q with %d steps. Mark them with update_step as you go.", p.Title, len(p.Steps)), nil
	})
}

func (o *Orchestrator) updateStep(ctx context.Context, c Caller, args json.RawMessage) (string, error) {
	var a struct {
		Step    int     `json:"step"`
		State   *string `json:"state"`
		Session *string `json:"session"`
		Note    *string `json:"note"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	// Marking steps never asks, in any mode; it is audited.
	st, err := o.MarkStep(ctx, c.Actor, a.Step, store.StepChange{State: a.State, Session: a.Session, Note: a.Note})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Step %d is %s.", st.N, st.State), nil
}
