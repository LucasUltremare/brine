package saltbe

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type mem map[string]string

func (m mem) Put(_ context.Context, k string, v []byte) error { m["secret:"+k] = string(v); return nil }
func (m mem) Delete(_ context.Context, k string) error        { delete(m, "secret:"+k); return nil }
func (m mem) Setting(_ context.Context, k string) (string, bool, error) {
	v, ok := m[k]
	return v, ok, nil
}
func (m mem) SetSetting(_ context.Context, k, v string) error { m[k] = v; return nil }

// fakeSaltbe is a minimal OAuth 2 server that checks PKCE.
func fakeSaltbe(t *testing.T) (*httptest.Server, *string) {
	var challenge string
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+TokenPath, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Form.Get("code") != "good-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || r.Form.Get("client_id") != ClientID {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("GET "+UserinfoPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-1" {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte(`{"email":"dev@example.com","name":"Dev","saltbe_plan":"cloud"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &challenge
}

func TestSignIn(t *testing.T) {
	srv, challenge := fakeSaltbe(t)
	m := mem{}
	a := &Account{Issuer: srv.URL, Secrets: m, Settings: m}
	if !a.Enabled() {
		t.Fatal("loopback http issuer should be allowed")
	}
	if _, err := a.Begin("https://evil.example/cb"); err == nil {
		t.Fatal("non-loopback redirect accepted")
	}
	link, err := a.Begin("http://127.0.0.1:7433/api/v1/saltbe/callback")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(link)
	q := u.Query()
	if u.Path != AuthorizePath || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != ClientID {
		t.Fatalf("authorize link: %s", link)
	}
	*challenge = q.Get("code_challenge")

	if _, err := a.Finish(context.Background(), "made-up", "good-code"); err != ErrBadState {
		t.Fatalf("unknown state: %v", err)
	}
	p, err := a.Finish(context.Background(), q.Get("state"), "good-code")
	if err != nil {
		t.Fatal(err)
	}
	if p.Email != "dev@example.com" || p.Plan != "cloud" {
		t.Fatalf("profile: %+v", p)
	}
	if !strings.Contains(m["secret:saltbe.tokens"], "rt-1") || strings.Contains(m[settingKey], "at-1") {
		t.Fatalf("tokens must be in the vault only: %v", m)
	}
	if got, ok := a.Profile(context.Background()); !ok || got.Email != p.Email {
		t.Fatalf("stored profile: %+v", got)
	}
	// The state is single use.
	if _, err := a.Finish(context.Background(), q.Get("state"), "good-code"); err != ErrBadState {
		t.Fatalf("state reused: %v", err)
	}
	if err := a.SignOut(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Profile(context.Background()); ok || m["secret:saltbe.tokens"] != "" {
		t.Fatal("sign-out left something behind")
	}
}

func TestWrongVerifierFails(t *testing.T) {
	srv, challenge := fakeSaltbe(t)
	m := mem{}
	a := &Account{Issuer: srv.URL, Secrets: m, Settings: m}
	link, _ := a.Begin("http://127.0.0.1:7433/cb")
	u, _ := url.Parse(link)
	*challenge = "something-else"
	if _, err := a.Finish(context.Background(), u.Query().Get("state"), "good-code"); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("PKCE mismatch: %v", err)
	}
	if len(m) != 0 {
		t.Fatalf("stored after a failure: %v", m)
	}
}

func TestOffByDefault(t *testing.T) {
	for _, iss := range []string{"", "off", "http://saltbe.example", "https://x.example/path", "ftp://x"} {
		a := &Account{Issuer: iss}
		if a.Enabled() {
			t.Errorf("%q enabled", iss)
		}
		if _, err := a.Begin("http://127.0.0.1/cb"); err != ErrOff {
			t.Errorf("%q: %v", iss, err)
		}
	}
	var nilAcct *Account
	if nilAcct.Enabled() {
		t.Fatal("nil account enabled")
	}
	b, _ := json.Marshal(Profile{Email: "a@b"})
	if !strings.Contains(string(b), "a@b") {
		t.Fatal("profile json")
	}
}
