package api

import (
	"context"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/saltbe"
)

// stubCloud records what the API asks of the account.
type stubCloud struct {
	back     string
	done     func(saltbe.Profile, error)
	signOuts int
	revokeOK bool
	device   *saltbe.DeviceCode
}

func (c *stubCloud) Enabled() bool { return true }
func (c *stubCloud) Begin(_ context.Context, back string, done func(saltbe.Profile, error)) (string, error) {
	c.back, c.done = back, done
	return "https://auth.example.test/authorize?client_id=test-client", nil
}
func (c *stubCloud) Profile(context.Context) (saltbe.Profile, bool) { return saltbe.Profile{}, false }
func (c *stubCloud) BeginDevice(_ context.Context, done func(saltbe.Profile, error)) (saltbe.DeviceCode, error) {
	c.done = done
	c.device = &saltbe.DeviceCode{UserCode: "BCDF-GHJK", URL: "https://auth.example.test/device?code=BCDF-GHJK"}
	return *c.device, nil
}
func (c *stubCloud) Device() (saltbe.DeviceCode, bool) {
	if c.device == nil {
		return saltbe.DeviceCode{}, false
	}
	return *c.device, true
}
func (c *stubCloud) CancelDevice() { c.device = nil }
func (c *stubCloud) SignOut(context.Context) error {
	c.signOuts++
	if !c.revokeOK {
		return saltbe.ErrNotRevoked
	}
	return nil
}

func TestSaltbeAccountRoutes(t *testing.T) {
	e := newPairEnv(t)
	// Off by default: everything still works, nothing to sign in to.
	if w := e.do("GET", "127.0.0.1:7433", "/api/v1/saltbe", e.owner, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"available":false`) {
		t.Fatalf("status when off: %d %s", w.Code, w.Body)
	}
	if w := e.do("POST", "127.0.0.1:7433", "/api/v1/saltbe/sign-in", e.owner, ""); w.Code != 400 {
		t.Fatalf("sign-in when off: %d", w.Code)
	}
	// Configured but unreachable: the sign-in fails cleanly (discovery).
	e.srv.Saltbe = &saltbe.Account{Issuer: "http://127.0.0.1:1", ClientID: "test-client", Settings: e.auth.Store}
	if w := e.do("POST", "127.0.0.1:7433", "/api/v1/saltbe/sign-in", e.owner, ""); w.Code != 400 {
		t.Fatalf("sign-in with the service down: %d %s", w.Code, w.Body)
	}

	c := &stubCloud{}
	e.srv.Saltbe = c
	w := e.do("POST", "127.0.0.1:7433", "/api/v1/saltbe/sign-in", e.owner, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "https://auth.example.test/authorize?") {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	// The browser comes back to the page it started from, on this computer.
	if c.back != "http://127.0.0.1:7433/settings/account" || c.done == nil {
		t.Fatalf("back to %q", c.back)
	}
	c.done(saltbe.Profile{Email: "dev@example.test", Plan: "free"}, nil)
	// A paired device cannot get the redirect, so it signs in by code.
	dev, viewer := e.pairAs("full", "Phone"), e.pairAs("view", "TV")
	const lan, code = "192.168.1.20:7433", `"user_code":"BCDF-GHJK"`
	if w := e.do("POST", lan, "/api/v1/saltbe/sign-in", viewer, ""); w.Code != 403 || c.device != nil {
		t.Fatalf("sign-in from a view-only device: %d", w.Code)
	}
	if w := e.do("POST", lan, "/api/v1/saltbe/sign-in", dev, ""); w.Code != 200 || !strings.Contains(w.Body.String(), code) ||
		strings.Contains(w.Body.String(), "authorize") {
		t.Fatalf("sign-in from a device: %d %s", w.Code, w.Body)
	}
	if w := e.do("GET", lan, "/api/v1/saltbe", dev, ""); !strings.Contains(w.Body.String(), code) {
		t.Fatalf("the code in progress is not shown: %s", w.Body)
	}
	if w := e.do("GET", lan, "/api/v1/saltbe", viewer, ""); w.Code != 200 || strings.Contains(w.Body.String(), "BCDF") {
		t.Fatalf("a view-only device sees the code: %s", w.Body)
	}
	if w := e.do("DELETE", lan, "/api/v1/saltbe/sign-in", viewer, ""); w.Code != 403 {
		t.Fatalf("cancel from a view-only device: %d", w.Code)
	}
	if w := e.do("DELETE", lan, "/api/v1/saltbe/sign-in", dev, ""); w.Code != 204 || c.device != nil {
		t.Fatalf("cancel: %d", w.Code)
	}
	// The owner can ask for a code too (an SSH tunnel looks like this computer).
	if w := e.do("POST", "127.0.0.1:7433", "/api/v1/saltbe/sign-in", e.owner, `{"device":true}`); w.Code != 200 || !strings.Contains(w.Body.String(), code) {
		t.Fatalf("code for the owner: %d %s", w.Code, w.Body)
	}
	// The old callback route on Brine's own port is gone (the redirect goes
	// to a one-shot loopback listener now), and it needs a sign-in like any
	// other API path.
	if w := e.do("GET", "127.0.0.1:7433", "/api/v1/saltbe/callback?state=x&code=y", "", ""); w.Code != 401 {
		t.Fatalf("old callback route: %d", w.Code)
	}
	// Sign-out: when the service cannot confirm, Brine is still signed out.
	if w := e.do("POST", "127.0.0.1:7433", "/api/v1/saltbe/sign-out", e.owner, ""); w.Code != 204 || c.signOuts != 1 {
		t.Fatalf("sign-out: %d", w.Code)
	}
	if w := e.do("POST", "192.168.1.20:7433", "/api/v1/saltbe/sign-out", viewer, ""); w.Code != 403 || c.signOuts != 1 {
		t.Fatalf("sign-out from a view-only device: %d", w.Code)
	}
	if w := e.do("POST", "192.168.1.20:7433", "/api/v1/saltbe/sign-out", dev, ""); w.Code != 204 || c.signOuts != 2 {
		t.Fatalf("sign-out from a device: %d", w.Code)
	}
}
