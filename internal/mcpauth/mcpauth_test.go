package mcpauth

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/store"
)

type env struct {
	t      *testing.T
	s      *Server
	srv    *httptest.Server
	st     *store.Store
	now    time.Time
	mu     sync.Mutex
	audit  []store.AuditEntry
	asked  []string
	actors []string
	// block, when set, makes /mcp calls wait until their context ends.
	block chan struct{}
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{t: t, st: st, now: time.Now()}
	e.s = &Server{St: st,
		Now: func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now },
		Audit: func(_ context.Context, a store.AuditEntry) {
			e.mu.Lock()
			e.audit = append(e.audit, a)
			e.mu.Unlock()
		},
		Ask: func(_ context.Context, id, name string) { e.mu.Lock(); e.asked = append(e.asked, name); e.mu.Unlock() },
		Serve: func(w http.ResponseWriter, r *http.Request, actor string) {
			e.mu.Lock()
			e.actors = append(e.actors, actor)
			block := e.block
			e.mu.Unlock()
			if r.Header.Get("Authorization") != "" {
				t.Error("the token reached the MCP handler")
			}
			if block != nil {
				close(block)
				<-r.Context().Done()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"cancelled"}]}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		}}
	e.srv = httptest.NewServer(e.s)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

// browser follows nothing by itself and keeps cookies, like the CLI's browser.
func (e *env) browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (e *env) url(p string) string { return e.srv.URL + p }

func readJSON(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v: %s", resp.Request.URL.Path, err, b)
	}
}

const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk-abcdefgh"

func (e *env) register(redirects ...string) string {
	e.t.Helper()
	b, _ := json.Marshal(map[string]any{"client_name": "Claude Code (brine)", "redirect_uris": redirects,
		"grant_types": []string{"authorization_code", "refresh_token"}, "token_endpoint_auth_method": "none"})
	resp, err := http.Post(e.url(pathRegister), "application/json", strings.NewReader(string(b)))
	if err != nil {
		e.t.Fatal(err)
	}
	if resp.StatusCode != 201 {
		b, _ := io.ReadAll(resp.Body)
		e.t.Fatalf("register: %d %s", resp.StatusCode, b)
	}
	var c struct {
		ClientID string `json:"client_id"`
	}
	readJSON(e.t, resp, &c)
	return c.ClientID
}

type flow struct {
	client, redirect, state string
	browser                 *http.Client
	id                      string
}

func (e *env) authorizeURL(f *flow, extra url.Values) string {
	q := url.Values{"response_type": {"code"}, "client_id": {f.client}, "redirect_uri": {f.redirect}, "state": {f.state},
		"code_challenge": {s256(verifier)}, "code_challenge_method": {"S256"}, "resource": {e.srv.URL + "/mcp"}, "scope": {"mcp"}}
	for k, v := range extra {
		q[k] = v
	}
	return e.url(pathAuthorize) + "?" + q.Encode()
}

// start opens the authorization URL in a new browser and returns the request.
func (e *env) start(client, redirect string) *flow {
	e.t.Helper()
	f := &flow{client: client, redirect: redirect, state: "st-1", browser: e.browser()}
	resp, err := f.browser.Get(e.authorizeURL(f, nil))
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode != 302 || !strings.HasPrefix(loc, "/connect?r=") {
		e.t.Fatalf("authorize: %d %q", resp.StatusCode, loc)
	}
	f.id = strings.TrimPrefix(loc, "/connect?r=")
	return f
}

func (e *env) status(f *flow) (int, map[string]any) {
	resp, err := f.browser.Get(e.url(pathStatus + "?r=" + f.id))
	if err != nil {
		e.t.Fatal(err)
	}
	var m map[string]any
	readJSON(e.t, resp, &m)
	return resp.StatusCode, m
}

// finish follows /oauth/continue and returns where the browser went.
func (e *env) finish(f *flow) (int, *url.URL) {
	e.t.Helper()
	resp, err := f.browser.Get(e.url(pathContinue + "?r=" + f.id))
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	u, _ := url.Parse(resp.Header.Get("Location"))
	return resp.StatusCode, u
}

func (e *env) rightNumber(f *flow) int {
	e.t.Helper()
	code, m := e.status(f)
	if code != 200 {
		e.t.Fatalf("status: %d %v", code, m)
	}
	return int(m["number"].(float64))
}

func (e *env) tokenReq(form url.Values) (int, map[string]any) {
	e.t.Helper()
	resp, err := http.PostForm(e.url(pathToken), form)
	if err != nil {
		e.t.Fatal(err)
	}
	var m map[string]any
	readJSON(e.t, resp, &m)
	return resp.StatusCode, m
}

func (e *env) exchange(f *flow, code string, verifier string) (int, map[string]any) {
	return e.tokenReq(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {f.client},
		"redirect_uri": {f.redirect}, "code_verifier": {verifier}, "resource": {e.srv.URL + "/mcp"}})
}

func (e *env) callMCP(token string) *http.Response {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.url("/mcp"), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

// connect runs the whole flow and returns the token response.
func (e *env) connect() (*flow, map[string]any) {
	e.t.Helper()
	client := e.register("http://localhost:33418/callback")
	f := e.start(client, "http://localhost:51234/callback") // another port: allowed
	if _, err := e.s.Decide(context.Background(), f.id, e.rightNumber(f), "user (Phone)"); err != nil {
		e.t.Fatal(err)
	}
	code, u := e.finish(f)
	if code != 302 || u.Host != "localhost:51234" || u.Query().Get("state") != "st-1" || u.Query().Get("code") == "" {
		e.t.Fatalf("continue: %d %v", code, u)
	}
	status, tok := e.exchange(f, u.Query().Get("code"), verifier)
	if status != 200 {
		e.t.Fatalf("token: %d %v", status, tok)
	}
	return f, tok
}

func TestFullFlow(t *testing.T) {
	e := newEnv(t)

	// Without a token: 401 pointing at the metadata.
	resp := e.callMCP("")
	resp.Body.Close()
	wa := resp.Header.Get("WWW-Authenticate")
	if resp.StatusCode != 401 || !strings.Contains(wa, `resource_metadata="`+e.srv.URL+`/.well-known/oauth-protected-resource/mcp"`) {
		t.Fatalf("no token: %d %q", resp.StatusCode, wa)
	}
	var prm map[string]any
	r2, _ := http.Get(e.url("/.well-known/oauth-protected-resource/mcp"))
	readJSON(t, r2, &prm)
	if prm["resource"] != e.srv.URL+"/mcp" || prm["authorization_servers"].([]any)[0] != e.srv.URL {
		t.Fatalf("resource metadata: %v", prm)
	}
	var asm map[string]any
	r3, _ := http.Get(e.url("/.well-known/oauth-authorization-server"))
	readJSON(t, r3, &asm)
	if asm["issuer"] != e.srv.URL || asm["registration_endpoint"] != e.srv.URL+"/oauth/register" ||
		asm["code_challenge_methods_supported"].([]any)[0] != "S256" {
		t.Fatalf("server metadata: %v", asm)
	}
	if r, _ := http.Get(e.url("/.well-known/openid-configuration")); r.StatusCode != 404 {
		t.Fatalf("unknown well-known: %d", r.StatusCode)
	}

	client := e.register("http://localhost:33418/callback")
	f := e.start(client, "http://localhost:33418/callback")
	// The devices see three choices, not which one is right.
	p := e.s.Pending()
	if len(p) != 1 || p[0].Name != "Claude Code (brine)" || len(e.asked) != 1 {
		t.Fatalf("pending: %+v asked %v", p, e.asked)
	}
	b, _ := json.Marshal(p[0])
	if strings.Contains(string(b), "number\"") {
		t.Fatalf("pending leaks the number: %s", b)
	}
	right := e.rightNumber(f)
	found := false
	for _, o := range p[0].Options {
		found = found || o == right
	}
	if !found || right < 10 || right > 99 {
		t.Fatalf("options %v, right %d", p[0].Options, right)
	}
	// Still waiting: back to the page.
	if code, u := e.finish(f); code != 302 || u.Path != "/connect" {
		t.Fatalf("pending continue: %d %v", code, u)
	}
	ok, err := e.s.Decide(context.Background(), f.id, right, "user (Phone)")
	if !ok || err != nil {
		t.Fatalf("decide: %v %v", ok, err)
	}
	if _, m := e.status(f); m["state"] != "approved" {
		t.Fatalf("status: %v", m)
	}
	code, u := e.finish(f)
	if code != 302 || u.Query().Get("code") == "" || u.Query().Get("iss") != e.srv.URL {
		t.Fatalf("continue: %d %v", code, u)
	}
	status, tok := e.exchange(f, u.Query().Get("code"), verifier)
	if status != 200 || tok["token_type"] != "Bearer" || tok["expires_in"] != float64(3600) {
		t.Fatalf("token: %d %v", status, tok)
	}
	access := tok["access_token"].(string)
	resp = e.callMCP(access)
	resp.Body.Close()
	if resp.StatusCode != 200 || e.actors[0] != "mcp:Claude Code (brine)" {
		t.Fatalf("mcp: %d %v", resp.StatusCode, e.actors)
	}
	cs, _ := e.s.Connections(context.Background())
	if len(cs) != 1 || cs[0].ApprovedBy != "user (Phone)" {
		t.Fatalf("connections: %+v", cs)
	}

	// The refresh token rotates.
	status, tok2 := e.tokenReq(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok["refresh_token"].(string)},
		"client_id": {client}})
	if status != 200 || tok2["refresh_token"] == tok["refresh_token"] {
		t.Fatalf("refresh: %d %v", status, tok2)
	}
	resp = e.callMCP(tok2["access_token"].(string))
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("new access token: %d", resp.StatusCode)
	}
	// The access token expires after an hour.
	e.advance(AccessTTL + time.Second)
	resp = e.callMCP(access)
	resp.Body.Close()
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Fatalf("expired access token: %d", resp.StatusCode)
	}

	// Every step was audited.
	var outcomes []string
	for _, a := range e.audit {
		outcomes = append(outcomes, a.Actor+"|"+a.Outcome)
	}
	if strings.Join(outcomes, ",") != "mcp:Claude Code (brine)|approval requested,user (Phone)|approved" {
		t.Fatalf("audit: %v", outcomes)
	}
}

func TestWrongNumberDenies(t *testing.T) {
	e := newEnv(t)
	client := e.register("http://127.0.0.1:4000/cb")
	f := e.start(client, "http://127.0.0.1:4000/cb")
	right := e.rightNumber(f)
	wrong := 0
	for _, o := range e.s.Pending()[0].Options {
		if o != right {
			wrong = o
		}
	}
	ok, err := e.s.Decide(context.Background(), f.id, wrong, "user (Phone)")
	if ok || err != nil {
		t.Fatalf("wrong number: %v %v", ok, err)
	}
	// A second answer cannot turn it around.
	if _, err := e.s.Decide(context.Background(), f.id, right, "user (Phone)"); err != ErrGone {
		t.Fatalf("decided twice: %v", err)
	}
	code, u := e.finish(f)
	if code != 302 || u.Query().Get("error") != "access_denied" || u.Query().Get("code") != "" {
		t.Fatalf("denied continue: %d %v", code, u)
	}
	if e.audit[len(e.audit)-1].Outcome != "denied: wrong number" {
		t.Fatalf("audit: %+v", e.audit)
	}
}

func TestExpiredRequest(t *testing.T) {
	e := newEnv(t)
	client := e.register("http://127.0.0.1:4000/cb")
	f := e.start(client, "http://127.0.0.1:4000/cb")
	right := e.rightNumber(f)
	e.advance(RequestTTL + time.Second)
	if _, err := e.s.Decide(context.Background(), f.id, right, "user"); err != ErrGone {
		t.Fatalf("expired decide: %v", err)
	}
	if code, _ := e.status(f); code != 404 {
		t.Fatalf("expired status: %d", code)
	}
	if len(e.s.Pending()) != 0 {
		t.Fatal("expired request still pending")
	}
}

func TestReuseAndBinding(t *testing.T) {
	e := newEnv(t)
	client := e.register("http://127.0.0.1:4000/cb")
	f := e.start(client, "http://127.0.0.1:4000/cb")
	// Another browser (no cookie) sees nothing and cannot pick the code up.
	other := &flow{browser: e.browser(), id: f.id}
	if code, _ := e.status(other); code != 404 {
		t.Fatalf("other browser status: %d", code)
	}
	right := e.rightNumber(f)
	if _, err := e.s.Decide(context.Background(), f.id, right, "user"); err != nil {
		t.Fatal(err)
	}
	if code, u := e.finish(other); code != 404 || u.String() != "" {
		t.Fatalf("other browser continue: %d %v", code, u)
	}
	_, u := e.finish(f)
	c := u.Query().Get("code")
	// The request works once.
	if code, _ := e.finish(f); code != 404 {
		t.Fatalf("second continue: %d", code)
	}
	// So does the code: the first exchange wins, the second fails.
	if status, _ := e.exchange(f, c, verifier); status != 200 {
		t.Fatalf("exchange: %d", status)
	}
	if status, m := e.exchange(f, c, verifier); status != 400 || m["error"] != "invalid_grant" {
		t.Fatalf("code reused: %d %v", status, m)
	}
}

func TestCodeExpires(t *testing.T) {
	e := newEnv(t)
	client := e.register("http://127.0.0.1:4000/cb")
	f := e.start(client, "http://127.0.0.1:4000/cb")
	_, _ = e.s.Decide(context.Background(), f.id, e.rightNumber(f), "user")
	_, u := e.finish(f)
	e.advance(CodeTTL + time.Second)
	if status, m := e.exchange(f, u.Query().Get("code"), verifier); status != 400 || m["error"] != "invalid_grant" {
		t.Fatalf("expired code: %d %v", status, m)
	}
}

func TestPKCE(t *testing.T) {
	e := newEnv(t)
	client := e.register("http://127.0.0.1:4000/cb")
	// Without PKCE, or with "plain", the CLI gets an error back.
	for _, extra := range []url.Values{
		{"code_challenge": {""}},
		{"code_challenge_method": {"plain"}, "code_challenge": {verifier}},
	} {
		f := &flow{client: client, redirect: "http://127.0.0.1:4000/cb", state: "s", browser: e.browser()}
		resp, _ := f.browser.Get(e.authorizeURL(f, extra))
		resp.Body.Close()
		u, _ := url.Parse(resp.Header.Get("Location"))
		if resp.StatusCode != 302 || u.Host != "127.0.0.1:4000" || u.Query().Get("error") != "invalid_request" {
			t.Fatalf("no PKCE %v: %d %v", extra, resp.StatusCode, u)
		}
	}
	// A wrong verifier fails, and burns the code.
	f := e.start(client, "http://127.0.0.1:4000/cb")
	_, _ = e.s.Decide(context.Background(), f.id, e.rightNumber(f), "user")
	_, u := e.finish(f)
	if status, m := e.exchange(f, u.Query().Get("code"), strings.Repeat("x", 50)); status != 400 || m["error"] != "invalid_grant" {
		t.Fatalf("wrong verifier: %d %v", status, m)
	}
	if status, _ := e.exchange(f, u.Query().Get("code"), verifier); status != 400 {
		t.Fatalf("code survived a failed exchange: %d", status)
	}
}

func TestRedirects(t *testing.T) {
	e := newEnv(t)
	for _, bad := range []string{"https://evil.example/cb", "http://evil.example/cb", "http://localhost.evil.example/cb",
		"http://user@localhost/cb", "http://127.0.0.2/cb", "http://localhost/cb#x", "javascript:alert(1)"} {
		b, _ := json.Marshal(map[string]any{"client_name": "x", "redirect_uris": []string{bad}})
		resp, _ := http.Post(e.url(pathRegister), "application/json", strings.NewReader(string(b)))
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("registered %q: %d", bad, resp.StatusCode)
		}
	}
	client := e.register("http://localhost:4000/cb", "http://[::1]/cb")
	for _, bad := range []string{"http://evil.example:4000/cb", "http://localhost:4000/other", "http://127.0.0.1:4000/cb",
		"http://localhost:4000/cb?x=1", ""} {
		f := &flow{client: client, redirect: bad, state: "s", browser: e.browser()}
		resp, _ := f.browser.Get(e.authorizeURL(f, nil))
		resp.Body.Close()
		if resp.StatusCode != 400 || resp.Header.Get("Location") != "" {
			t.Errorf("authorize with %q: %d %q", bad, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	e.start(client, "http://[::1]:9999/cb")
	// The resource must be this server's /mcp.
	f := &flow{client: client, redirect: "http://localhost:1/cb", state: "s", browser: e.browser()}
	resp, _ := f.browser.Get(e.authorizeURL(f, url.Values{"resource": {"https://other.example/mcp"}}))
	resp.Body.Close()
	if u, _ := url.Parse(resp.Header.Get("Location")); u.Query().Get("error") != "invalid_target" {
		t.Fatalf("foreign resource: %v", u)
	}
	// An unknown client gets a page, not a redirect.
	f = &flow{client: "mc-nope", redirect: "http://localhost:4000/cb", state: "s", browser: e.browser()}
	resp, _ = f.browser.Get(e.authorizeURL(f, nil))
	resp.Body.Close()
	if resp.StatusCode != 400 || resp.Header.Get("Location") != "" {
		t.Fatalf("unknown client: %d", resp.StatusCode)
	}
}

func TestRefreshReuseRevokes(t *testing.T) {
	e := newEnv(t)
	f, tok := e.connect()
	old := tok["refresh_token"].(string)
	status, tok2 := e.tokenReq(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {old}, "client_id": {f.client}})
	if status != 200 {
		t.Fatalf("refresh: %d", status)
	}
	// The old one again: someone holds a copy. The whole connection goes.
	status, m := e.tokenReq(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {old}, "client_id": {f.client}})
	if status != 400 || m["error"] != "invalid_grant" {
		t.Fatalf("reuse: %d %v", status, m)
	}
	for _, at := range []string{tok["access_token"].(string), tok2["access_token"].(string)} {
		resp := e.callMCP(at)
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatalf("access after reuse: %d", resp.StatusCode)
		}
	}
	if status, _ := e.tokenReq(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok2["refresh_token"].(string)},
		"client_id": {f.client}}); status != 400 {
		t.Fatalf("new refresh after reuse: %d", status)
	}
	if cs, _ := e.s.Connections(context.Background()); len(cs) != 0 {
		t.Fatalf("connections: %+v", cs)
	}
	last := e.audit[len(e.audit)-1]
	if last.Action != "mcp_disconnect" || !strings.Contains(last.Outcome, "used twice") {
		t.Fatalf("audit: %+v", last)
	}
	// Another client's id does not refresh.
	f2, tok3 := e.connect()
	_ = f2
	if status, _ := e.tokenReq(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok3["refresh_token"].(string)},
		"client_id": {"mc-other"}}); status != 400 {
		t.Fatalf("refresh by another client: %d", status)
	}
}

func TestRevokeDuringCall(t *testing.T) {
	e := newEnv(t)
	_, tok := e.connect()
	cs, _ := e.s.Connections(context.Background())
	started := make(chan struct{})
	e.mu.Lock()
	e.block = started
	e.mu.Unlock()
	done := make(chan *http.Response)
	go func() { done <- e.callMCP(tok["access_token"].(string)) }()
	<-started
	if err := e.s.Revoke(context.Background(), cs[0].ID, "user (Laptop)"); err != nil {
		t.Fatal(err)
	}
	select {
	case resp := <-done:
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 401 || strings.Contains(string(b), "cancelled") {
			t.Fatalf("revoked call: %d %s", resp.StatusCode, b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the call went on after the revocation")
	}
	e.mu.Lock()
	e.block = nil
	e.mu.Unlock()
	resp := e.callMCP(tok["access_token"].(string))
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("after revoke: %d", resp.StatusCode)
	}
	if err := e.s.Revoke(context.Background(), cs[0].ID, "user"); err == nil {
		t.Fatal("revoked twice")
	}
	if last := e.audit[len(e.audit)-1]; last.Actor != "user (Laptop)" || last.Action != "mcp_disconnect" {
		t.Fatalf("audit: %+v", last)
	}
}

func TestOtherTokensRefused(t *testing.T) {
	e := newEnv(t)
	for _, tok := range []string{"brine_mcp_0123456789abcdef0123456789abcdef01234567", "brine_agent_s-1_0123456789abcdef",
		"brine_abcdefghijklmnop", "brine_mcpr_" + strings.Repeat("a", 52), "brine_mcpc_" + strings.Repeat("a", 52)} {
		resp := e.callMCP(tok)
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Errorf("%s: %d", tok, resp.StatusCode)
		}
	}
	// A refresh token is not an access token.
	_, tok := e.connect()
	resp := e.callMCP(tok["refresh_token"].(string))
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("refresh token as access: %d", resp.StatusCode)
	}
}

func TestPlainHTTPRefused(t *testing.T) {
	e := newEnv(t)
	lan := &net.TCPAddr{IP: net.ParseIP("192.168.1.20"), Port: 7433}
	for _, p := range []string{"/mcp", "/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server",
		"/oauth/register", "/oauth/authorize", "/oauth/token", "/oauth/status", "/oauth/continue"} {
		r := httptest.NewRequest("GET", "http://192.168.1.20:7433"+p, nil)
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, lan))
		w := httptest.NewRecorder()
		e.s.ServeHTTP(w, r)
		if w.Code != 403 || !strings.Contains(w.Body.String(), "only over HTTPS") {
			t.Errorf("%s over LAN HTTP: %d %s", p, w.Code, w.Body)
		}
	}
	// HTTPS off this computer is fine.
	r := httptest.NewRequest("GET", "https://brine.tail.ts.net/.well-known/oauth-authorization-server", nil)
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("100.64.0.1"), Port: 443}))
	w := httptest.NewRecorder()
	e.s.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"issuer":"https://brine.tail.ts.net"`) {
		t.Fatalf("https: %d %s", w.Code, w.Body)
	}
	// A tunnel's connector on loopback says the visitor used HTTPS.
	r = httptest.NewRequest("GET", "http://brine.example.com/.well-known/oauth-protected-resource", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7433}))
	w = httptest.NewRecorder()
	e.s.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"resource":"https://brine.example.com/mcp"`) {
		t.Fatalf("tunnel: %s", w.Body)
	}
}

func TestLimits(t *testing.T) {
	e := newEnv(t)
	client := e.register("http://127.0.0.1:4000/cb")
	for range maxPending {
		e.start(client, "http://127.0.0.1:4000/cb")
	}
	f := &flow{client: client, redirect: "http://127.0.0.1:4000/cb", state: "s", browser: e.browser()}
	resp, _ := f.browser.Get(e.authorizeURL(f, nil))
	resp.Body.Close()
	if resp.StatusCode != 429 {
		t.Fatalf("too many pending: %d", resp.StatusCode)
	}
	// Registrations are limited too.
	for i := 1; i < maxRegisterWin; i++ {
		e.register("http://127.0.0.1:4000/cb")
	}
	resp, _ = http.Post(e.url(pathRegister), "application/json", strings.NewReader(`{"redirect_uris":["http://127.0.0.1/cb"]}`))
	resp.Body.Close()
	if resp.StatusCode != 429 {
		t.Fatalf("too many registrations: %d", resp.StatusCode)
	}
	// Garbage at the token endpoint does not lock anyone out.
	e.advance(limitWindow + time.Second)
	for range maxFailWin + 5 {
		e.tokenReq(url.Values{"grant_type": {"authorization_code"}, "code": {"brine_mcpc_nope"}, "client_id": {client}})
	}
	e.start(client, "http://127.0.0.1:4000/cb")
	// Wrong numbers lock new sign-ins for a while.
	e.advance(limitWindow + time.Second)
	for range maxFailWin {
		f := e.start(client, "http://127.0.0.1:4000/cb")
		_, _ = e.s.Decide(context.Background(), f.id, 1, "user")
		e.finish(f)
	}
	resp, _ = e.browser().Get(e.authorizeURL(&flow{client: client, redirect: "http://127.0.0.1:4000/cb"}, nil))
	resp.Body.Close()
	if resp.StatusCode != 429 {
		t.Fatalf("after many wrong numbers: %d", resp.StatusCode)
	}
}

func TestForeignOrigin(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/mcp", "/oauth/register", "/oauth/token"} {
		req, _ := http.NewRequest("POST", e.url(p), strings.NewReader(`{}`))
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Content-Type", "application/json")
		resp, _ := http.DefaultClient.Do(req)
		resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Errorf("%s from a foreign origin: %d", p, resp.StatusCode)
		}
	}
	// Token parameters in the URL are refused.
	resp, _ := http.PostForm(e.url(pathToken)+"?code=x", url.Values{"grant_type": {"authorization_code"}})
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("query parameters: %d", resp.StatusCode)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"Claude Code":               "Claude Code",
		"  a\n\tb  ":                "a b",
		"evil\u202ename":            "evilname",
		"x\x00\x1b[31my":            "x[31my",
		"":                          "MCP client",
		"\u200b\u200b":              "MCP client",
		strings.Repeat("n", 100):    strings.Repeat("n", 39) + "…",
		"<script>alert(1)</script>": "<script>alert(1)</script>",
		"Ünïcode ✓":                 "Ünïcode ✓",
		"tab\u00a0nbsp":             "tab nbsp",
		"priv\ue000ate":             "private",
	} {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNumbers(t *testing.T) {
	for range 500 {
		right, opts := numbers()
		seen := map[int]bool{}
		has := false
		for _, o := range opts {
			if o < 10 || o > 99 || seen[o] {
				t.Fatalf("options %v", opts)
			}
			seen[o] = true
			has = has || o == right
		}
		if !has {
			t.Fatalf("right %d not in %v", right, opts)
		}
	}
}
