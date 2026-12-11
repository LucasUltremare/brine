package orch

import (
	"context"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// PromptMax caps the prompt line kept for an answer.
const PromptMax = 120

// promptLine is the first line of the prompt a session waits on: what its
// CLI's hooks say it asks permission for, else the question on its screen.
// Both come from the container, so the line is cut to printable text.
func (o *Orchestrator) promptLine(ctx context.Context, id string) string {
	if a := o.M.Activity(id); a.Tool != "" {
		return cleanLine(strings.TrimSpace(a.Tool+" · "+a.Detail), PromptMax)
	}
	scr, err := o.M.Screen(ctx, id)
	if err != nil {
		return ""
	}
	return screenPrompt(scr)
}

// boxChars are the frames and markers CLIs draw around their prompts.
const boxChars = "│┃|╭╮╰╯┌┐└┘─━═║╔╗╚╝ ❯›>●○◯•*·"

// screenPrompt picks the question near the bottom of a screen: the last line
// with a question mark among the last 25, else the last non-empty line.
func screenPrompt(scr string) string {
	lines := strings.Split(strings.TrimRight(scr, "\n "), "\n")
	start := max(0, len(lines)-25)
	last := ""
	for i := len(lines) - 1; i >= start; i-- {
		l := cleanLine(strings.Trim(cleanLine(lines[i], 400), boxChars), PromptMax)
		if l == "" {
			continue
		}
		if last == "" {
			last = l
		}
		if strings.Contains(l, "?") {
			return l
		}
	}
	return last
}

// answerLabel is what an answer typed, in short: the text, else the keys.
func answerLabel(text string, keys []string) string {
	if t := cleanLine(text, 60); t != "" {
		return t
	}
	return cleanLine(strings.Join(keys, " "), 60)
}

// Counts are the digest's numbers.
type Counts struct {
	Answered  int `json:"answered"`
	Finished  int `json:"finished"`
	Published int `json:"published"`
	NeedsYou  int `json:"needs_you"`
}

// Activity is one line of the digest.
type Activity struct {
	store.AuditEntry
	// Undo is offered: the latest answer in a running session, with a
	// checkpoint, not undone yet.
	Undo   bool `json:"undo,omitempty"`
	Undone bool `json:"undone,omitempty"`
}

// Digest is "While you were away": what Brine did over a window.
type Digest struct {
	Mode Mode `json:"mode"`
	// Running: Autopilot is on and the window runs from Since to now.
	// Otherwise the window is the last 24 hours, and LastRun is
	// Autopilot's last run, if any.
	Running  bool       `json:"running"`
	Since    time.Time  `json:"since"`
	Until    time.Time  `json:"until"`
	LastRun  *RunOut    `json:"last_run,omitempty"`
	Counts   Counts     `json:"counts"`
	Activity []Activity `json:"activity"`
	Total    int        `json:"total"`
	Plan     PlanOut    `json:"plan"`
}

// RunOut is a run window as the API shows it.
type RunOut struct {
	Since time.Time  `json:"since"`
	Until *time.Time `json:"until,omitempty"`
}

// DigestMax is how many activity lines a digest lists.
const DigestMax = 50

// Digest reads what happened over the current window.
func (o *Orchestrator) Digest(ctx context.Context) (Digest, error) {
	now := time.Now()
	d := Digest{Mode: o.Gate.Mode(ctx), Until: now, Activity: []Activity{}}
	w := o.Gate.Window(ctx)
	if d.Mode == ModeAutopilot && !w.Since.IsZero() {
		d.Running, d.Since = true, w.Since
	} else {
		d.Since = now.Add(-24 * time.Hour)
	}
	if !w.Since.IsZero() {
		r := &RunOut{Since: w.Since}
		if !d.Running && !w.Until.IsZero() {
			u := w.Until
			r.Until = &u
		}
		d.LastRun = r
	}
	st := o.Gate.St
	counts, total, err := st.AuditKindCounts(ctx, d.Since, now)
	if err != nil {
		return d, err
	}
	d.Total = total
	d.Counts.Answered, d.Counts.Published = counts[store.KindAnswer], counts[store.KindPublish]
	if pend, err := st.Approvals(ctx, store.ApprovalPending, 100); err == nil {
		d.Counts.NeedsYou = len(pend)
	}
	running := map[string]bool{}
	if vs, err := o.M.List(ctx, false); err == nil {
		for _, v := range vs {
			if v.Project == session.AgentProject {
				continue
			}
			if v.Status == store.StatusRunning {
				running[v.ID] = true
			}
			if v.Attention == session.AttentionDone && v.AttentionAt != nil && !v.AttentionAt.Before(d.Since) {
				d.Counts.Finished++
			}
		}
	}
	list, err := st.AuditKinds(ctx, d.Since, now, DigestMax)
	if err != nil {
		return d, err
	}
	latest := map[string]int64{}
	for _, e := range list {
		a := Activity{AuditEntry: e}
		if e.Kind == store.KindAnswer && e.Checkpoint != "" {
			a.Undone, _ = st.Undone(ctx, e.Checkpoint)
			if !a.Undone && running[e.SessionID] {
				id, ok := latest[e.SessionID]
				if !ok {
					if l, err := st.LatestAnswer(ctx, e.SessionID); err == nil {
						id = l.ID
					}
					latest[e.SessionID] = id
				}
				a.Undo = id == e.ID && strings.HasSuffix(e.Outcome, "ok")
			}
		}
		d.Activity = append(d.Activity, a)
	}
	p, err := o.Plan(ctx)
	if err != nil {
		return d, err
	}
	d.Plan = planOut(p)
	return d, nil
}
