package mcpauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/store"
)

// Paths served on the web address.
const (
	PathMCP           = "/mcp"
	pathResourceMeta  = "/.well-known/oauth-protected-resource"
	pathServerMeta    = "/.well-known/oauth-authorization-server"
	pathRegister      = "/oauth/register"
	pathAuthorize     = "/oauth/authorize"
	pathStatus        = "/oauth/status"
	pathContinue      = "/oauth/continue"
	pathToken         = "/oauth/token"
	pathConnectPage   = "/connect" // the UI's page that shows the number
	cookiePrefix      = "brine_oauth_"
	maxRegisterBody   = 16 << 10
	maxTokenFormBytes = 16 << 10
)

// Handles reports whether path belongs to this server. Unknown paths under
// /.well-known/ and /oauth/ do too: they answer 404, never the UI.
func Handles(path string) bool {
	return path == PathMCP || strings.HasPrefix(path, "/oauth/") || strings.HasPrefix(path, "/.well-known/")
}

// ServeHTTP routes the endpoints.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch p := r.URL.Path; {
	case p == PathMCP:
		s.serveMCP(w, r)
	case p == pathResourceMeta || p == pathResourceMeta+PathMCP:
		s.resourceMeta(w, r)
	case p == pathServerMeta:
		s.serverMeta(w, r)
	case p == pathRegister:
		s.registerClient(w, r)
	case p == pathAuthorize:
		s.authorize(w, r)
	case p == pathStatus:
		s.status(w, r)
	case p == pathContinue:
		s.continueFlow(w, r)
	case p == pathToken:
		s.token(w, r)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// oauthErr is an RFC 6749 error response.
func oauthErr(w http.ResponseWriter, code int, kind, desc string) {
	writeJSON(w, code, map[string]string{"error": kind, "error_description": desc})
}

// page shows a short message in the browser (the sign-in cannot go on).
func page(w http.ResponseWriter, code int, title, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<title>Brine</title><style>body{font:15px/1.5 system-ui,sans-serif;max-width:34rem;margin:12vh auto;padding:0 1.25rem;` +
		`color:#e6e8ee;background:#0b0d12}h1{font-size:1.25rem;font-weight:600}</style><h1>` + html.EscapeString(title) +
		`</h1><p>` + html.EscapeString(msg) + `</p>`))
}

// needHTTPS refuses plain HTTP off this computer, and says why.
func (s *Server) needHTTPS(w http.ResponseWriter, r *http.Request, browser bool) bool {
	if secureTransport(r) {
		return true
	}
	if browser {
		page(w, http.StatusForbidden, "HTTPS needed", HTTPSOnly)
	} else {
		oauthErr(w, http.StatusForbidden, "invalid_request", HTTPSOnly)
	}
	return false
}

// ---------- metadata ----------

func (s *Server) resourceMeta(w http.ResponseWriter, r *http.Request) {
	if !s.needHTTPS(w, r, false) {
		return
	}
	b := base(r)
	writeJSON(w, 200, map[string]any{
		"resource":                 b + PathMCP,
		"authorization_servers":    []string{b},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         []string{Scope},
		"resource_name":            "Brine",
	})
}

func (s *Server) serverMeta(w http.ResponseWriter, r *http.Request) {
	if !s.needHTTPS(w, r, false) {
		return
	}
	b := base(r)
	writeJSON(w, 200, map[string]any{
		"issuer":                                         b,
		"authorization_endpoint":                         b + pathAuthorize,
		"token_endpoint":                                 b + pathToken,
		"registration_endpoint":                          b + pathRegister,
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"scopes_supported":                               []string{Scope},
		"authorization_response_iss_parameter_supported": true,
	})
}

// ---------- dynamic client registration (RFC 7591) ----------

func (s *Server) registerClient(w http.ResponseWriter, r *http.Request) {
	if !s.needHTTPS(w, r, false) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		oauthErr(w, http.StatusMethodNotAllowed, "invalid_request", "POST the registration")
		return
	}
	if foreignOrigin(r) {
		oauthErr(w, http.StatusForbidden, "invalid_request", "cross-origin request refused")
		return
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		oauthErr(w, http.StatusBadRequest, "invalid_client_metadata", "send JSON")
		return
	}
	var req struct {
		ClientName    string   `json:"client_name"`
		RedirectURIs  []string `json:"redirect_uris"`
		GrantTypes    []string `json:"grant_types"`
		ResponseTypes []string `json:"response_types"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRegisterBody)).Decode(&req); err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_client_metadata", "bad JSON")
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > 5 {
		oauthErr(w, http.StatusBadRequest, "invalid_redirect_uri", "give one to five redirect URIs")
		return
	}
	for _, u := range req.RedirectURIs {
		if _, ok := loopbackRedirect(u); !ok {
			oauthErr(w, http.StatusBadRequest, "invalid_redirect_uri",
				"Brine only sends sign-ins back to this computer's CLI: use http://localhost, http://127.0.0.1 or http://[::1]")
			return
		}
	}
	for _, g := range req.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			oauthErr(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported grant type")
			return
		}
	}
	for _, t := range req.ResponseTypes {
		if t != "code" {
			oauthErr(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported response type")
			return
		}
	}
	now := s.now()
	ctx := r.Context()
	s.mu.Lock()
	ok := s.register.take(now, maxRegisterWin)
	s.mu.Unlock()
	if ok {
		if n, err := s.St.PruneMCPClients(ctx, now.Add(-24*time.Hour)); err != nil || n >= maxUnused {
			ok = false
		}
	}
	if !ok {
		oauthErr(w, http.StatusTooManyRequests, "temporarily_unavailable", "too many registrations; try again in a few minutes")
		return
	}
	c := store.MCPClient{ID: randomID("mc-", 12), Name: CleanName(req.ClientName), RedirectURIs: req.RedirectURIs, CreatedAt: now}
	if err := s.St.AddMCPClient(ctx, c); err != nil {
		oauthErr(w, http.StatusInternalServerError, "server_error", "could not register")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  c.ID,
		"client_id_issued_at":        now.Unix(),
		"client_name":                c.Name,
		"redirect_uris":              c.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// ---------- authorization ----------

// redirectWith sends the browser back to the CLI.
func redirectWith(w http.ResponseWriter, r *http.Request, redirectURI string, v url.Values) {
	u, _ := url.Parse(redirectURI)
	q := u.Query()
	for k, vs := range v {
		for _, x := range vs {
			if x != "" {
				q.Set(k, x)
			}
		}
	}
	// %20, not +: some CLIs show the description without decoding +.
	u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// validResource accepts this server's /mcp (with or without a trailing
// slash). A missing resource means this server too: the tokens only ever
// open its /mcp.
func validResource(r *http.Request, res string) bool {
	return res == "" || strings.TrimSuffix(res, "/") == base(r)+PathMCP
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	if !s.needHTTPS(w, r, true) {
		return
	}
	if r.Method != http.MethodGet {
		page(w, http.StatusMethodNotAllowed, "Sign-in failed", "Open this link in a browser.")
		return
	}
	q := r.URL.Query()
	ctx := r.Context()
	c, err := s.St.MCPClient(ctx, q.Get("client_id"))
	if err != nil {
		page(w, http.StatusBadRequest, "Sign-in failed", "Brine does not know this CLI. Start the sign-in again from the CLI.")
		return
	}
	redirect := q.Get("redirect_uri")
	known := false
	for _, u := range c.RedirectURIs {
		known = known || sameRedirect(redirect, u)
	}
	if !known {
		page(w, http.StatusBadRequest, "Sign-in failed", "The CLI asked Brine to send the sign-in somewhere it did not register. Nothing was sent.")
		return
	}
	state := q.Get("state")
	fail := func(kind, desc string) {
		redirectWith(w, r, redirect, url.Values{"error": {kind}, "error_description": {desc}, "state": {state}, "iss": {base(r)}})
	}
	switch {
	case q.Get("response_type") != "code":
		fail("unsupported_response_type", "only the code flow is supported")
		return
	case q.Get("code_challenge_method") != "S256" || !validPKCE(q.Get("code_challenge")):
		fail("invalid_request", "PKCE with S256 is required")
		return
	case !validResource(r, q.Get("resource")):
		fail("invalid_target", "the resource must be "+base(r)+PathMCP)
		return
	case len(state) > 1024:
		fail("invalid_request", "state too long")
		return
	}
	now := s.now()
	s.mu.Lock()
	s.expireLocked(now)
	busy := len(s.reqs) >= maxPending || s.failures.count(now) >= maxFailWin
	if !busy && !s.started.take(now, maxRequestWin) {
		busy = true
	}
	if busy {
		s.mu.Unlock()
		page(w, http.StatusTooManyRequests, "Try again in a few minutes",
			"Too many sign-ins were started or refused lately. Wait a few minutes, then start it again from the CLI.")
		return
	}
	bind := randomToken("")
	right, opts := numbers()
	req := &request{
		id: randomID("", 16), bind: hash(bind), clientID: c.ID, name: c.Name, redirectURI: redirect, state: state,
		challenge: q.Get("code_challenge"), resource: q.Get("resource"), number: right, options: opts,
		created: now, expires: now.Add(RequestTTL), status: "pending",
	}
	if s.reqs == nil {
		s.reqs = map[string]*request{}
	}
	s.reqs[req.id] = req
	s.mu.Unlock()

	http.SetCookie(w, &http.Cookie{Name: cookiePrefix + req.id, Value: bind, Path: "/oauth/", MaxAge: int(RequestTTL.Seconds()),
		HttpOnly: true, Secure: r.TLS != nil || strings.HasPrefix(base(r), "https:"), SameSite: http.SameSiteLaxMode})
	s.audit(ctx, store.AuditEntry{Actor: "mcp:" + c.Name, Action: "mcp_connect", Target: c.Name, Outcome: "approval requested"})
	if s.Log != nil {
		s.Log.Info("MCP sign-in waiting for a device", "client", c.Name)
	}
	s.publish(EventRequests)
	if s.Ask != nil {
		go s.Ask(context.WithoutCancel(ctx), req.id, c.Name)
	}
	http.Redirect(w, r, pathConnectPage+"?r="+req.id, http.StatusFound)
}

// expireLocked drops requests and codes that ran out.
func (s *Server) expireLocked(now time.Time) {
	for id, q := range s.reqs {
		// Answered ones stay until the browser picks them up or they expire.
		if !now.Before(q.expires) {
			delete(s.reqs, id)
		}
	}
	for h, c := range s.codes {
		if !now.Before(c.expires) {
			delete(s.codes, h)
		}
	}
}

// browserRequest finds the request this browser opened (by its cookie).
func (s *Server) browserRequest(r *http.Request) (*request, bool) {
	id := r.URL.Query().Get("r")
	ck, err := r.Cookie(cookiePrefix + id)
	if id == "" || err != nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	q, ok := s.reqs[id]
	if !ok || !eq(q.bind, hash(ck.Value)) {
		return nil, false
	}
	return q, true
}

// status is polled by the browser page: the number, and whether a device
// answered. Only the browser that opened the request gets it.
func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	if !s.needHTTPS(w, r, false) {
		return
	}
	q, ok := s.browserRequest(r)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "gone"})
		return
	}
	s.mu.Lock()
	out := map[string]any{"name": q.name, "number": q.number, "state": q.status, "expires_at": q.expires}
	s.mu.Unlock()
	writeJSON(w, 200, out)
}

// continueFlow sends the browser back to the CLI once a device answered:
// with a single-use code when approved, with access_denied otherwise.
func (s *Server) continueFlow(w http.ResponseWriter, r *http.Request) {
	if !s.needHTTPS(w, r, true) {
		return
	}
	q, ok := s.browserRequest(r)
	if !ok {
		page(w, http.StatusNotFound, "This sign-in is over",
			"It expired, was already used, or was opened in another browser. Start it again from the CLI.")
		return
	}
	now := s.now()
	s.mu.Lock()
	status := q.status
	if status == "pending" {
		s.mu.Unlock()
		http.Redirect(w, r, pathConnectPage+"?r="+q.id, http.StatusFound)
		return
	}
	delete(s.reqs, q.id) // once
	code := ""
	if status == "approved" {
		code = randomToken(prefixCode)
		if s.codes == nil {
			s.codes = map[string]*authCode{}
		}
		s.codes[string(hash(code))] = &authCode{clientID: q.clientID, redirectURI: q.redirectURI, challenge: q.challenge,
			resource: q.resource, name: q.name, approvedBy: q.decidedBy, expires: now.Add(CodeTTL)}
	}
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookiePrefix + q.id, Value: "", Path: "/oauth/", MaxAge: -1, HttpOnly: true,
		Secure: strings.HasPrefix(base(r), "https:"), SameSite: http.SameSiteLaxMode})
	if code == "" {
		redirectWith(w, r, q.redirectURI, url.Values{"error": {"access_denied"},
			"error_description": {"the request was denied on Brine"}, "state": {q.state}, "iss": {base(r)}})
		return
	}
	redirectWith(w, r, q.redirectURI, url.Values{"code": {code}, "state": {q.state}, "iss": {base(r)}})
}

// ---------- approving (devices and the owner) ----------

// Pending is a sign-in waiting for a device: its three choices, never
// which one is right.
type Pending struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Options   [3]int    `json:"options"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Pending lists the sign-ins waiting for a device.
func (s *Server) Pending() []Pending {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	out := []Pending{}
	for _, q := range s.reqs {
		if q.status == "pending" {
			out = append(out, Pending{ID: q.id, Name: q.name, Options: q.options, CreatedAt: q.created, ExpiresAt: q.expires})
		}
	}
	for i := 1; i < len(out); i++ { // oldest first
		for j := i; j > 0 && out[j].CreatedAt.Before(out[j-1].CreatedAt); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// Decide answers a sign-in with the number the person chose (0 denies). The
// right number approves it; any other denies it for good. by names who
// answered, for the audit log.
func (s *Server) Decide(ctx context.Context, id string, number int, by string) (bool, error) {
	now := s.now()
	s.mu.Lock()
	s.expireLocked(now)
	q, ok := s.reqs[id]
	if !ok || q.status != "pending" {
		s.mu.Unlock()
		return false, ErrGone
	}
	approved := number != 0 && number == q.number
	q.decidedBy = by
	if approved {
		q.status = "approved"
	} else {
		q.status = "denied"
		if number != 0 {
			s.failures = append(s.failures, now)
		}
	}
	name := q.name
	s.mu.Unlock()
	outcome := "approved"
	switch {
	case !approved && number == 0:
		outcome = "denied"
	case !approved:
		outcome = "denied: wrong number"
	}
	s.audit(ctx, store.AuditEntry{Actor: by, Action: "mcp_connect", Target: "mcp:" + name, Outcome: outcome})
	s.publish(EventRequests)
	return approved, nil
}

// ---------- tokens ----------

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if !s.needHTTPS(w, r, false) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		oauthErr(w, http.StatusMethodNotAllowed, "invalid_request", "POST the token request")
		return
	}
	if foreignOrigin(r) {
		oauthErr(w, http.StatusForbidden, "invalid_request", "cross-origin request refused")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTokenFormBytes)
	if err := r.ParseForm(); err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_request", "bad form")
		return
	}
	// Credentials only in the body, never in the URL.
	if len(r.URL.Query()) > 0 {
		oauthErr(w, http.StatusBadRequest, "invalid_request", "send the parameters in the body")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		s.exchangeCode(w, r)
	case "refresh_token":
		s.refresh(w, r)
	default:
		oauthErr(w, http.StatusBadRequest, "unsupported_grant_type", "use authorization_code or refresh_token")
	}
}

// issue creates an access and a refresh token for a connection.
func issue(grantID string, now time.Time) (access, refresh string, rows map[string]store.MCPToken) {
	access, refresh = randomToken(prefixAccess), randomToken(prefixRefresh)
	rows = map[string]store.MCPToken{
		string(hash(access)):  {GrantID: grantID, Kind: store.MCPAccess, ExpiresAt: now.Add(AccessTTL)},
		string(hash(refresh)): {GrantID: grantID, Kind: store.MCPRefresh, ExpiresAt: now.Add(RefreshTTL)},
	}
	return access, refresh, rows
}

func tokenResponse(w http.ResponseWriter, access, refresh string) {
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, 200, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(AccessTTL.Seconds()),
		"refresh_token": refresh, "scope": Scope})
}

func (s *Server) exchangeCode(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	now := s.now()
	h := string(hash(f.Get("code")))
	s.mu.Lock()
	s.expireLocked(now)
	c, ok := s.codes[h]
	delete(s.codes, h) // single use, even when the rest is wrong
	s.mu.Unlock()
	bad := func(desc string) {
		s.fail()
		oauthErr(w, http.StatusBadRequest, "invalid_grant", desc)
	}
	switch {
	case !ok:
		bad("the code is wrong, expired or already used")
	case f.Get("client_id") != c.clientID:
		bad("the code belongs to another client")
	case f.Get("redirect_uri") != c.redirectURI:
		bad("redirect_uri does not match")
	case !validPKCE(f.Get("code_verifier")) || !eq([]byte(s256(f.Get("code_verifier"))), []byte(c.challenge)):
		bad("PKCE verification failed")
	case f.Get("resource") != "" && strings.TrimSuffix(f.Get("resource"), "/") != base(r)+PathMCP:
		bad("wrong resource")
	case c.resource != "" && f.Get("resource") != "" && f.Get("resource") != c.resource:
		bad("wrong resource")
	default:
		g := store.MCPGrant{ID: randomID("m-", 8), ClientID: c.clientID, Name: c.name, ApprovedBy: c.approvedBy, CreatedAt: now}
		access, refresh, rows := issue(g.ID, now)
		if err := s.St.AddMCPGrant(r.Context(), g, rows); err != nil {
			oauthErr(w, http.StatusInternalServerError, "server_error", "could not save the connection")
			return
		}
		if s.Log != nil {
			s.Log.Info("MCP client connected over OAuth", "client", g.Name, "connection", g.ID)
		}
		s.publish(EventConnections)
		tokenResponse(w, access, refresh)
	}
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	ctx := r.Context()
	now := s.now()
	old := hash(f.Get("refresh_token"))
	g, t, err := s.St.MCPTokenGrant(ctx, old, store.MCPRefresh, now)
	if err != nil {
		s.fail()
		oauthErr(w, http.StatusBadRequest, "invalid_grant", "the refresh token is wrong, expired or revoked")
		return
	}
	if f.Get("client_id") != g.ClientID {
		s.fail()
		oauthErr(w, http.StatusBadRequest, "invalid_grant", "the refresh token belongs to another client")
		return
	}
	if res := f.Get("resource"); res != "" && strings.TrimSuffix(res, "/") != base(r)+PathMCP {
		oauthErr(w, http.StatusBadRequest, "invalid_target", "wrong resource")
		return
	}
	reused := t.UsedAt != nil
	var access, refresh string
	if !reused {
		var rows map[string]store.MCPToken
		access, refresh, rows = issue(g.ID, now)
		err = s.St.RotateMCPRefresh(ctx, old, now, rows)
		reused = errors.Is(err, store.ErrTokenUsed)
	}
	if reused {
		// Two holders of one refresh token: one of them stole it. Cut the
		// connection off; the real CLI signs in again.
		_ = s.revoke(ctx, g, "brine", "revoked: a refresh token was used twice")
		oauthErr(w, http.StatusBadRequest, "invalid_grant", "this refresh token was already used; the connection was revoked")
		return
	}
	if err != nil {
		oauthErr(w, http.StatusInternalServerError, "server_error", "could not renew the token")
		return
	}
	tokenResponse(w, access, refresh)
}

// ---------- connections ----------

// Connections lists the computers connected over OAuth.
func (s *Server) Connections(ctx context.Context) ([]store.MCPGrant, error) {
	return s.St.MCPGrants(ctx)
}

// Revoke disconnects a computer at once, calls in progress included.
func (s *Server) Revoke(ctx context.Context, id, by string) error {
	g, err := s.St.MCPGrant(ctx, id)
	if err != nil || g.RevokedAt != nil {
		return store.ErrNotFound
	}
	return s.revoke(ctx, g, by, "revoked")
}

func (s *Server) revoke(ctx context.Context, g store.MCPGrant, by, outcome string) error {
	if err := s.St.RevokeMCPGrant(context.WithoutCancel(ctx), g.ID, s.now()); err != nil {
		return err
	}
	s.mu.Lock()
	ch := s.revokedChLocked(g.ID)
	select {
	case <-ch:
	default:
		close(ch)
	}
	s.mu.Unlock()
	s.audit(ctx, store.AuditEntry{Actor: by, Action: "mcp_disconnect", Target: "mcp:" + g.Name, Outcome: outcome})
	s.publish(EventConnections)
	return nil
}

func (s *Server) revokedChLocked(id string) chan struct{} {
	if s.revoked == nil {
		s.revoked = map[string]chan struct{}{}
	}
	ch, ok := s.revoked[id]
	if !ok {
		ch = make(chan struct{})
		s.revoked[id] = ch
	}
	return ch
}

// touch records last use, at most once a minute per connection.
func (s *Server) touch(id string, now time.Time) {
	s.mu.Lock()
	if s.touched == nil {
		s.touched = map[string]time.Time{}
	}
	if now.Sub(s.touched[id]) < time.Minute {
		s.mu.Unlock()
		return
	}
	s.touched[id] = now
	s.mu.Unlock()
	_ = s.St.TouchMCPGrant(context.Background(), id, now)
}

// ---------- /mcp ----------

// buffered holds an answer until we know the connection was not revoked
// while it was being made.
type buffered struct {
	h    http.Header
	code int
	body bytes.Buffer
}

func (b *buffered) Header() http.Header { return b.h }
func (b *buffered) WriteHeader(c int) {
	if b.code == 0 {
		b.code = c
	}
}
func (b *buffered) Write(p []byte) (int, error) {
	if b.code == 0 {
		b.code = 200
	}
	return b.body.Write(p)
}

func (s *Server) unauthorized(w http.ResponseWriter, r *http.Request, invalid bool) {
	v := `Bearer resource_metadata="` + base(r) + pathResourceMeta + PathMCP + `", scope="` + Scope + `"`
	if invalid {
		v += `, error="invalid_token"`
	}
	w.Header().Set("WWW-Authenticate", v)
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in: this CLI asks Brine for access in your browser"})
}

func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	if !secureTransport(r) {
		http.Error(w, HTTPSOnly, http.StatusForbidden)
		return
	}
	if foreignOrigin(r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	tok = strings.TrimSpace(tok)
	if !ok || tok == "" {
		s.unauthorized(w, r, false)
		return
	}
	now := s.now()
	g, _, err := s.St.MCPTokenGrant(r.Context(), hash(tok), store.MCPAccess, now)
	if err != nil {
		s.unauthorized(w, r, true)
		return
	}
	s.touch(g.ID, now)
	s.mu.Lock()
	ch := s.revokedChLocked(g.ID)
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		select {
		case <-ch:
			cancel()
		case <-ctx.Done():
		}
	}()
	// The token stays out of everything downstream.
	r = r.Clone(ctx)
	r.Header.Del("Authorization")
	buf := &buffered{h: http.Header{}}
	s.Serve(buf, r, "mcp:"+g.Name)
	select {
	case <-ch:
		s.unauthorized(w, r, true)
		return
	default:
	}
	for k, v := range buf.h {
		w.Header()[k] = v
	}
	if buf.code == 0 {
		buf.code = 200
	}
	w.WriteHeader(buf.code)
	_, _ = w.Write(buf.body.Bytes())
}
