package api

import (
	"context"
	"encoding/json"
	"os/exec"
	"testing"

	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// rulesEnv is a paired server with sessions and the orchestrator, and one
// project, "demo".
func rulesEnv(t *testing.T) (*pairEnv, store.Project) {
	t.Helper()
	e := newPairEnv(t)
	repo := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}, {"-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "i"}} {
		c := exec.Command("git", a...)
		c.Dir = repo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	m := session.New(e.auth.Store, &okBackend{names: map[string]string{}}, gitx.New(), session.Config{DataDir: t.TempDir(), Image: "img", MaxActive: 1})
	p, err := m.AddProject(context.Background(), repo, "demo")
	if err != nil {
		t.Fatal(err)
	}
	e.srv.M = m
	e.srv.Orch = &orch.Orchestrator{M: m, Gate: &orch.Gate{St: e.auth.Store}}
	return e, p
}

func TestAgentProjectRule(t *testing.T) {
	e, p := rulesEnv(t)
	ctx := context.Background()
	const lan = "192.168.1.20:7433"
	full := e.pairAs("full", "Laptop")
	path := "/api/v1/projects/" + p.ID + "/agent-rule"
	rules := func(cookie string) map[string]orch.ProjectRule {
		w := e.do("GET", lan, "/api/v1/agent", cookie, "")
		if w.Code != 200 {
			t.Fatalf("get agent: %d %s", w.Code, w.Body)
		}
		var info struct{ Rules map[string]orch.ProjectRule }
		_ = json.Unmarshal(w.Body.Bytes(), &info)
		return info.Rules
	}
	audit := func() []store.AuditEntry {
		l, _ := e.auth.Store.Audit(ctx, 0, 50)
		return l
	}

	// No rule configured: none listed.
	if r := rules(full); len(r) != 0 {
		t.Fatalf("default rules: %+v", r)
	}
	if w := e.do("PUT", lan, path, full, `{"sessions":"ask","max_running":2}`); w.Code != 200 {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	want := orch.ProjectRule{Sessions: orch.AccessAsk, MaxRunning: 2}
	if r := rules(full); r[p.ID] != want {
		t.Fatalf("rules: %+v", r)
	}
	l := audit()
	if len(l) != 1 || l[0].Action != "set_project_rule" || l[0].Target != "demo" || l[0].Actor != "user (Laptop)" {
		t.Fatalf("audit: %+v", l)
	}

	// Bad values and unknown projects are refused, and change nothing.
	for _, c := range []struct {
		path, body string
		code       int
	}{
		{path, `{"sessions":"sometimes"}`, 400},
		{path, `{"max_running":-1}`, 400},
		{path, `{"max_running":1000}`, 400},
		{path, `{"sessions":"never","extra":1}`, 400},
		{"/api/v1/projects/p-nope/agent-rule", `{"sessions":"never"}`, 404},
	} {
		if w := e.do("PUT", lan, c.path, full, c.body); w.Code != c.code {
			t.Errorf("%s %s: %d %s", c.path, c.body, w.Code, w.Body)
		}
	}
	if r := rules(full); r[p.ID] != want || len(audit()) != 1 {
		t.Fatalf("refused changes applied: %+v", r)
	}

	// Back to the default: no longer listed.
	if w := e.do("PUT", lan, path, full, `{"sessions":"allow","max_running":0}`); w.Code != 200 {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	if r := rules(full); len(r) != 0 {
		t.Fatalf("after reset: %+v", r)
	}
}

// A view-only device sees the rules but cannot change them.
func TestViewerCannotChangeProjectRule(t *testing.T) {
	e, p := rulesEnv(t)
	ctx := context.Background()
	const lan = "192.168.1.20:7433"
	if err := e.srv.Orch.Gate.SetProjectRule(ctx, p.ID, p.Name, orch.ProjectRule{Sessions: orch.AccessNever}, "user"); err != nil {
		t.Fatal(err)
	}
	before, _ := e.auth.Store.Audit(ctx, 0, 50)
	tv := e.pairAs("view", "TV")
	if w := e.do("GET", lan, "/api/v1/agent", tv, ""); w.Code != 200 {
		t.Fatalf("viewer read: %d", w.Code)
	}
	for _, body := range []string{`{"sessions":"allow"}`, `{"max_running":5}`} {
		if w := e.do("PUT", lan, "/api/v1/projects/"+p.ID+"/agent-rule", tv, body); w.Code != 403 {
			t.Errorf("viewer changed a rule: %d %s", w.Code, w.Body)
		}
	}
	if r := e.srv.Orch.Gate.ProjectRule(ctx, p.ID); r.Sessions != orch.AccessNever || r.MaxRunning != 0 {
		t.Fatalf("rule after viewer: %+v", r)
	}
	if after, _ := e.auth.Store.Audit(ctx, 0, 50); len(after) != len(before) {
		t.Fatalf("viewer attempt audited as a change: %d → %d", len(before), len(after))
	}
}
