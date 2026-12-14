package saltbe

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientKeepsTLSChecksOn(t *testing.T) {
	a := &Account{Issuer: "https://auth.example.test"}
	c := a.client()
	tr, ok := c.Transport.(*http.Transport)
	if !ok || tr.TLSClientConfig == nil {
		t.Fatal("no TLS settings")
	}
	if tr.TLSClientConfig.InsecureSkipVerify || tr.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		t.Fatalf("TLS settings: %+v", tr.TLSClientConfig)
	}
	if c.Timeout <= 0 || tr.TLSHandshakeTimeout <= 0 || tr.ResponseHeaderTimeout <= 0 || c.CheckRedirect == nil {
		t.Fatal("timeouts and redirects must be set")
	}
}

func TestSignInOverTLS(t *testing.T) {
	f := newFakeAuthTLS(t)
	signIn(t, f, f.account(newMem()))
}

func TestUntrustedCertificateIsRefused(t *testing.T) {
	f := newFakeAuthTLS(t)
	a := f.account(newMem())
	a.roots = nil // the system roots do not know httptest's certificate
	if _, err := a.Begin(ctx, back, nil); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("untrusted certificate: %v", err)
	}
}

func TestHostnameIsChecked(t *testing.T) {
	f := newFakeAuthTLS(t)
	a := f.account(newMem())
	// Same server and a trusted certificate, but it does not name "localhost".
	a.Issuer = strings.Replace(f.srv.URL, "127.0.0.1", "localhost", 1)
	if _, err := a.Begin(ctx, back, nil); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("hostname not in the certificate: %v", err)
	}
}

func TestOldTLSIsRefused(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}
	srv.StartTLS()
	defer srv.Close()
	a := &Account{Issuer: srv.URL, ClientID: testClient}
	a.roots = srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	if _, err := a.discover(ctx); err == nil {
		t.Fatal("TLS 1.1 accepted")
	}
}

// plain is an http server that counts what reaches it.
func plain(t *testing.T) (*httptest.Server, *atomic.Int32) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	sink, hits := plain(t)
	// Discovery redirected from https to http.
	f := newFakeAuthTLS(t)
	f.set(func(f *fakeAuth) { f.redirect[DiscoveryPath] = sink.URL + DiscoveryPath })
	if _, err := f.account(newMem()).Begin(ctx, back, nil); !errors.Is(err, ErrRedirect) {
		t.Fatalf("discovery redirected to http: %v", err)
	}
	// The token endpoint redirected, to http or even to the same https host.
	for _, to := range []string{sink.URL + "/token", "/token-elsewhere"} {
		f := newFakeAuthTLS(t)
		f.set(func(f *fakeAuth) { f.redirect["/token"] = to })
		a := f.account(newMem())
		var gotErr error
		link, err := a.Begin(ctx, back, func(_ Profile, err error) { gotErr = err })
		if err != nil {
			t.Fatal(err)
		}
		if resp, _ := browser(t, f, link); resp.Header.Get("Location") != back+"?saltbe=failed" || !errors.Is(gotErr, ErrRedirect) {
			t.Fatalf("token endpoint redirected to %s: %v", to, gotErr)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("%d requests followed a redirect to http", hits.Load())
	}
}

func TestTooLargeAnswersAreRefused(t *testing.T) {
	f := newFakeAuth(t)
	f.set(func(f *fakeAuth) { f.huge[DiscoveryPath] = true })
	if _, err := f.account(newMem()).Begin(ctx, back, nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("large discovery: %v", err)
	}
	for _, path := range []string{"/jwks", "/token", "/userinfo"} {
		t.Run(path, func(t *testing.T) {
			f := newFakeAuth(t)
			f.set(func(f *fakeAuth) { f.huge[path] = true })
			m := newMem()
			a := f.account(m)
			var gotErr error
			link, err := a.Begin(ctx, back, func(_ Profile, err error) { gotErr = err })
			if err != nil {
				t.Fatal(err)
			}
			browser(t, f, link)
			if !errors.Is(gotErr, ErrTooLarge) || m.get("secret:"+secretTokens) != "" {
				t.Fatalf("large answer from %s: %v", path, gotErr)
			}
		})
	}
}

func TestCallsTimeOut(t *testing.T) {
	f := newFakeAuth(t)
	f.set(func(f *fakeAuth) { f.slow[DiscoveryPath] = 5 * time.Second })
	a := f.account(newMem())
	a.timeout = 200 * time.Millisecond
	start := time.Now()
	if _, err := a.Begin(ctx, back, nil); err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("slow discovery: %v after %s", err, time.Since(start))
	}
	// A slow token endpoint fails the sign-in instead of hanging it.
	f = newFakeAuth(t)
	f.set(func(f *fakeAuth) { f.slow["/token"] = 5 * time.Second })
	a = f.account(newMem())
	a.timeout = 200 * time.Millisecond
	var gotErr error
	link, err := a.Begin(ctx, back, func(_ Profile, err error) { gotErr = err })
	if err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if resp, _ := browser(t, f, link); resp.Header.Get("Location") != back+"?saltbe=failed" || gotErr == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("slow token endpoint: %v after %s", gotErr, time.Since(start))
	}
}

// TestTokensStayOutOfURLsAndLogs runs sign-in, refresh and sign-out and
// looks for any token in the request URLs the service saw and in the log.
func TestTokensStayOutOfURLsAndLogs(t *testing.T) {
	f := newFakeAuth(t)
	m := newMem()
	a := f.account(m)
	var logs strings.Builder
	a.Log = newTestLogger(&logs)
	f.set(func(f *fakeAuth) { f.ttl = 30 * time.Second })
	signIn(t, f, a)
	if _, err := a.AccessToken(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var tokens []string
	for tok := range f.access {
		tokens = append(tokens, tok)
	}
	for tok := range f.refresh {
		tokens = append(tokens, tok)
	}
	for _, tok := range tokens {
		for _, u := range f.urls {
			if strings.Contains(u, tok) {
				t.Fatalf("token in a URL: %s", u)
			}
		}
		if strings.Contains(logs.String(), tok) {
			t.Fatal("token in the log")
		}
	}
}
