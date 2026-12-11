package orch

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

func TestProjectRuleValidate(t *testing.T) {
	for _, c := range []struct {
		r  ProjectRule
		ok bool
	}{
		{ProjectRule{}, true},
		{ProjectRule{Sessions: AccessAsk, MaxRunning: 3}, true},
		{ProjectRule{Sessions: AccessNever}, true},
		{ProjectRule{Sessions: "sometimes"}, false},
		{ProjectRule{MaxRunning: -1}, false},
		{ProjectRule{MaxRunning: MaxRunningLimit + 1}, false},
	} {
		r := c.r
		if err := r.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.r, err)
		}
	}
	r := ProjectRule{}
	_ = r.Validate()
	if r.Sessions != AccessAllow || !r.IsDefault() {
		t.Fatalf("empty rule: %+v", r)
	}
}

func TestProjectRuleStore(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	g := r.o.Gate
	p, _ := r.st.Project(ctx, "api")

	// Nothing configured: the default.
	if got := g.ProjectRule(ctx, p.ID); !got.IsDefault() || got.Sessions != AccessAllow {
		t.Fatalf("default: %+v", got)
	}
	if err := g.SetProjectRule(ctx, p.ID, p.Name, ProjectRule{Sessions: "maybe"}, "user"); err == nil {
		t.Fatal("bad rule stored")
	}
	want := ProjectRule{Sessions: AccessAsk, MaxRunning: 2}
	if err := g.SetProjectRule(ctx, p.ID, p.Name, want, "user (Laptop)"); err != nil {
		t.Fatal(err)
	}
	if got := g.ProjectRule(ctx, p.ID); got != want {
		t.Fatalf("read back: %+v", got)
	}
	log, _ := r.st.Audit(ctx, 0, 10)
	if len(log) != 1 || log[0].Action != "set_project_rule" || log[0].Target != "api" ||
		log[0].Actor != "user (Laptop)" || log[0].Detail != "sessions: ask, max running: 2" {
		t.Fatalf("audit: %+v", log)
	}
	// Back to the default clears the setting.
	if err := g.SetProjectRule(ctx, p.ID, p.Name, ProjectRule{}, "user"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := r.st.Setting(ctx, SettingProjectRule+p.ID); v != "" {
		t.Fatalf("default stored as %q", v)
	}
	// An unreadable rule fails closed: it asks.
	_ = r.st.SetSetting(ctx, SettingProjectRule+p.ID, "{nope")
	if got := g.ProjectRule(ctx, p.ID); got.Sessions != AccessAsk {
		t.Fatalf("corrupt rule: %+v", got)
	}
}

func TestCheckWithScope(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	g := r.o.Gate
	p, _ := r.st.Project(ctx, "api")
	req := func(running int) Request {
		return Request{Actor: "mcp", Action: "create_session", Target: "api", Risk: RiskAct,
			Args: map[string]int{"n": running}, Scope: &Scope{ProjectID: p.ID, Project: "api", Running: running}}
	}

	// Default rule: same as without a scope, in every mode.
	for _, m := range []Mode{ModeAsk, ModeAssist, ModeAutopilot} {
		_ = g.SetMode(ctx, m, "user")
		plain := req(5)
		plain.Scope = nil
		_, errPlain := g.Check(ctx, plain)
		_, errScoped := g.Check(ctx, req(5))
		var p1, p2 *PendingError
		if (errPlain == nil) != (errScoped == nil) || errors.As(errPlain, &p1) != errors.As(errScoped, &p2) {
			t.Fatalf("%s: default rule changed the outcome: %v vs %v", m, errPlain, errScoped)
		}
	}

	// Never: refused outright, even on Autopilot.
	_ = g.SetProjectRule(ctx, p.ID, "api", ProjectRule{Sessions: AccessNever}, "user")
	var re *RuleError
	if _, err := g.Check(ctx, req(0)); !errors.As(err, &re) || !strings.Contains(err.Error(), "may not start sessions") {
		t.Fatalf("never: %v", err)
	}

	// Ask first: asks even on Autopilot.
	_ = g.SetProjectRule(ctx, p.ID, "api", ProjectRule{Sessions: AccessAsk}, "user")
	var pe *PendingError
	if _, err := g.Check(ctx, req(0)); !errors.As(err, &pe) {
		t.Fatalf("ask on autopilot: %v", err)
	}
	if _, err := g.Decide(ctx, pe.ID, true, "user"); err != nil {
		t.Fatal(err)
	}
	if how, err := g.Check(ctx, req(0)); err != nil || how != "approved" {
		t.Fatalf("ask, approved: %q %v", how, err)
	}

	// Cap: refused at the cap with the numbers, allowed below it.
	_ = g.SetProjectRule(ctx, p.ID, "api", ProjectRule{Sessions: AccessAllow, MaxRunning: 2}, "user")
	if how, err := g.Check(ctx, req(1)); err != nil || how != "auto" {
		t.Fatalf("below the cap: %q %v", how, err)
	}
	_, err := g.Check(ctx, req(2))
	if !errors.As(err, &re) || !strings.Contains(err.Error(), "at most 2") || !strings.Contains(err.Error(), "2 are running") {
		t.Fatalf("at the cap: %v", err)
	}
}

func TestCreateSessionRules(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	ext := r.tok.External(ctx)
	g := r.o.Gate
	p, _ := r.st.Project(ctx, "api")
	count := func() int {
		l, _ := r.st.Sessions(ctx, false)
		return len(l)
	}

	// Never: nothing is created, and the refusal is audited.
	_ = g.SetProjectRule(ctx, p.ID, "api", ProjectRule{Sessions: AccessNever}, "user")
	if text, isErr := callTool(t, r, ext, "create_session", map[string]any{"project": "api", "cli": "shell", "name": "n1"}); !isErr || !strings.Contains(text, "Never") {
		t.Fatalf("never: %v %s", isErr, text)
	}
	if n := count(); n != 0 {
		t.Fatalf("sessions after a refusal: %d", n)
	}
	log, _ := r.st.Audit(ctx, 0, 1)
	if len(log) != 1 || log[0].Action != "create_session" || !strings.HasPrefix(log[0].Outcome, "refused:") {
		t.Fatalf("audit: %+v", log)
	}
	// list_projects tells the agent.
	if text, _ := callTool(t, r, ext, "list_projects", nil); !strings.Contains(text, `"sessions": "never"`) {
		t.Fatalf("list_projects: %s", text)
	}

	// Cap of 1: the second session is refused; one the user started does not count.
	_ = g.SetProjectRule(ctx, p.ID, "api", ProjectRule{MaxRunning: 1}, "user")
	if _, _, err := r.m.Create(ctx, session.CreateRequest{Project: "api", CLI: "shell", Name: "mine"}); err != nil {
		t.Fatal(err)
	}
	if text, isErr := callTool(t, r, ext, "create_session", map[string]any{"project": "api", "cli": "shell", "name": "c1"}); isErr {
		t.Fatalf("first: %s", text)
	}
	text, isErr := callTool(t, r, ext, "create_session", map[string]any{"project": "api", "cli": "shell", "name": "c2"})
	if !isErr || !strings.Contains(text, "at most 1") || !strings.Contains(text, "1 are running") {
		t.Fatalf("over the cap: %v %s", isErr, text)
	}
	// Stopping it frees the slot.
	if text, isErr := callTool(t, r, ext, "stop_session", map[string]any{"session": "c1"}); isErr {
		// assist asks for stops: approve and call again
		var id string
		if a, err := r.st.Approvals(ctx, store.ApprovalPending, 10); err == nil && len(a) == 1 {
			id = a[0].ID
		}
		if _, err := g.Decide(ctx, id, true, "user"); err != nil {
			t.Fatalf("stop: %s %v", text, err)
		}
		if text, isErr := callTool(t, r, ext, "stop_session", map[string]any{"session": "c1"}); isErr {
			t.Fatalf("stop after approval: %s", text)
		}
	}
	if text, isErr := callTool(t, r, ext, "create_session", map[string]any{"project": "api", "cli": "shell", "name": "c3"}); isErr {
		t.Fatalf("after stopping: %s", text)
	}
}

// The cap is checked again under the create lock, just before the row is
// inserted: a guard that refuses leaves nothing behind.
func TestCreateGuard(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	var seen int
	_, _, err := r.m.Create(ctx, session.CreateRequest{Project: "api", CLI: "shell", Name: "g1", CreatedBy: "orchestrator",
		Guard: func(_ context.Context, p store.Project, list []store.Session) error {
			seen = len(list)
			return &RuleError{"full"}
		}})
	var re *RuleError
	if !errors.As(err, &re) || seen != 0 {
		t.Fatalf("guard: %v %d", err, seen)
	}
	if l, _ := r.st.Sessions(ctx, false); len(l) != 0 {
		t.Fatalf("a refused create left %d sessions", len(l))
	}
}
