package saltbe

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestPlainHTTPOnlyOnLoopback(t *testing.T) {
	for iss, ok := range map[string]bool{
		"https://auth.example.test":        true,
		"https://auth.example.test:8443/":  true,
		"http://127.0.0.1:9000":            true,
		"http://[::1]:9000":                true,
		"http://localhost:9000":            true,
		"http://auth.example.test":         false,
		"http://127.0.0.2:9000":            false,
		"http://localhost.example.test":    false,
		"https://auth.example.test/#x":     false,
		"https://user@auth.example.test":   false,
		"https://auth.example.test/tenant": false,
		"ftp://auth.example.test":          false,
	} {
		if got := ValidIssuer(iss) == nil; got != ok {
			t.Errorf("%s: accepted=%v", iss, got)
		}
	}
}

func TestPlainHTTPIsLogged(t *testing.T) {
	f := newFakeAuth(t)
	a := f.account(newMem())
	var logs strings.Builder
	a.Log = newTestLogger(&logs)
	signIn(t, f, a)
	if !strings.Contains(logs.String(), "plain http") || strings.Count(logs.String(), "plain http") != 1 {
		t.Fatalf("warning: %q", logs.String())
	}
	ft := newFakeAuthTLS(t)
	at := ft.account(newMem())
	logs.Reset()
	at.Log = newTestLogger(&logs)
	signIn(t, ft, at)
	if logs.Len() != 0 {
		t.Fatalf("warned over https: %q", logs.String())
	}
}

func TestIssuerMustMatchExactly(t *testing.T) {
	f := newFakeAuth(t)
	a := f.account(newMem())
	a.Issuer = f.srv.URL + "/" // the document says it without the slash
	if _, err := a.Begin(ctx, back, nil); err == nil || !strings.Contains(err.Error(), "issuer") {
		t.Fatalf("trailing slash: %v", err)
	}
	f.set(func(f *fakeAuth) { f.meta = func(m map[string]any) { m["issuer"] = f.srv.URL + "/" } })
	if _, err := f.account(newMem()).Begin(ctx, back, nil); err == nil {
		t.Fatal("issuer with a slash accepted")
	}
}

func TestEndpointsStayOnTheIssuersHost(t *testing.T) {
	keys := []string{"authorization_endpoint", "token_endpoint", "userinfo_endpoint", "jwks_uri", "revocation_endpoint"}
	for _, key := range keys {
		f := newFakeAuth(t)
		u, _ := url.Parse(f.srv.URL)
		for _, other := range []string{
			"https://elsewhere.example.test/x",
			"http://127.0.0.1:1/x",                // same host, another port
			"https://" + u.Host + "/x",            // same host and port, another scheme
			"http://localhost:" + u.Port() + "/x", // another name for this computer
		} {
			f.set(func(f *fakeAuth) { f.meta = func(m map[string]any) { m[key] = other } })
			if _, err := f.account(newMem()).Begin(ctx, back, nil); err == nil || !strings.Contains(err.Error(), "endpoint") {
				t.Errorf("%s = %s accepted: %v", key, other, err)
			}
		}
	}
	// Explicitly allowed hosts: only for endpoints that never get a token.
	for _, key := range keys {
		f := newFakeAuth(t)
		f.set(func(f *fakeAuth) {
			f.meta = func(m map[string]any) { m[key] = "https://keys.example.test/x" }
		})
		a := f.account(newMem())
		a.AllowedHosts = []string{"keys.example.test"}
		a.meta = nil
		_, err := a.discover(ctx)
		receivesTokens := key == "token_endpoint" || key == "userinfo_endpoint" || key == "revocation_endpoint"
		if receivesTokens != (err != nil) {
			t.Errorf("%s on an allowed host: %v", key, err)
		}
		a.AllowedHosts = []string{"https://keys.example.test"} // not a host: matches nothing
		a.meta = nil
		if _, err := a.discover(ctx); err == nil {
			t.Errorf("%s: a URL in the allow list matched", key)
		}
	}
}

func TestTokensAreNeverSentOffTheIssuer(t *testing.T) {
	sink, hits := plain(t)
	f := newFakeAuth(t)
	a := f.account(newMem())
	for _, err := range []error{
		a.postForm(ctx, sink.URL+"/token", url.Values{"refresh_token": {"rt-x"}}, nil),
		func() error {
			_, err := a.userinfo(ctx, &metadata{Userinfo: sink.URL + "/userinfo"}, "at-x")
			return err
		}(),
	} {
		if !errors.Is(err, errNotOnIssuer) {
			t.Fatalf("sent off the issuer: %v", err)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("a request went out")
	}
}
