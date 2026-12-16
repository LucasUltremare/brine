package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/mcpauth"
	"github.com/LucasUltremare/brine/internal/store"
)

// remoteEnv is a pairEnv with the OAuth server mounted, as in the daemon.
func remoteEnv(t *testing.T) (*pairEnv, *mcpauth.Server, *[]string) {
	e := newPairEnv(t)
	var actors []string
	rs := &mcpauth.Server{St: e.auth.Store, Serve: func(w http.ResponseWriter, r *http.Request, actor string) {
		actors = append(actors, actor)
		w.WriteHeader(200)
	}}
	e.auth.MCP, e.srv.Remote = rs, rs
	return e, rs, &actors
}

// onTailnet sends a request as if it came over Tailscale with HTTPS.
func (e *pairEnv) onTailnet(method, path, cookie, bearer, body, ctype string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://brine-x7k2.tail1234.ts.net"+path, strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("100.64.0.1"), Port: 443}))
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: CookieName, Value: cookie})
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// connectRemote signs a CLI in over the tailnet, approved by the owner, and
// returns its access token.
func connectRemote(t *testing.T, e *pairEnv, rs *mcpauth.Server) string {
	t.Helper()
	w := e.onTailnet("POST", "/oauth/register", "", "", `{"client_name":"Codex","redirect_uris":["http://127.0.0.1:5000/cb"]}`, "application/json")
	var c struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &c)
	if w.Code != 201 {
		t.Fatalf("register: %d %s", w.Code, w.Body)
	}
	verifier := strings.Repeat("v", 60)
	q := url.Values{"response_type": {"code"}, "client_id": {c.ClientID}, "redirect_uri": {"http://127.0.0.1:5000/cb"},
		"code_challenge": {s256ForTest(verifier)}, "code_challenge_method": {"S256"}, "state": {"x"}}
	w = e.onTailnet("GET", "/oauth/authorize?"+q.Encode(), "", "", "", "")
	if w.Code != 302 {
		t.Fatalf("authorize: %d %s", w.Code, w.Body)
	}
	id := strings.TrimPrefix(w.Header().Get("Location"), "/connect?r=")
	bind := w.Result().Cookies()[0]

	// The owner answers through the API, which never says which is right.
	lw := e.do("GET", "127.0.0.1:7433", "/api/v1/mcp/requests", e.owner, "")
	var list struct {
		Requests []map[string]any `json:"requests"`
	}
	_ = json.Unmarshal(lw.Body.Bytes(), &list)
	if lw.Code != 200 || len(list.Requests) != 1 || strings.Contains(lw.Body.String(), `"number"`) {
		t.Fatalf("requests: %d %s", lw.Code, lw.Body)
	}
	sr := httptest.NewRequest("GET", "https://brine-x7k2.tail1234.ts.net/oauth/status?r="+id, nil)
	sr = sr.WithContext(context.WithValue(sr.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("100.64.0.1"), Port: 443}))
	sr.AddCookie(bind)
	sw := httptest.NewRecorder()
	e.h.ServeHTTP(sw, sr)
	var st struct{ Number int }
	_ = json.Unmarshal(sw.Body.Bytes(), &st)
	aw := e.do("POST", "127.0.0.1:7433", "/api/v1/mcp/requests/"+id, e.owner, `{"number":`+strconv.Itoa(st.Number)+`}`)
	if aw.Code != 200 || !strings.Contains(aw.Body.String(), `"approved":true`) {
		t.Fatalf("approve: %d %s", aw.Code, aw.Body)
	}
	cr := httptest.NewRequest("GET", "https://brine-x7k2.tail1234.ts.net/oauth/continue?r="+id, nil)
	cr = cr.WithContext(sr.Context())
	cr.AddCookie(bind)
	cw := httptest.NewRecorder()
	e.h.ServeHTTP(cw, cr)
	loc, _ := url.Parse(cw.Header().Get("Location"))
	form := url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}, "client_id": {c.ClientID},
		"redirect_uri": {"http://127.0.0.1:5000/cb"}, "code_verifier": {verifier}}
	tw := e.onTailnet("POST", "/oauth/token", "", "", form.Encode(), "application/x-www-form-urlencoded")
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(tw.Body.Bytes(), &tok)
	if tw.Code != 200 || tok.AccessToken == "" {
		t.Fatalf("token: %d %s", tw.Code, tw.Body)
	}
	return tok.AccessToken
}

func TestRemoteMCPThroughWrap(t *testing.T) {
	e, rs, actors := remoteEnv(t)
	access := connectRemote(t, e, rs)

	if w := e.onTailnet("POST", "/mcp", "", access, `{}`, "application/json"); w.Code != 200 || (*actors)[0] != "mcp:Codex" {
		t.Fatalf("mcp: %d %v", w.Code, *actors)
	}
	// The MCP token opens /mcp only: not the API, as a header or a cookie.
	for _, p := range []string{"/api/v1/sessions", "/api/v1/auth/check", "/api/v1/mcp/connections"} {
		if w := e.onTailnet("GET", p, "", access, "", ""); w.Code != 401 {
			t.Errorf("%s with the MCP token as bearer: %d", p, w.Code)
		}
		if w := e.onTailnet("GET", p, access, "", "", ""); w.Code != 401 {
			t.Errorf("%s with the MCP token as cookie: %d", p, w.Code)
		}
	}
	// A device's token does not open /mcp.
	dev := e.pairAs("full", "Phone")
	if w := e.onTailnet("POST", "/mcp", dev, dev, `{}`, "application/json"); w.Code != 401 {
		t.Fatalf("device token on /mcp: %d", w.Code)
	}
	// The connection is listed and can be removed by a full device.
	w := e.do("GET", "192.168.1.20:7433", "/api/v1/mcp/connections", dev, "")
	var cs struct {
		Connections []store.MCPGrant `json:"connections"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &cs)
	if w.Code != 200 || len(cs.Connections) != 1 || cs.Connections[0].Name != "Codex" ||
		strings.Contains(w.Body.String(), "client_id") {
		t.Fatalf("connections: %d %s", w.Code, w.Body)
	}
	if w := e.do("DELETE", "192.168.1.20:7433", "/api/v1/mcp/connections/"+cs.Connections[0].ID, dev, ""); w.Code != 204 {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
	if w := e.onTailnet("POST", "/mcp", "", access, `{}`, "application/json"); w.Code != 401 {
		t.Fatalf("after removal: %d", w.Code)
	}
}

func TestRemoteViewOnly(t *testing.T) {
	e, rs, _ := remoteEnv(t)
	const lan = "192.168.1.20:7433"
	view := e.pairAs("view", "TV")
	w := e.onTailnet("POST", "/oauth/register", "", "", `{"client_name":"Gemini","redirect_uris":["http://localhost:7777/oauth/callback"]}`, "application/json")
	var c struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &c)
	q := url.Values{"response_type": {"code"}, "client_id": {c.ClientID}, "redirect_uri": {"http://localhost:7777/oauth/callback"},
		"code_challenge": {s256ForTest(strings.Repeat("v", 60))}, "code_challenge_method": {"S256"}}
	if w := e.onTailnet("GET", "/oauth/authorize?"+q.Encode(), "", "", "", ""); w.Code != 302 {
		t.Fatalf("authorize: %d", w.Code)
	}
	id := rs.Pending()[0].ID
	for _, c := range []struct{ m, p, body string }{
		{"GET", "/api/v1/mcp/requests", ""},
		{"POST", "/api/v1/mcp/requests/" + id, `{"number":0}`},
		{"GET", "/api/v1/mcp/connections", ""},
		{"DELETE", "/api/v1/mcp/connections/m-1", ""},
	} {
		if w := e.do(c.m, lan, c.p, view, c.body); w.Code != 403 {
			t.Errorf("view-only %s %s: %d", c.m, c.p, w.Code)
		}
	}
	// Still waiting: the viewer could not answer it.
	if len(rs.Pending()) != 1 {
		t.Fatal("a view-only device answered")
	}
	// Even if Wrap let it through, the handler says no.
	r := httptest.NewRequest("GET", "/api/v1/mcp/requests", nil)
	r = r.WithContext(context.WithValue(r.Context(), identityKey{}, Identity{DeviceID: "d-1", ReadOnly: true}))
	rw := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rw, r)
	if rw.Code != 403 {
		t.Fatalf("handler let a viewer list requests: %d", rw.Code)
	}
}

func TestRemotePathsNeverServeUI(t *testing.T) {
	e := newPairEnv(t) // no MCP server: --mcp-listen off
	for _, p := range []string{"/mcp", "/.well-known/oauth-authorization-server", "/.well-known/anything", "/oauth/authorize"} {
		if w := e.onTailnet("GET", p, "", "", "", ""); w.Code != 404 {
			t.Errorf("%s with remote MCP off: %d", p, w.Code)
		}
	}
	e, _, _ = remoteEnv(t)
	if w := e.onTailnet("GET", "/.well-known/security.txt", "", "", "", ""); w.Code != 404 {
		t.Errorf("unknown well-known: %d", w.Code)
	}
	if w := e.onTailnet("GET", "/connect", "", "", "", ""); w.Code != 204 {
		t.Errorf("the connect page is the UI's: %d", w.Code)
	}
	// The Host allowlist still applies.
	r := httptest.NewRequest("GET", "http://evil.example/.well-known/oauth-authorization-server", nil)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("foreign host: %d", w.Code)
	}
}

func s256ForTest(v string) string {
	h := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(h[:])
}
