package api

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/preview"
	"github.com/LucasUltremare/brine/internal/store"
)

// apiRoutes lists every route registered in api.go, with {params} filled in.
func apiRoutes(t *testing.T) [][2]string {
	t.Helper()
	src, err := os.ReadFile("api.go")
	if err != nil {
		t.Fatal(err)
	}
	var out [][2]string
	for _, m := range regexp.MustCompile(`"(GET|POST|PUT|PATCH|DELETE) (/api/[^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		out = append(out, [2]string{m[1], regexp.MustCompile(`\{[a-z]+\}`).ReplaceAllString(m[2], "x")})
	}
	if len(out) < 50 {
		t.Fatalf("found only %d routes", len(out))
	}
	return out
}

// A session's preview runs on another port of the same host: same-site, so
// the SameSite=Strict cookie goes along with whatever it sends. The API must
// refuse all of it, GETs and WebSockets included, before any handler runs.
func TestAPIRefusesPreviewOrigin(t *testing.T) {
	reached := 0
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached++; w.WriteHeader(204) })
	a := &Auth{Token: strings.Repeat("a", 64), Port: "7433"}
	h := a.Wrap(api, api)
	const preview = "http://127.0.0.1:7440"
	// Any 16 bytes, base64: what a browser sends as its WebSocket key.
	wsKey := base64.StdEncoding.EncodeToString([]byte("test-ws-key-0016"))
	attacks := map[string]map[string]string{
		"fetch":           {"Origin": preview, "Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "cors"},
		"no-cors request": {"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "image"},
		"navigation":      {"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"},
		"websocket": {"Origin": preview, "Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "websocket",
			"Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": wsKey},
		"old browser": {"Origin": preview},
		"cross-site":  {"Sec-Fetch-Site": "cross-site"},
	}
	for _, rt := range apiRoutes(t) {
		for name, hdr := range attacks {
			r := httptest.NewRequest(rt[0], "http://127.0.0.1:7433"+rt[1], strings.NewReader("{}"))
			r.Host = "127.0.0.1:7433"
			for k, v := range hdr {
				r.Header.Set(k, v)
			}
			r.AddCookie(&http.Cookie{Name: CookieName, Value: a.Token})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Errorf("%s %s (%s): %d", rt[0], rt[1], name, w.Code)
			}
		}
	}
	if reached != 0 {
		t.Fatalf("%d refused requests reached a handler", reached)
	}
	// The UI itself still works.
	for _, hdr := range []map[string]string{
		{"Sec-Fetch-Site": "same-origin", "Origin": "http://127.0.0.1:7433"},
		{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "websocket", "Origin": "http://127.0.0.1:7433"},
		{"Sec-Fetch-Site": "none"},
		{},
	} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:7433/api/v1/sessions", nil)
		r.Host = "127.0.0.1:7433"
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		r.AddCookie(&http.Cookie{Name: CookieName, Value: a.Token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 204 {
			t.Errorf("UI request %v: %d", hdr, w.Code)
		}
	}
	// And keeps its frame and opener protections.
	r := httptest.NewRequest("GET", "http://127.0.0.1:7433/", nil)
	r.Host = "127.0.0.1:7433"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Header().Get("X-Frame-Options") != "DENY" || w.Header().Get("Cross-Origin-Opener-Policy") != "same-origin-allow-popups" {
		t.Errorf("UI headers: %v", w.Header())
	}
}

// Cookie tossing: a site on another port of this host plants cookies named
// like Brine's. The real one must still sign the UI in.
func TestAuthCookieTossing(t *testing.T) {
	e := newPairEnv(t)
	dev := e.pairAs("full", "phone")
	const lan = "192.168.1.20:7433"
	r := httptest.NewRequest("GET", "http://"+lan+"/api/v1/auth/check", nil)
	r.Host = lan
	// Planted ones first, as a more specific path would order them.
	r.Header.Set("Cookie", CookieName+"=planted; "+CookieName+"=brine_planted; "+hostCookie+"=x; "+CookieName+"="+dev)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("with planted cookies: %d %s", w.Code, w.Body)
	}
	// Planted alone is nobody.
	r = httptest.NewRequest("GET", "http://"+lan+"/api/v1/auth/check", nil)
	r.Host = lan
	r.Header.Set("Cookie", CookieName+"=planted; "+CookieName+"=brine_x")
	w = httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("planted only: %d", w.Code)
	}
	// The owner token never counts off loopback, even among others.
	r = httptest.NewRequest("GET", "http://"+lan+"/api/v1/auth/check", nil)
	r.Host = lan
	r.Header.Set("Cookie", CookieName+"=planted; "+CookieName+"="+e.owner)
	w = httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("owner token on the LAN: %d", w.Code)
	}
}

// Over HTTPS (Tailscale) the cookie is __Host- prefixed, and an older one
// moves to that name.
func TestHostPrefixedCookie(t *testing.T) {
	e := newPairEnv(t)
	const ts = "brine-x7k2.tail1234.ts.net"
	w := e.do("POST", "127.0.0.1:7433", "/api/v1/pair/code", e.owner, `{"role":"full"}`)
	code := strings.Split(strings.Split(w.Body.String(), `"code":"`)[1], `"`)[0]
	r := httptest.NewRequest("POST", "https://"+ts+"/api/v1/pair", strings.NewReader(`{"code":"`+code+`","name":"tab"}`))
	r.Host, r.TLS = ts, &tls.ConnectionState{}
	r.Header.Set("Origin", "https://"+ts)
	w = httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	var c *http.Cookie
	for _, ck := range w.Result().Cookies() {
		c = ck
	}
	if w.Code != 201 || c == nil || c.Name != "__Host-brine_auth" || !c.Secure || c.Path != "/" || c.Domain != "" {
		t.Fatalf("pair over https: %d %+v", w.Code, c)
	}
	// It signs in, and a legacy name gets moved.
	for _, name := range []string{hostCookie, CookieName} {
		r = httptest.NewRequest("GET", "https://"+ts+"/api/v1/auth/check", nil)
		r.Host, r.TLS = ts, &tls.ConnectionState{}
		r.AddCookie(&http.Cookie{Name: name, Value: c.Value})
		w = httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d", name, w.Code)
		}
		set := w.Header().Values("Set-Cookie")
		if name == CookieName && (len(set) != 2 || !strings.HasPrefix(set[0], hostCookie+"=") || !strings.Contains(set[1], "Max-Age=0")) {
			t.Errorf("legacy cookie not moved: %q", set)
		}
		if name == hostCookie && len(set) != 0 {
			t.Errorf("set cookies needlessly: %q", set)
		}
	}
}

func TestPreviewIdentity(t *testing.T) {
	e := newPairEnv(t)
	dev := e.pairAs("full", "phone")
	view := e.pairAs("view", "tv")
	id := func(host, cookies string) (string, bool) {
		r := httptest.NewRequest("GET", "http://"+host+"/", nil)
		r.Host = host
		r.Header.Set("Cookie", cookies)
		v, ok := e.auth.PreviewIdentity(r)
		switch {
		case !ok:
			return "", false
		case v.Owner:
			return "owner", true
		case v.ReadOnly:
			return "view:" + v.DeviceID, true
		}
		return "device:" + v.DeviceID, true
	}
	if who, ok := id("127.0.0.1:7440", CookieName+"="+e.owner); !ok || who != "owner" {
		t.Errorf("owner on loopback: %q %v", who, ok)
	}
	if _, ok := id("192.168.1.20:7440", CookieName+"="+e.owner); ok {
		t.Error("owner token accepted off loopback")
	}
	if who, ok := id("192.168.1.20:7440", CookieName+"=junk; "+CookieName+"="+dev); !ok || !strings.HasPrefix(who, "device:") {
		t.Errorf("device among planted cookies: %q %v", who, ok)
	}
	if who, ok := id("192.168.1.20:7440", CookieName+"="+view); !ok || !strings.HasPrefix(who, "view:") {
		t.Errorf("view-only device: %q %v", who, ok)
	}
	// A revoked device is nobody, and its channel is closed.
	who, _ := id("192.168.1.20:7440", CookieName+"="+dev)
	devID := strings.TrimPrefix(who, "device:")
	ch := e.auth.Revoked(devID)
	if err := e.auth.Revoke(context.Background(), devID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Error("revoke channel still open")
	}
	if _, ok := id("192.168.1.20:7440", CookieName+"="+dev); ok {
		t.Error("revoked device still identified")
	}
}

func TestViewerMayAskForPreview(t *testing.T) {
	r := httptest.NewRequest("POST", "http://127.0.0.1:7433/api/v1/sessions/x/preview", nil)
	if !viewerMayCall(r) {
		t.Error("view-only device cannot reach the preview handler (which applies the setting)")
	}
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/v1/sessions/x/stop"},
		// A session or a terminal named "preview".
		{"DELETE", "/api/v1/sessions/preview"},
		{"POST", "/api/v1/sessions/preview"},
		{"DELETE", "/api/v1/sessions/x/shells/preview"},
		{"POST", "/api/v1/sessions/x/shells/preview"},
		{"DELETE", "/api/v1/sessions/x/preview"},
		{"POST", "/api/v1/sessions//preview"},
	} {
		if viewerMayCall(httptest.NewRequest(c.method, "http://127.0.0.1:7433"+c.path, nil)) {
			t.Errorf("view-only device may %s %s", c.method, c.path)
		}
	}
}

// Over Tailscale's HTTPS the UI is on the default port, so the browser sends
// a Host with no port: the preview must still see the host name.
func TestPreviewHostWithoutPort(t *testing.T) {
	e, p := rulesEnv(t)
	now := time.Now()
	if err := e.auth.Store.AddSession(context.Background(), store.Session{ID: "s1", ProjectID: p.ID, Name: "web",
		CLI: "claude", Status: store.StatusRunning, ContainerName: "brine-s1", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	e.srv.Preview = preview.New(preview.Config{Ports: []int{7440}, HostOK: func(h string) bool {
		mu.Lock()
		seen = append(seen, h)
		mu.Unlock()
		return false
	}})
	defer e.srv.Preview.Close()
	for host, want := range map[string]string{
		"brine-x7k2.tail1234.ts.net": "brine-x7k2.tail1234.ts.net",
		"192.168.1.20:7433":          "192.168.1.20",
	} {
		mu.Lock()
		seen = nil
		mu.Unlock()
		w := e.do("GET", host, "/api/v1/sessions/s1/preview", e.pairAs("full", "Phone "+host), "")
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", host, w.Code, w.Body)
		}
		mu.Lock()
		got := slices.Clone(seen)
		mu.Unlock()
		if len(got) == 0 || got[len(got)-1] != want {
			t.Errorf("%s: preview asked about host %q, want %q", host, got, want)
		}
	}
}

func TestHostname(t *testing.T) {
	for host, want := range map[string]string{
		"brine-x7k2.tail1234.ts.net":     "brine-x7k2.tail1234.ts.net",
		"brine-x7k2.tail1234.ts.net:443": "brine-x7k2.tail1234.ts.net",
		"192.168.1.20:7433":              "192.168.1.20",
		"[fd7a:115c:a1e0::1]":            "fd7a:115c:a1e0::1",
		"[fd7a:115c:a1e0::1]:7433":       "fd7a:115c:a1e0::1",
	} {
		r := httptest.NewRequest("GET", "http://x/", nil)
		r.Host = host
		if got := hostname(r); got != want {
			t.Errorf("hostname(%q) = %q, want %q", host, got, want)
		}
	}
}
