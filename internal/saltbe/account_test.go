package saltbe

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

var ctx = context.Background()

func TestSignInWithLoopbackRedirect(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	if !a.Enabled() {
		t.Fatal("loopback http issuer should be allowed")
	}
	if _, err := a.Begin(ctx, "https://evil.example.test/cb", nil); err == nil {
		t.Fatal("a page off this computer was accepted to come back to")
	}
	var done Profile
	link, err := a.Begin(ctx, back, func(p Profile, err error) { done = p })
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(link)
	q := u.Query()
	if u.Path != "/authorize" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != testClient ||
		q.Get("state") == "" || q.Get("code_challenge") == "" || q.Get("scope") != "openid email profile offline_access" {
		t.Fatalf("authorize link: %s", link)
	}
	ru, _ := url.Parse(q.Get("redirect_uri"))
	if ru.Scheme != "http" || ru.Hostname() != "127.0.0.1" || ru.Port() == "" || ru.Port() == "0" || ru.Port() == "7433" || ru.Path != CallbackPath {
		t.Fatalf("redirect_uri must be 127.0.0.1 on an ephemeral port: %s", ru)
	}

	resp, _ := browser(t, f, link)
	if resp.Header.Get("Location") != back+"?saltbe=ok" {
		t.Fatalf("came back to %q", resp.Header.Get("Location"))
	}
	if done.Email != "dev@example.test" || done.Plan != "cloud" {
		t.Fatalf("profile: %+v", done)
	}
	if got, ok := a.Profile(ctx); !ok || got.Email != done.Email {
		t.Fatalf("stored profile: %+v", got)
	}
	if !strings.Contains(m.get("secret:"+secretTokens), "rt-") || strings.Contains(m.get(settingKey), "rt-") || strings.Contains(m.get(settingKey), "access") {
		t.Fatalf("tokens must be in the vault only: %s", m.dump())
	}
	// The listener is gone once the sign-in is over.
	deadline := time.Now().Add(3 * time.Second)
	for {
		r, err := http.Get(q.Get("redirect_uri"))
		if err != nil {
			break
		}
		r.Body.Close()
		if time.Now().After(deadline) {
			t.Fatal("the loopback listener is still up")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWrongStateIsRefused(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	link, err := a.Begin(ctx, back, nil)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.ParseQuery(strings.SplitN(link, "?", 2)[1])
	redirect := q.Get("redirect_uri")

	// A redirect with another state is turned away and does not end the sign-in.
	r, err := http.Get(redirect + "?code=code-x&state=made-up")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 400 {
		t.Fatalf("wrong state: %d", r.StatusCode)
	}
	if _, err := a.Finish(ctx, "made-up", "code-x"); err != ErrBadState {
		t.Fatalf("unknown state: %v", err)
	}
	// The real one still works, once.
	resp, _ := browser(t, f, link)
	if resp.Header.Get("Location") != back+"?saltbe=ok" {
		t.Fatalf("real sign-in after a wrong state: %q", resp.Header.Get("Location"))
	}
	if _, err := a.Finish(ctx, q.Get("state"), "code-1"); err != ErrBadState {
		t.Fatalf("state reused: %v", err)
	}
}

func TestCancelledSignIn(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	var gotErr error
	link, _ := a.Begin(ctx, back, func(_ Profile, err error) { gotErr = err })
	q, _ := url.ParseQuery(strings.SplitN(link, "?", 2)[1])
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := c.Get(q.Get("redirect_uri") + "?error=access_denied&state=" + url.QueryEscape(q.Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.Header.Get("Location") != back+"?saltbe=cancelled" || !errors.Is(gotErr, ErrCancelled) {
		t.Fatalf("cancel: %q %v", r.Header.Get("Location"), gotErr)
	}
	if _, ok := a.Profile(ctx); ok {
		t.Fatal("signed in after a cancel")
	}
}

func TestPKCEVerifierMustMatch(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	link, _ := a.Begin(ctx, back, nil)
	// Check what Brine sends: S256 of a high-entropy verifier.
	q, _ := url.ParseQuery(strings.SplitN(link, "?", 2)[1])
	a.mu.Lock()
	p := a.pending[q.Get("state")]
	a.mu.Unlock()
	sum := sha256.Sum256([]byte(p.verifier))
	if b64(sum[:]) != q.Get("code_challenge") || len(p.verifier) < 43 {
		t.Fatal("code_challenge is not S256(verifier)")
	}
	// The server saw another challenge: the code exchange fails.
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := c.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	f.set(func(f *fakeAuth) { f.challenge = "something-else" })
	cb, _ := url.Parse(r.Header.Get("Location"))
	if _, err := a.Finish(ctx, cb.Query().Get("state"), cb.Query().Get("code")); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("PKCE mismatch: %v", err)
	}
	if _, err := m.Get(ctx, secretTokens); err == nil {
		t.Fatalf("stored after a failure: %s", m.dump())
	}
}

// TestAccessTokenChecks signs in against a server that hands out bad tokens.
func TestAccessTokenChecks(t *testing.T) {
	cases := map[string]func(h, c map[string]any){
		"wrong iss":       func(_, c map[string]any) { c["iss"] = "https://auth.example.test" },
		"wrong aud":       func(_, c map[string]any) { c["aud"] = "other-client" },
		"aud list":        func(_, c map[string]any) { c["aud"] = []string{"other-client", "another"} },
		"alg none":        func(h, _ map[string]any) { h["alg"] = "none" },
		"alg HS256":       func(h, _ map[string]any) { h["alg"] = "HS256" },
		"no kid":          func(h, _ map[string]any) { delete(h, "kid") },
		"unknown kid":     func(h, _ map[string]any) { h["kid"] = "nobody" },
		"expired":         func(_, c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"no exp":          func(_, c map[string]any) { delete(c, "exp") },
		"not yet valid":   func(_, c map[string]any) { c["nbf"] = time.Now().Add(time.Hour).Unix() },
		"crit header":     func(h, _ map[string]any) { h["crit"] = []string{"b64"} },
		"unpublished kid": func(h, _ map[string]any) { h["kid"] = "k-unpublished" },
		"bad signature":   func(h, _ map[string]any) { h["_signWith"] = "k-unpublished" },
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeAuth(t)
			f.addKey("k-unpublished", false)
			f.set(func(f *fakeAuth) { f.tamper = tamper })
			m := newMem()
			a := f.account(m)
			var gotErr error
			link, err := a.Begin(ctx, back, func(_ Profile, err error) { gotErr = err })
			if err != nil {
				t.Fatal(err)
			}
			resp, _ := browser(t, f, link)
			if resp.Header.Get("Location") != back+"?saltbe=failed" || !errors.Is(gotErr, ErrInvalidToken) {
				t.Fatalf("accepted: %q %v", resp.Header.Get("Location"), gotErr)
			}
			if m.get("secret:"+secretTokens) != "" || m.get(settingKey) != "" {
				t.Fatalf("stored a bad token: %s", m.dump())
			}
		})
	}
	// A list that names this client is fine.
	f := newFakeAuth(t)
	f.set(func(f *fakeAuth) { f.tamper = func(_, c map[string]any) { c["aud"] = []string{"api", testClient} } })
	signIn(t, f, f.account(newMem()))
}

func TestUnknownKidRefetchesKeys(t *testing.T) {
	f := newFakeAuth(t)
	a := f.account(newMem())
	now := time.Now()
	a.now = func() time.Time { return now }
	m, err := a.discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mint := func(kid string) string {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.mint(map[string]any{"alg": "ES256", "kid": kid}, map[string]any{"iss": f.srv.URL, "aud": testClient, "exp": now.Add(time.Hour).Unix()})
	}
	if _, err := a.verify(ctx, m, mint("k1")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.verify(ctx, m, mint("k1")); err != nil || f.jwksHits.Load() != 1 {
		t.Fatalf("keys not cached: %v, %d fetches", err, f.jwksHits.Load())
	}
	// The service rotates to a new key: Brine fetches the set again.
	f.addKey("k2", true)
	now = now.Add(time.Minute)
	if _, err := a.verify(ctx, m, mint("k2")); err != nil || f.jwksHits.Load() != 2 {
		t.Fatalf("new kid: %v, %d fetches", err, f.jwksHits.Load())
	}
	// A kid that is nowhere: refused, and the set is not fetched again and again.
	f.addKey("k3", false)
	if _, err := a.verify(ctx, m, mint("k3")); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("unpublished kid: %v", err)
	}
	now = now.Add(time.Minute)
	for range 5 {
		if _, err := a.verify(ctx, m, mint("k3")); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("unpublished kid: %v", err)
		}
	}
	if n := f.jwksHits.Load(); n != 3 {
		t.Fatalf("%d key set fetches, want 3", n)
	}
	// The cache expires.
	now = now.Add(2 * time.Hour)
	_, _ = a.verify(ctx, m, mint("k1"))
	if n := f.jwksHits.Load(); n != 4 {
		t.Fatalf("%d key set fetches after the cache expired, want 4", n)
	}
}

func TestRefreshRotatesAndRunsOneAtATime(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	// The first access token is about to expire.
	f.set(func(f *fakeAuth) { f.ttl = 30 * time.Second })
	signIn(t, f, a)
	f.set(func(f *fakeAuth) { f.ttl = time.Hour })

	var wg sync.WaitGroup
	got := make([]string, 20)
	errs := make([]error, 20)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = a.AccessToken(ctx)
		}()
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil || got[i] != got[0] {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
	}
	if n, max := f.refreshCalls.Load(), f.maxInRefresh.Load(); n != 1 || max != 1 {
		t.Fatalf("%d refreshes (%d at once), want 1", n, max)
	}
	f.mu.Lock()
	reused := f.reused
	f.mu.Unlock()
	if reused {
		t.Fatal("a refresh token was sent twice")
	}
	var s stored
	_ = json.Unmarshal([]byte(m.get("secret:"+secretTokens)), &s)
	if s.Refresh != "rt-3" || s.Access != got[0] {
		t.Fatalf("the new refresh token was not kept: %+v", s)
	}
	// Still valid: no refresh.
	if _, err := a.AccessToken(ctx); err != nil || f.refreshCalls.Load() != 1 {
		t.Fatalf("refreshed a valid token: %v", err)
	}
}

func TestRefreshInSequenceKeepsEachNewToken(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	f.set(func(f *fakeAuth) { f.ttl = 30 * time.Second }) // every token needs a refresh
	signIn(t, f, a)
	for range 5 {
		if _, err := a.AccessToken(ctx); err != nil {
			t.Fatal(err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reused || f.refreshCalls.Load() != 5 {
		t.Fatalf("reused=%v refreshes=%d", f.reused, f.refreshCalls.Load())
	}
}

func TestRefusedRefreshSignsOut(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	f.set(func(f *fakeAuth) { f.ttl = 30 * time.Second })
	signIn(t, f, a)
	// The service ended the session (for example, after a reuse elsewhere).
	f.set(func(f *fakeAuth) {
		for k := range f.refresh {
			f.refresh[k] = "revoked"
		}
	})
	if _, err := a.AccessToken(ctx); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("refused refresh: %v", err)
	}
	if _, ok := a.Profile(ctx); ok || m.get("secret:"+secretTokens) != "" {
		t.Fatalf("still signed in: %s", m.dump())
	}
	if _, err := a.AccessToken(ctx); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("after sign-out: %v", err)
	}
}

func TestRefreshWithBadTokenSignsOut(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	f.set(func(f *fakeAuth) { f.ttl = 30 * time.Second })
	signIn(t, f, a)
	f.set(func(f *fakeAuth) { f.tamper = func(h, _ map[string]any) { h["alg"] = "none" } })
	if _, err := a.AccessToken(ctx); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("alg none after a refresh: %v", err)
	}
	if m.get("secret:"+secretTokens) != "" {
		t.Fatal("kept tokens after a bad refresh")
	}
}

func TestOldStoredTokensStillRefresh(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	f.set(func(f *fakeAuth) { f.refresh["rt-old"] = "live" })
	// What earlier versions stored: the raw token answer, no expiry.
	_ = m.Put(ctx, secretTokens, []byte(`{"access_token":"opaque","refresh_token":"rt-old","token_type":"Bearer","expires_in":3600}`))
	tok, err := a.AccessToken(ctx)
	if err != nil || tok == "opaque" || f.refreshCalls.Load() != 1 {
		t.Fatalf("old tokens: %q %v", tok, err)
	}
}

func TestSignOutRevokes(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	signIn(t, f, a)
	var s stored
	_ = json.Unmarshal([]byte(m.get("secret:"+secretTokens)), &s)
	if err := a.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	rev := f.revoked
	state := f.refresh[s.Refresh]
	f.mu.Unlock()
	if len(rev) != 1 || rev[0].Get("token") != s.Refresh || rev[0].Get("token_type_hint") != "refresh_token" || rev[0].Get("client_id") != testClient || state != "revoked" {
		t.Fatalf("revocation: %v (%s)", rev, state)
	}
	if _, ok := a.Profile(ctx); ok || m.get("secret:"+secretTokens) != "" {
		t.Fatalf("sign-out left something behind: %s", m.dump())
	}
}

func TestSignOutWhenTheServiceIsDown(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	signIn(t, f, a)
	f.set(func(f *fakeAuth) {
		f.meta = func(m map[string]any) { m["revocation_endpoint"] = "http://127.0.0.1:1/revoke" }
	})
	a.meta = nil // drop the cached discovery
	if err := a.SignOut(ctx); !errors.Is(err, ErrNotRevoked) {
		t.Fatalf("sign-out with the service down: %v", err)
	}
	if _, ok := a.Profile(ctx); ok || m.get("secret:"+secretTokens) != "" {
		t.Fatalf("local tokens kept: %s", m.dump())
	}
}

func TestDiscoveryIsChecked(t *testing.T) {
	cases := map[string]func(m map[string]any){
		"other issuer":   func(m map[string]any) { m["issuer"] = "https://auth.example.test" },
		"no S256":        func(m map[string]any) { m["code_challenge_methods_supported"] = []string{"plain"} },
		"http endpoint":  func(m map[string]any) { m["token_endpoint"] = "http://auth.example.test/token" },
		"no jwks":        func(m map[string]any) { delete(m, "jwks_uri") },
		"bad revocation": func(m map[string]any) { m["revocation_endpoint"] = "http://auth.example.test/revoke" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeAuth(t)
			f.set(func(f *fakeAuth) { f.meta = change })
			if _, err := f.account(newMem()).Begin(ctx, back, nil); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestIssuerOr(t *testing.T) {
	for in, want := range map[string]string{"": DefaultIssuer, "off": "off", "http://127.0.0.1:9000": "http://127.0.0.1:9000"} {
		if got := IssuerOr(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	if !(&Account{Issuer: IssuerOr("")}).Enabled() {
		t.Error("a plain install must offer the Saltbe account")
	}
	if (&Account{Issuer: IssuerOr("off")}).Enabled() {
		t.Error("off must turn the account off")
	}
}

func TestOffWithoutAValidIssuer(t *testing.T) {
	for _, iss := range []string{"", "off", "http://auth.example.test", "https://auth.example.test/path", "ftp://x"} {
		a := &Account{Issuer: iss}
		if a.Enabled() {
			t.Errorf("%q enabled", iss)
		}
		if _, err := a.Begin(ctx, back, nil); err != ErrOff {
			t.Errorf("%q: %v", iss, err)
		}
		if _, err := a.AccessToken(ctx); err != ErrOff {
			t.Errorf("%q: %v", iss, err)
		}
	}
	var nilAcct *Account
	if nilAcct.Enabled() || nilAcct.SignOut(ctx) != nil {
		t.Fatal("nil account")
	}
	if (&Account{Issuer: "https://auth.example.test"}).clientID() != DefaultClientID {
		t.Fatal("default client id")
	}
}
