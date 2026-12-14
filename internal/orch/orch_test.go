package orch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/execx"
	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

type fake struct {
	mu     sync.Mutex
	state  map[string]env.Container
	specs  map[string]env.Spec
	execs  [][]string
	stdins []string
}

func (f *fake) Name() string                                       { return "fake" }
func (f *fake) Detect(context.Context) (env.Info, error)           { return env.Info{}, nil }
func (f *fake) ImagePresent(context.Context, string) (bool, error) { return true, nil }
func (f *fake) Create(_ context.Context, s env.Spec) error {
	if _, err := env.CreateArgs(s, false, false); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state[s.Name] = env.Container{Name: s.Name, State: "running", Instance: s.Labels[env.LabelInstance]}
	f.specs[s.Name] = s
	return nil
}
func (f *fake) Exec(_ context.Context, name string, argv []string, o env.ExecOpts) (execx.Result, error) {
	var in []byte
	if o.Stdin != nil {
		in, _ = io.ReadAll(o.Stdin)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.execs = append(f.execs, append([]string{name}, argv...))
	f.stdins = append(f.stdins, string(in))
	if len(argv) > 1 && argv[1] == "capture" {
		return execx.Result{Stdout: []byte("line1\nline2\n> ready\n")}, nil
	}
	if argv[0] == "cat" {
		return execx.Result{Stdout: []byte("PIXELS")}, nil
	}
	if len(argv) > 3 && argv[0] == "sh" && argv[3] == "brine-checkpoint" {
		return execx.Result{Stdout: []byte(strings.Repeat("c", 40) + " " + strings.Repeat("d", 40) + "\n")}, nil
	}
	return execx.Result{}, nil
}
func (f *fake) set(n, st string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.state[n]
	c.State = st
	f.state[n] = c
	return nil
}
func (f *fake) Pause(_ context.Context, n string) error   { return f.set(n, "paused") }
func (f *fake) Unpause(_ context.Context, n string) error { return f.set(n, "running") }
func (f *fake) Stop(_ context.Context, n string) error    { return f.set(n, "exited") }
func (f *fake) Start(_ context.Context, n string) error   { return f.set(n, "running") }
func (f *fake) Remove(_ context.Context, n string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.state, n)
	return nil
}
func (f *fake) List(context.Context) ([]env.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []env.Container
	for _, c := range f.state {
		out = append(out, c)
	}
	return out, nil
}
func (f *fake) Stats(context.Context, []string) (map[string]env.Stats, error) { return nil, nil }
func (f *fake) AttachCommand(string) (string, []string, []string, error) {
	return "", nil, nil, nil
}
func (f *fake) RunCommand(env.Spec) (string, []string, []string, error) { return "", nil, nil, nil }

func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init"},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

type rig struct {
	o    *Orchestrator
	m    *session.Manager
	fb   *fake
	st   *store.Store
	tok  *Tokens
	srv  *httptest.Server
	data string
}

func setup(t *testing.T) *rig {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fb := &fake{state: map[string]env.Container{}, specs: map[string]env.Spec{}}
	m := session.New(st, fb, gitx.New(), session.Config{DataDir: data, Image: "img:test", MaxActive: 8})
	if _, err := m.AddProject(context.Background(), gitRepo(t), "api"); err != nil {
		t.Fatal(err)
	}
	tok, err := LoadTokens(filepath.Join(data, "mcp.key"), st)
	if err != nil {
		t.Fatal(err)
	}
	tok.AgentSession = func(ctx context.Context, id string) (string, bool) {
		x, err := m.Get(ctx, id)
		if err != nil || !m.IsAgent(ctx, x) || x.Status == store.StatusTrashed {
			return "", false
		}
		return x.Name, true
	}
	m.SetAgent(session.AgentConfig{MCPURL: "http://host.docker.internal:7434/mcp", Token: tok.Agent})
	o := &Orchestrator{M: m, Gate: &Gate{St: st, Wait: 300 * time.Millisecond}, Version: "test", DataDir: data}
	srv := httptest.NewServer(o.MCPHandler(tok))
	t.Cleanup(srv.Close)
	return &rig{o: o, m: m, fb: fb, st: st, tok: tok, srv: srv, data: data}
}

func TestNeeds(t *testing.T) {
	want := map[Mode][4]bool{
		ModeAsk:       {false, true, true, true},
		ModeAssist:    {false, false, true, true},
		ModeAutopilot: {false, false, false, true},
	}
	for m, w := range want {
		for r := RiskRead; r <= RiskAlways; r++ {
			if Needs(m, r) != w[r] {
				t.Errorf("Needs(%s, %d) = %v", m, r, !w[r])
			}
		}
	}
}

func TestApprovalFlow(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	g := r.o.Gate
	if g.Mode(ctx) != ModeAssist {
		t.Fatal("default mode is not assist")
	}
	req := Request{Actor: "mcp", Action: "stop_session", Target: "x", Summary: "Stop x", Risk: RiskChange, Args: map[string]string{"session": "x"}}
	if how, err := g.Check(ctx, Request{Action: "create_session", Risk: RiskAct}); err != nil || how != "auto" {
		t.Fatalf("act in assist: %q %v", how, err)
	}
	_, err := g.Check(ctx, req)
	var p *PendingError
	if !errors.As(err, &p) {
		t.Fatalf("want pending, got %v", err)
	}
	// the same call finds the same request; approving it in the meantime lets it through
	go func() {
		time.Sleep(50 * time.Millisecond)
		if _, err := g.Decide(ctx, p.ID, true, "user"); err != nil {
			t.Error(err)
		}
	}()
	if how, err := g.Check(ctx, req); err != nil || how != "approved" {
		t.Fatalf("after approve: %q %v", how, err)
	}
	// an approval covers one call only
	_, err = g.Check(ctx, req)
	var p2 *PendingError
	if !errors.As(err, &p2) || p2.ID == p.ID {
		t.Fatalf("second call: %v", err)
	}
	if _, err := g.Decide(ctx, p2.ID, false, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Check(ctx, req); !errors.Is(err, ErrDenied) {
		t.Fatalf("after deny: %v", err)
	}
	// a denial is final for that request, and asking again at once is refused
	if _, err := g.Decide(ctx, p2.ID, true, "user"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("re-decide: %v", err)
	}
	if _, err := g.Check(ctx, req); !errors.Is(err, ErrDenied) {
		t.Fatalf("re-ask: %v", err)
	}
	// autopilot still asks for the hard limits
	g.SetMode(ctx, ModeAutopilot, "user")
	if how, _ := g.Check(ctx, req); how != "auto" {
		t.Fatal("autopilot asked for a change")
	}
	if _, err := g.Check(ctx, Request{Action: "host_exec", Risk: RiskAlways, Args: 1}); !errors.As(err, &p) {
		t.Fatalf("host_exec in autopilot: %v", err)
	}
	log, _ := r.st.Audit(ctx, 0, 100)
	if len(log) < 5 {
		t.Fatalf("audit: %d entries", len(log))
	}
}

func rpc(t *testing.T, r *rig, token, method string, params any) (int, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest("POST", r.srv.URL+"/mcp", bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func callTool(t *testing.T, r *rig, token, name string, args any) (string, bool) {
	t.Helper()
	code, out := rpc(t, r, token, "tools/call", map[string]any{"name": name, "arguments": args})
	if code != 200 {
		t.Fatalf("%s: HTTP %d", name, code)
	}
	res := out["result"].(map[string]any)
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	isErr, _ := res["isError"].(bool)
	return text, isErr
}

func TestMCP(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	ext := r.tok.External(ctx)

	if code, _ := rpc(t, r, "", "initialize", nil); code != 401 {
		t.Fatalf("no token: %d", code)
	}
	if code, _ := rpc(t, r, "brine_mcp_nope", "initialize", nil); code != 401 {
		t.Fatalf("bad token: %d", code)
	}
	req, _ := http.NewRequest("POST", r.srv.URL+"/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+ext)
	req.Header.Set("Origin", "https://evil.example")
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 403 {
		t.Fatalf("foreign origin: %d", resp.StatusCode)
	}
	_, init := rpc(t, r, ext, "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if init["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize: %v", init)
	}
	_, unk := rpc(t, r, ext, "server/discover", nil)
	if unk["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatalf("unknown method: %v", unk)
	}
	_, list := rpc(t, r, ext, "tools/list", nil)
	if n := len(list["result"].(map[string]any)["tools"].([]any)); n != 17 {
		t.Fatalf("tools: %d", n)
	}

	// Answers are JSON objects (Gemini CLI rejects bare arrays).
	if text, isErr := callTool(t, r, ext, "list_projects", nil); isErr || !strings.Contains(text, `"api"`) || !strings.HasPrefix(text, `{`) {
		t.Fatalf("list_projects: %s", text)
	}
	if text, isErr := callTool(t, r, ext, "list_sessions", nil); isErr || !strings.HasPrefix(text, `{`) || !strings.Contains(text, `"sessions"`) {
		t.Fatalf("list_sessions: %s", text)
	}
	if text, isErr := callTool(t, r, ext, "create_session", map[string]any{"project": "api", "cli": "shell", "name": "w1"}); isErr {
		t.Fatalf("create: %s", text)
	}
	if text, isErr := callTool(t, r, ext, "send_input", map[string]any{"session": "w1", "text": "build it"}); isErr {
		t.Fatalf("send: %s", text)
	}
	r.fb.mu.Lock()
	last := r.fb.execs[len(r.fb.execs)-1]
	stdin := r.fb.stdins[len(r.fb.stdins)-1]
	r.fb.mu.Unlock()
	if strings.Join(last[1:], " ") != "brine-launch send --key Enter" || stdin != "build it" {
		t.Fatalf("send exec: %v %q", last, stdin)
	}
	if text, isErr := callTool(t, r, ext, "read_output", map[string]any{"session": "w1", "lines": 1}); isErr || text != "> ready" {
		t.Fatalf("read_output: %q", text)
	}
	if _, isErr := callTool(t, r, ext, "send_input", map[string]any{"session": "w1", "bogus": 1}); !isErr {
		t.Fatal("unknown argument accepted")
	}

	// stop asks in assist mode
	text, isErr := callTool(t, r, ext, "stop_session", map[string]any{"session": "w1"})
	if !isErr || !strings.Contains(text, "waiting for the user's approval") {
		t.Fatalf("stop: %s", text)
	}
	pend, _ := r.st.Approvals(ctx, store.ApprovalPending, 10)
	if len(pend) != 1 || pend[0].Actor != "mcp" || pend[0].Summary != "Stop session w1" {
		t.Fatalf("pending: %+v", pend)
	}
	r.o.Gate.Decide(ctx, pend[0].ID, true, "user")
	if text, isErr := callTool(t, r, ext, "stop_session", map[string]any{"session": "w1"}); isErr {
		t.Fatalf("stop after approval: %s", text)
	}
	if x, _ := r.m.Get(ctx, "w1"); x.Status != store.StatusStopped {
		t.Fatalf("status %s", x.Status)
	}

	// take-over keeps orchestrators off
	r.m.Do(ctx, "w1", session.Start)
	r.m.SetTakenOver(ctx, "w1", true)
	if text, isErr := callTool(t, r, ext, "send_input", map[string]any{"session": "w1", "text": "x"}); !isErr || !strings.Contains(text, "taken over") {
		t.Fatalf("taken over: %s", text)
	}

	// the agent: its own token, and it cannot drive itself
	ag, err := r.m.AskBrine(ctx, "shell")
	if err != nil {
		t.Fatal(err)
	}
	r.fb.mu.Lock()
	sp := r.fb.specs[ag.ContainerName]
	agentStdin := ""
	for i, e := range r.fb.execs {
		if e[0] == ag.ContainerName && len(e) > 2 && e[2] == "start" {
			agentStdin = r.fb.stdins[i]
		}
	}
	r.fb.mu.Unlock()
	if !sp.HostGateway || sp.Env["BRINE_MCP_URL"] == "" || !strings.Contains(agentStdin, "BRINE_MCP_TOKEN="+r.tok.Agent(ag.ID)) {
		t.Fatalf("agent spec %+v stdin %q", sp, agentStdin)
	}
	for _, v := range sp.Env {
		if strings.Contains(v, "brine_agent_") {
			t.Fatal("agent token in container env")
		}
	}
	at := r.tok.Agent(ag.ID)
	if text, isErr := callTool(t, r, at, "send_input", map[string]any{"session": ag.Name, "text": "x"}); !isErr || !strings.Contains(text, "agent sessions") {
		t.Fatalf("self: %s", text)
	}
	if text, _ := callTool(t, r, at, "list_sessions", nil); strings.Contains(text, ag.Name) {
		t.Fatalf("agent listed: %s", text)
	}
	if c, ok := r.tok.Check(ctx, at); !ok || c.Actor != "agent:ask-brine-shell" {
		t.Fatalf("agent caller %+v", c)
	}
	// A file attached to the chat goes to a session, for Brine's own chat only.
	r.m.SetTakenOver(ctx, "w1", false)
	file := map[string]any{"session": "w1", "file": session.FilesDir + "/0123abcd/shot.png"}
	if text, isErr := callTool(t, r, at, "give_file", file); isErr || !session.ValidFile(text) || !strings.HasSuffix(text, "/shot.png") {
		t.Fatalf("give_file: %s", text)
	}
	if text, isErr := callTool(t, r, ext, "give_file", file); !isErr {
		t.Fatalf("give_file from outside: %s", text)
	}
	if text, isErr := callTool(t, r, at, "give_file", map[string]any{"session": "w1", "file": "/home/brine/.claude.json"}); !isErr {
		t.Fatalf("give_file of something else: %s", text)
	}
	// forged agent tokens fail
	if _, ok := r.tok.Check(ctx, "brine_agent_"+ag.ID+"_0000000000000000000000000000000000000000"); ok {
		t.Fatal("forged agent token")
	}
	r.m.Delete(ctx, ag.ID, session.DeleteTrash)
	if _, ok := r.tok.Check(ctx, at); ok {
		t.Fatal("trashed agent's token still works")
	}
	// rotation
	old := ext
	if _, err := r.tok.Rotate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.tok.Check(ctx, old); ok {
		t.Fatal("old token after rotate")
	}
}

func TestGitHubURL(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:acme/api.git":          "https://github.com/acme/api.git",
		"https://github.com/acme/api":          "https://github.com/acme/api.git",
		"https://x-token@github.com/acme/api/": "https://github.com/acme/api.git",
		"ssh://git@github.com/acme/my.repo":    "https://github.com/acme/my.repo.git",
		"https://gitlab.com/acme/api.git":      "",
		"/Users/me/api":                        "",
	} {
		got, ok := GitHubURL(in)
		if got != want || ok != (want != "") {
			t.Errorf("%s → %q %v", in, got, ok)
		}
	}
	for b, ok := range map[string]bool{"brine/api-1": true, "main": true, "-f": false, "a..b": false, "x.lock": false, "a b": false, "": false} {
		if validBranch(b) != ok {
			t.Errorf("validBranch(%q)", b)
		}
	}
}
