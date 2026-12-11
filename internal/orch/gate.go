// Package orch is Brine's orchestrator side: the MCP server other agents (and
// the built-in Brine agent) use to drive sessions, the autonomy policy that
// decides which of their actions need the user's approval, and the audit log.
package orch

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/LucasUltremare/brine/internal/events"
	"github.com/LucasUltremare/brine/internal/store"
)

// Mode is how much the orchestrator may do without asking.
type Mode string

// Autonomy modes.
const (
	ModeAsk       Mode = "ask"       // every action that changes something asks
	ModeAssist    Mode = "assist"    // starting and typing are free; stopping, publishing ask
	ModeAutopilot Mode = "autopilot" // only the hard limits ask
)

// Setting keys.
const (
	SettingMode = "agent.autonomy"
	// SettingDefaultPush + project id: "1" lets publish_branch push to the
	// default branch like any other branch.
	SettingDefaultPush = "agent.default_push."
)

// Risk classes an action.
type Risk int

// Risks, from harmless to always gated.
const (
	RiskRead   Risk = iota // never asks
	RiskAct                // asks in "ask"
	RiskChange             // asks in "ask" and "assist"
	RiskAlways             // hard limit: always asks
)

// Event types.
const (
	EventApprovalRequested = "approval.requested"
	EventApprovalDecided   = "approval.decided"
	EventAudit             = "audit.added"
)

// Errors returned by the gate.
var (
	ErrDenied = errors.New("the user denied this action")
)

// PendingError says an approval is still open.
type PendingError struct{ ID string }

func (e *PendingError) Error() string {
	return "waiting for the user's approval (" + e.ID + "): ask them to approve it in Brine, then call this tool again with the same arguments"
}

// Gate applies the autonomy policy and records every decision.
type Gate struct {
	St  *store.Store
	Pub events.Publisher
	// Wait is how long a call blocks for the user's answer before it
	// returns a PendingError (default 100s, under most MCP client timeouts).
	Wait time.Duration

	mu      sync.Mutex
	waiters map[string][]chan struct{}
}

// Mode reads the autonomy mode (default assist).
func (g *Gate) Mode(ctx context.Context) Mode {
	v, _, _ := g.St.Setting(ctx, SettingMode)
	switch Mode(v) {
	case ModeAsk, ModeAutopilot:
		return Mode(v)
	}
	return ModeAssist
}

// SetMode changes the autonomy mode.
func (g *Gate) SetMode(ctx context.Context, m Mode, by string) error {
	switch m {
	case ModeAsk, ModeAssist, ModeAutopilot:
	default:
		return fmt.Errorf("unknown mode %q", m)
	}
	if err := g.St.SetSetting(ctx, SettingMode, string(m)); err != nil {
		return err
	}
	g.Audit(ctx, store.AuditEntry{Actor: by, Action: "set_autonomy", Target: string(m), Outcome: "ok"})
	return nil
}

// Needs reports whether an action of this risk asks in the current mode.
func Needs(m Mode, r Risk) bool {
	switch r {
	case RiskAlways:
		return true
	case RiskChange:
		return m != ModeAutopilot
	case RiskAct:
		return m == ModeAsk
	}
	return false
}

// Audit appends to the log and announces it.
func (g *Gate) Audit(ctx context.Context, e store.AuditEntry) {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	if len(e.Detail) > 2000 {
		e.Detail = e.Detail[:2000] + "…"
	}
	id, err := g.St.AddAudit(context.WithoutCancel(ctx), e)
	if err == nil && g.Pub != nil {
		e.ID = id
		g.Pub.Publish(EventAudit, e)
	}
}

// Request is one action asking to pass the gate.
type Request struct {
	Actor   string
	Action  string
	Target  string
	Summary string // what the user reads before approving
	Risk    Risk
	Args    any // hashed: the approval covers exactly these arguments
}

func argsHash(action string, args any) string {
	b, _ := json.Marshal(args)
	sum := sha256.Sum256(append([]byte(action+"\x00"), b...))
	return hex.EncodeToString(sum[:])
}

func newApprovalID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "ap-" + hex.EncodeToString(b)
}

// Check lets the action through, or asks the user and waits for the answer.
// It returns how it passed: "auto" or "approved".
func (g *Gate) Check(ctx context.Context, r Request) (string, error) {
	if !Needs(g.Mode(ctx), r.Risk) {
		return "auto", nil
	}
	h := argsHash(r.Action, r.Args)
	a, err := g.St.OpenApproval(ctx, h)
	if errors.Is(err, store.ErrNotFound) {
		// A denial stands for a minute: asking again at once is refused.
		if last, err := g.St.LastApproval(ctx, h); err == nil && last.Status == store.ApprovalDenied &&
			last.DecidedAt != nil && time.Since(*last.DecidedAt) < time.Minute {
			return "", ErrDenied
		}
		a = store.Approval{ID: newApprovalID(), Actor: r.Actor, Action: r.Action, Target: r.Target,
			Summary: r.Summary, ArgsHash: h, Status: store.ApprovalPending, CreatedAt: time.Now()}
		if err := g.St.AddApproval(ctx, a); err != nil {
			return "", err
		}
		g.Audit(ctx, store.AuditEntry{Actor: r.Actor, Action: r.Action, Target: r.Target, Detail: r.Summary, Outcome: "approval requested " + a.ID})
		if g.Pub != nil {
			g.Pub.Publish(EventApprovalRequested, a)
		}
	} else if err != nil {
		return "", err
	}
	wait := g.Wait
	if wait <= 0 {
		wait = 100 * time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		cur, err := g.St.Approval(ctx, a.ID)
		if err != nil {
			return "", err
		}
		switch cur.Status {
		case store.ApprovalApproved:
			if err := g.St.UseApproval(ctx, a.ID, time.Now()); err != nil {
				return "", fmt.Errorf("already done: an identical call waiting for the same approval (%s) carried it out", a.ID)
			}
			return "approved", nil
		case store.ApprovalDenied:
			return "", ErrDenied
		case store.ApprovalExpired:
			return "", errors.New("the approval request expired; ask again if it is still needed")
		}
		left := time.Until(deadline)
		if left <= 0 {
			return "", &PendingError{ID: a.ID}
		}
		ch := g.subscribe(a.ID)
		t := time.NewTimer(min(left, 5*time.Second))
		select {
		case <-ctx.Done():
			t.Stop()
			g.unsubscribe(a.ID, ch)
			return "", ctx.Err()
		case <-ch:
		case <-t.C:
		}
		t.Stop()
		g.unsubscribe(a.ID, ch)
	}
}

// Decide approves or denies a pending approval (the user, from the UI or CLI).
func (g *Gate) Decide(ctx context.Context, id string, approve bool, by string) (store.Approval, error) {
	status := store.ApprovalDenied
	if approve {
		status = store.ApprovalApproved
	}
	if err := g.St.DecideApproval(ctx, id, status, by, time.Now()); err != nil {
		return store.Approval{}, err
	}
	a, err := g.St.Approval(ctx, id)
	if err != nil {
		return a, err
	}
	g.Audit(ctx, store.AuditEntry{Actor: by, Action: map[bool]string{true: "approve", false: "deny"}[approve],
		Target: a.Action + " " + a.Target, Detail: a.Summary, Outcome: a.ID})
	if g.Pub != nil {
		g.Pub.Publish(EventApprovalDecided, a)
	}
	g.wake(id)
	return a, nil
}

// Expire closes pending approvals older than maxAge.
func (g *Gate) Expire(ctx context.Context, maxAge time.Duration) {
	_, _ = g.St.ExpireApprovals(ctx, time.Now().Add(-maxAge))
}

func (g *Gate) subscribe(id string) chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.waiters == nil {
		g.waiters = map[string][]chan struct{}{}
	}
	ch := make(chan struct{}, 1)
	g.waiters[id] = append(g.waiters[id], ch)
	return ch
}

func (g *Gate) unsubscribe(id string, ch chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	list := g.waiters[id]
	for i, c := range list {
		if c == ch {
			g.waiters[id] = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(g.waiters[id]) == 0 {
		delete(g.waiters, id)
	}
}

func (g *Gate) wake(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, ch := range g.waiters[id] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
