package api

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
	"github.com/LucasUltremare/brine/internal/watch"
)

func watchServer(t *testing.T, withWatch bool) *httptest.Server {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := session.New(st, &okBackend{names: map[string]string{}}, gitx.New(), session.Config{DataDir: data, Image: "img", MaxActive: 1})
	srv := &Server{M: m}
	if withWatch {
		srv.Watch = &watch.Watcher{St: st}
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestWatchAPI(t *testing.T) {
	ts := watchServer(t, true)
	_, set := call(t, ts, "GET", "/api/v1/settings", "")
	wc, _ := set["watch"].(map[string]any)
	if wc == nil || wc["enabled"] != false || wc["interval_minutes"] != float64(watch.DefaultInterval) {
		t.Fatalf("settings watch = %v", set["watch"])
	}
	if code, body := call(t, ts, "POST", "/api/v1/watch/check", ""); code != 409 {
		t.Fatalf("check while off: %d %v", code, body)
	}
	if code, _ := call(t, ts, "PATCH", "/api/v1/settings", `{"watch":{"interval_minutes":1}}`); code != 400 {
		t.Fatalf("too short an interval: %d", code)
	}
	if code, _ := call(t, ts, "PATCH", "/api/v1/settings", `{"watch":{"branches":["bad pattern"]}}`); code != 400 {
		t.Fatalf("bad pattern: %d", code)
	}
	code, set := call(t, ts, "PATCH", "/api/v1/settings", `{"watch":{"enabled":true,"interval_minutes":30,"branches":["release/*"]}}`)
	if wc, _ := set["watch"].(map[string]any); code != 200 || wc["enabled"] != true || wc["interval_minutes"] != float64(30) {
		t.Fatalf("turn on: %d %v", code, set)
	}
	if code, body := call(t, ts, "POST", "/api/v1/watch/check", ""); code != 200 || body["updates"] == nil {
		t.Fatalf("check: %d %v", code, body)
	}
	code, body := call(t, ts, "GET", "/api/v1/watch", "")
	if code != 200 || body["last_check"] == nil {
		t.Fatalf("status: %d %v", code, body)
	}
}

func TestWatchAPIMissing(t *testing.T) {
	ts := watchServer(t, false)
	if _, set := call(t, ts, "GET", "/api/v1/settings", ""); set["watch"] != nil {
		t.Fatalf("watch = %v", set["watch"])
	}
	if code, _ := call(t, ts, "GET", "/api/v1/watch", ""); code != 409 {
		t.Fatalf("status: %d", code)
	}
	if code, _ := call(t, ts, "PATCH", "/api/v1/settings", `{"watch":{"enabled":true}}`); code != 409 {
		t.Fatalf("patch: %d", code)
	}
}
