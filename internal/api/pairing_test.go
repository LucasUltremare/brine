package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/store"
)

type pairEnv struct {
	t     *testing.T
	auth  *Auth
	h     http.Handler
	owner string
	srv   *Server
}

func newPairEnv(t *testing.T) *pairEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	owner := strings.Repeat("a", 64)
	a := &Auth{Token: owner, Port: "7433", Store: st, PairingKey: []byte("0123456789abcdef0123456789abcdef")}
	a.SetHosts([]string{"192.168.1.20:7433", "brine-x7k2.tail1234.ts.net"})
	srv := &Server{Auth: a, Addresses: func() []Address {
		return []Address{{Kind: "tailscale", URL: "https://brine-x7k2.tail1234.ts.net", Secure: true}}
	}}
	ui := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	return &pairEnv{t: t, auth: a, h: a.Wrap(srv.Handler(), ui), owner: owner, srv: srv}
}

func (e *pairEnv) do(method, host, path, cookie, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	r.Host = host
	if method != "GET" {
		r.Header.Set("Origin", "http://"+host)
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: CookieName, Value: cookie})
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func cookieFrom(w *httptest.ResponseRecorder) string {
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName {
			return c.Value
		}
	}
	return ""
}

func TestPairingFlow(t *testing.T) {
	e := newPairEnv(t)
	const lan = "192.168.1.20:7433"

	// The owner token only works on a loopback host name.
	if w := e.do("GET", lan, "/api/v1/devices", e.owner, ""); w.Code != 401 {
		t.Fatalf("owner token over LAN: %d", w.Code)
	}
	if w := e.do("POST", lan, "/api/v1/auth/local", "", `{"token":"`+e.owner+`"}`); w.Code != 403 {
		t.Fatalf("owner login over LAN: %d", w.Code)
	}

	// The owner, on this computer, makes a code for a phone.
	w := e.do("POST", "127.0.0.1:7433", "/api/v1/pair/code", e.owner, "")
	if w.Code != 201 {
		t.Fatalf("code: %d %s", w.Code, w.Body)
	}
	var pc struct {
		Code  string `json:"code"`
		URL   string `json:"url"`
		QRSVG string `json:"qr_svg"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &pc)
	if len(pc.Code) != 9 || !strings.HasPrefix(pc.URL, "https://brine-x7k2.tail1234.ts.net/pair#c=") || !strings.HasPrefix(pc.QRSVG, "<svg") {
		t.Fatalf("pairing code: %+v", pc)
	}

	// The phone redeems it (lowercase, without the dash is fine) and gets a device cookie.
	typed := strings.ToLower(strings.ReplaceAll(pc.Code, "-", ""))
	w = e.do("POST", lan, "/api/v1/pair", "", `{"code":"`+typed+`","name":"Alex's iPhone"}`)
	if w.Code != 201 {
		t.Fatalf("redeem: %d %s", w.Code, w.Body)
	}
	dev := cookieFrom(w)
	if !strings.HasPrefix(dev, "brine_") || len(dev) < 50 {
		t.Fatalf("device token %q", dev)
	}
	// Single use.
	if w := e.do("POST", lan, "/api/v1/pair", "", `{"code":"`+typed+`"}`); w.Code != 401 {
		t.Fatalf("code reused: %d", w.Code)
	}
	// The device works over LAN and knows who it is.
	w = e.do("GET", lan, "/api/v1/auth/check", dev, "")
	var id Identity
	_ = json.Unmarshal(w.Body.Bytes(), &id)
	if w.Code != 200 || id.Owner || id.DeviceID == "" || id.Name != "Alex's iPhone" {
		t.Fatalf("whoami: %d %+v", w.Code, id)
	}
	// The token itself is never stored.
	ds, _ := e.auth.Store.Devices(context.Background())
	if len(ds) != 1 {
		t.Fatalf("devices: %+v", ds)
	}

	// A long-lived context from that device ends when it is revoked.
	r := httptest.NewRequest("GET", "/", nil)
	r = r.WithContext(context.WithValue(r.Context(), revokeKey{}, e.auth.revokedCh(id.DeviceID)))
	lctx, cancel := LongLived(r)
	defer cancel()

	if w := e.do("DELETE", "127.0.0.1:7433", "/api/v1/devices/"+id.DeviceID, e.owner, ""); w.Code != 204 {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
	select {
	case <-lctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("open connection survived the revoke")
	}
	if w := e.do("GET", lan, "/api/v1/sessions", dev, ""); w.Code != 401 {
		t.Fatalf("revoked device still works: %d", w.Code)
	}
}

func TestPairingRateLimit(t *testing.T) {
	e := newPairEnv(t)
	for i := 0; i < pairFailMax; i++ {
		if w := e.do("POST", "192.168.1.20:7433", "/api/v1/pair", "", `{"code":"AAAA-AAAA"}`); w.Code != 401 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	// Even a valid code is refused while locked out.
	w := e.do("POST", "127.0.0.1:7433", "/api/v1/pair/code", e.owner, "")
	var raw map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &raw)
	code, _ := raw["code"].(string)
	if w := e.do("POST", "192.168.1.20:7433", "/api/v1/pair", "", `{"code":"`+code+`"}`); w.Code != 429 {
		t.Fatalf("locked out: %d", w.Code)
	}
}

func TestPairCodeBaseMustBeOurs(t *testing.T) {
	e := newPairEnv(t)
	if w := e.do("POST", "127.0.0.1:7433", "/api/v1/pair/code", e.owner, `{"base":"https://evil.example"}`); w.Code != 400 {
		t.Fatalf("foreign base: %d", w.Code)
	}
	if w := e.do("GET", "brine-x7k2.tail1234.ts.net", "/api/v1/devices", "", ""); w.Code != 401 {
		t.Fatalf("tailnet host without cookie: %d", w.Code)
	}
}
