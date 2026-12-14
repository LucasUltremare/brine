package api

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

func TestPlanRoutes(t *testing.T) {
	e, _ := rulesEnv(t)
	ctx := context.Background()
	const lan = "192.168.1.20:7433"
	full := e.pairAs("full", "Laptop")
	tv := e.pairAs("view", "TV")
	audit := func() []store.AuditEntry {
		l, _ := e.auth.Store.Audit(ctx, 0, 50)
		return l
	}
	plan := func(cookie string) *store.Plan {
		w := e.do("GET", lan, "/api/v1/plan", cookie, "")
		if w.Code != 200 {
			t.Fatalf("get plan: %d %s", w.Code, w.Body)
		}
		var out struct{ Plan *store.Plan }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out.Plan
	}
	if p := plan(tv); p != nil {
		t.Fatalf("no plan yet: %+v", p)
	}

	// Paste: lines become steps. Control and bidi characters are dropped.
	body := `{"title":"Billing revamp","steps":[{"text":"Map the routes"},{"text":"Webhook ‮evil\u001b[2J","session":"api-1","state":"doing"}]}`
	if w := e.do("PUT", lan, "/api/v1/plan", full, body); w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	p := plan(tv)
	if p == nil || len(p.Steps) != 2 || p.Steps[1].Text != "Webhook evil[2J" || p.Steps[1].State != store.StepDoing {
		t.Fatalf("plan: %+v", p)
	}
	if l := audit(); len(l) != 1 || l[0].Action != "set_plan" || l[0].Kind != store.KindPlan || l[0].Actor != "user (Laptop)" {
		t.Fatalf("audit: %+v", l)
	}

	// Edit keeps a step's state and its time when it says which step it was.
	doingSince := p.Steps[1].UpdatedAt
	body = `{"title":"Billing revamp","steps":[{"text":"Webhook, renamed","was":2},{"text":"New step"}]}`
	if w := e.do("PUT", lan, "/api/v1/plan", full, body); w.Code != 200 {
		t.Fatalf("edit: %d %s", w.Code, w.Body)
	}
	p = plan(full)
	if p.Steps[0].State != store.StepDoing || !p.Steps[0].UpdatedAt.Equal(doingSince) || p.Steps[1].State != store.StepTodo {
		t.Fatalf("edited: %+v", p.Steps)
	}

	// Mark a step.
	if w := e.do("PATCH", lan, "/api/v1/plan/steps/2", full, `{"state":"blocked","note":"needs the host database"}`); w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body)
	}
	if l := audit(); l[0].Action != "update_step" || l[0].Step != 2 || l[0].Outcome != "ok" {
		t.Fatalf("patch audit: %+v", l[0])
	}

	// Refused: bad values change nothing.
	n := len(audit())
	for _, c := range []struct {
		m, path, body string
		code          int
	}{
		{"PUT", "/api/v1/plan", `{"title":"","steps":[{"text":"a"}]}`, 400},
		{"PUT", "/api/v1/plan", `{"title":"t","steps":[]}`, 400},
		{"PUT", "/api/v1/plan", `{"title":"t","steps":[{"text":"a","state":"maybe"}]}`, 400},
		{"PUT", "/api/v1/plan", `{"title":"t","steps":[{"text":"a"}],"extra":1}`, 400},
		{"PATCH", "/api/v1/plan/steps/x", `{"state":"done"}`, 400},
		{"PATCH", "/api/v1/plan/steps/2", `{"state":"finished"}`, 400},
	} {
		if w := e.do(c.m, lan, c.path, full, c.body); w.Code != c.code {
			t.Errorf("%s %s %s: %d %s", c.m, c.path, c.body, w.Code, w.Body)
		}
	}
	if p := plan(full); p.Title != "Billing revamp" || len(p.Steps) != 2 {
		t.Fatalf("a refused change applied: %+v", p)
	}
	// A refused step mark is audited as failed; a refused plan is not audited.
	if l := audit(); len(l) != n+1 {
		t.Fatalf("audit after refusals: %d → %d", n, len(l))
	}

	// Viewers read, but cannot change it.
	n = len(audit())
	for _, c := range []struct{ m, path, body string }{
		{"PUT", "/api/v1/plan", `{"title":"t","steps":[{"text":"a"}]}`},
		{"PATCH", "/api/v1/plan/steps/1", `{"state":"done"}`},
		{"DELETE", "/api/v1/plan", ``},
	} {
		if w := e.do(c.m, lan, c.path, tv, c.body); w.Code != 403 {
			t.Errorf("viewer %s %s: %d", c.m, c.path, w.Code)
		}
	}
	if p := plan(full); p.Title != "Billing revamp" || p.Steps[0].State != store.StepDoing || len(audit()) != n {
		t.Fatalf("viewer changed the plan: %+v", p)
	}

	// Clear.
	if w := e.do("DELETE", lan, "/api/v1/plan", full, ""); w.Code != 204 {
		t.Fatalf("delete: %d", w.Code)
	}
	if p := plan(full); p != nil || audit()[0].Action != "clear_plan" {
		t.Fatalf("after delete: %+v", p)
	}
	if w := e.do("PATCH", lan, "/api/v1/plan/steps/1", full, `{"state":"done"}`); w.Code != 404 {
		t.Fatalf("mark without a plan: %d", w.Code)
	}
}

func TestDigestAndUndoRoutes(t *testing.T) {
	e, _ := rulesEnv(t)
	ctx := context.Background()
	const lan = "192.168.1.20:7433"
	full := e.pairAs("full", "Laptop")
	tv := e.pairAs("view", "TV")
	g := e.srv.Orch.Gate
	if err := g.SetMode(ctx, orch.ModeAutopilot, "user"); err != nil {
		t.Fatal(err)
	}
	x, _, err := e.srv.M.Create(ctx, session.CreateRequest{Project: "demo", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	ck := strings.Repeat("a", 40) + ":" + strings.Repeat("b", 40)
	add := func(en store.AuditEntry) int64 {
		id, err := e.auth.Store.AddAudit(ctx, en)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	plain := add(store.AuditEntry{Actor: "mcp", Action: "send_input", Target: x.Name, Outcome: "auto, ok"})
	old := add(store.AuditEntry{Actor: "mcp", Action: "send_input", Target: x.Name, Kind: store.KindAnswer, SessionID: x.ID,
		Checkpoint: strings.Repeat("e", 40) + ":" + strings.Repeat("f", 40), Prompt: "Allow edit?", Answer: "Enter", Outcome: "auto, ok"})
	id := add(store.AuditEntry{Actor: "mcp", Action: "send_input", Target: x.Name, Kind: store.KindAnswer, SessionID: x.ID,
		Checkpoint: ck, Prompt: "Bash · npm run migrate", Answer: "Enter", Step: 4, Outcome: "auto, ok"})

	digest := func(cookie string) orch.Digest {
		w := e.do("GET", lan, "/api/v1/agent/digest", cookie, "")
		if w.Code != 200 {
			t.Fatalf("digest: %d %s", w.Code, w.Body)
		}
		var d orch.Digest
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(w.Body.String(), strings.Repeat("a", 40)) {
			t.Fatal("the checkpoint is in the digest")
		}
		return d
	}
	d := digest(full)
	if !d.Running || d.Counts.Answered != 2 || len(d.Activity) != 2 || !d.Activity[0].Undo || d.Activity[1].Undo ||
		d.Activity[0].Prompt != "Bash · npm run migrate" || d.Activity[0].Step != 4 {
		t.Fatalf("digest: %+v", d)
	}
	// A viewer sees the activity, without Undo, and cannot undo.
	if d := digest(tv); len(d.Activity) != 2 || d.Activity[0].Undo {
		t.Fatalf("viewer digest: %+v", d.Activity)
	}
	before, _ := e.auth.Store.Audit(ctx, 0, 100)
	if w := e.do("POST", lan, "/api/v1/audit/"+strconv.FormatInt(id, 10)+"/undo", tv, ""); w.Code != 403 {
		t.Fatalf("viewer undo: %d", w.Code)
	}
	if after, _ := e.auth.Store.Audit(ctx, 0, 100); len(after) != len(before) {
		t.Fatal("viewer undo audited")
	}

	for _, c := range []struct {
		id   string
		code int
	}{{"x", 400}, {"99999", 404}, {strconv.FormatInt(plain, 10), 409}, {strconv.FormatInt(old, 10), 409}} {
		if w := e.do("POST", lan, "/api/v1/audit/"+c.id+"/undo", full, ""); w.Code != c.code {
			t.Errorf("undo %s: %d %s", c.id, w.Code, w.Body)
		}
	}
	w := e.do("POST", lan, "/api/v1/audit/"+strconv.FormatInt(id, 10)+"/undo", full, "")
	if w.Code != 200 {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	l, _ := e.auth.Store.Audit(ctx, 0, 1)
	if l[0].Action != "undo" || l[0].Kind != store.KindUndo || l[0].Actor != "user (Laptop)" || l[0].Outcome != "ok" || l[0].Target != x.Name {
		t.Fatalf("undo audit: %+v", l[0])
	}
	if w := e.do("POST", lan, "/api/v1/audit/"+strconv.FormatInt(id, 10)+"/undo", full, ""); w.Code != 409 {
		t.Fatalf("undo twice: %d", w.Code)
	}
	if d := digest(full); !d.Activity[1].Undone || d.Activity[1].Undo {
		t.Fatalf("after undo: %+v", d.Activity)
	}
}
