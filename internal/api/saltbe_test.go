package api

import (
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/saltbe"
)

func TestSaltbeAccountRoutes(t *testing.T) {
	e := newPairEnv(t)
	// Off by default: everything still works, nothing to sign in to.
	if w := e.do("GET", "127.0.0.1:7433", "/api/v1/saltbe", e.owner, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"available":false`) {
		t.Fatalf("status when off: %d %s", w.Code, w.Body)
	}
	if w := e.do("POST", "127.0.0.1:7433", "/api/v1/saltbe/sign-in", e.owner, ""); w.Code != 400 {
		t.Fatalf("sign-in when off: %d", w.Code)
	}

	e.srv.Saltbe = &saltbe.Account{Issuer: "https://auth.saltbe.example", Secrets: nil, Settings: e.auth.Store}
	w := e.do("POST", "127.0.0.1:7433", "/api/v1/saltbe/sign-in", e.owner, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "https://auth.saltbe.example/api/auth/oauth2/authorize?") ||
		!strings.Contains(w.Body.String(), "redirect_uri=http%3A%2F%2F127.0.0.1%3A7433%2Fapi%2Fv1%2Fsaltbe%2Fcallback") {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	// A paired device cannot start it.
	dev := e.pairAs("full", "Phone")
	if w := e.do("POST", "192.168.1.20:7433", "/api/v1/saltbe/sign-in", dev, ""); w.Code != 403 {
		t.Fatalf("sign-in from a device: %d", w.Code)
	}
	// The callback needs no cookie, but a made-up state goes nowhere.
	w = e.do("GET", "127.0.0.1:7433", "/api/v1/saltbe/callback?state=x&code=y", "", "")
	if w.Code != 303 || w.Header().Get("Location") != "/settings/account?saltbe=failed" {
		t.Fatalf("callback with a bad state: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Only on this computer's loopback address.
	if w := e.do("GET", "192.168.1.20:7433", "/api/v1/saltbe/callback?state=x&code=y", "", ""); w.Code != 403 {
		t.Fatalf("callback over the LAN: %d", w.Code)
	}
}
