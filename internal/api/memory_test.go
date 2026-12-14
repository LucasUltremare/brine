package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/memory"
	fs "github.com/LucasUltremare/brine/internal/redact/fakesecret"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

func memoryServer(t *testing.T) (*httptest.Server, *store.Store, string) {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := session.New(st, &okBackend{names: map[string]string{}}, gitx.New(), session.Config{DataDir: data, Image: "img", MaxActive: 1})
	for _, name := range []string{"demo", "other"} {
		repo := t.TempDir()
		for _, a := range [][]string{{"init", "-q"}, {"-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "i"}} {
			c := exec.Command("git", a...)
			c.Dir = repo
			if out, err := c.CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
		}
		if _, err := m.AddProject(context.Background(), repo, name); err != nil {
			t.Fatal(err)
		}
	}
	sw := &memory.Switch{Settings: st, Path: filepath.Join(data, "memory.db")}
	t.Cleanup(func() { sw.Close() })
	ts := httptest.NewServer((&Server{M: m, Memory: sw}).Handler())
	t.Cleanup(ts.Close)
	return ts, st, data
}

func TestMemoryAPIOff(t *testing.T) {
	ts, _, data := memoryServer(t)
	for _, c := range []struct{ m, p, b string }{
		{"GET", "/api/v1/memory", ""},
		{"POST", "/api/v1/memory", `{"kind":"note","body":"x"}`},
		{"DELETE", "/api/v1/memory?all=true", `{"confirm":"forget"}`},
		{"GET", "/api/v1/memory/status", ""},
		{"GET", "/api/v1/memory/brief?project=demo", ""},
		{"GET", "/api/v1/memory/m-1", ""},
		{"PATCH", "/api/v1/memory/m-1", `{}`},
		{"DELETE", "/api/v1/memory/m-1", ""},
	} {
		code, body := call(t, ts, c.m, c.p, c.b)
		if code != 404 || body["error"] != "memory is off" {
			t.Errorf("%s %s: %d %v", c.m, c.p, code, body)
		}
	}
	if _, err := os.Stat(filepath.Join(data, "memory.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("memory.db created while off")
	}
	_, set := call(t, ts, "GET", "/api/v1/settings", "")
	if mem := set["memory"].(map[string]any); mem["enabled"] != false || mem["brief"] != false {
		t.Fatalf("settings: %v", set["memory"])
	}
}

func TestMemoryAPI(t *testing.T) {
	ts, _, data := memoryServer(t)
	if code, _ := call(t, ts, "PATCH", "/api/v1/settings", `{"memory":{"enabled":true}}`); code != 200 {
		t.Fatalf("turn on: %d", code)
	}
	if _, err := os.Stat(filepath.Join(data, "memory.db")); err != nil {
		t.Fatal("turning memory on did not create memory.db")
	}
	tok := fs.StripeLive()
	code, body := call(t, ts, "POST", "/api/v1/memory", `{"kind":"decision","project":"demo","body":"Auth: sessions in cookies, not JWT. Old key `+tok+` is revoked.","pinned":true}`)
	if code != 201 {
		t.Fatalf("add: %d %v", code, body)
	}
	m := body["memory"].(map[string]any)
	id := m["id"].(string)
	if strings.Contains(m["body"].(string), tok) || m["author"] != "user" || m["pinned"] != true || body["redacted"] != float64(1) {
		t.Fatalf("stored %v", body)
	}
	cases := []struct {
		m, p, b string
		want    int
	}{
		{"POST", "/api/v1/memory", `{"kind":"rumor","project":"demo","body":"x"}`, 400},
		{"POST", "/api/v1/memory", `{"kind":"fix","body":"no project"}`, 400},
		{"POST", "/api/v1/memory", `{"kind":"fix","project":"ghost","body":"x"}`, 404},
		{"POST", "/api/v1/memory", `{"body":"x","extra":1}`, 400},
		{"POST", "/api/v1/memory", `{"kind":"note","project":"other","body":"other project note"}`, 201},
		{"GET", "/api/v1/memory", "", 200},
		{"GET", "/api/v1/memory?project=demo&kind=decision", "", 200},
		{"GET", "/api/v1/memory?kind=rumor", "", 400},
		{"GET", "/api/v1/memory?before=soon", "", 400},
		{"GET", "/api/v1/memory?q=cookies", "", 200},
		{"GET", "/api/v1/memory/" + id, "", 200},
		{"GET", "/api/v1/memory/m-ghost", "", 404},
		{"PATCH", "/api/v1/memory/" + id, `{"body":"Auth: sessions in cookies."}`, 200},
		{"PATCH", "/api/v1/memory/" + id, `{"kind":"rumor"}`, 400},
		{"PATCH", "/api/v1/memory/m-ghost", `{"pinned":false}`, 404},
		{"GET", "/api/v1/memory/status", "", 200},
		{"GET", "/api/v1/memory/brief?project=demo", "", 200},
		{"GET", "/api/v1/memory/brief", "", 400},
		{"DELETE", "/api/v1/memory?project=other", `{}`, 400},
		{"DELETE", "/api/v1/memory?project=other&all=true", `{"confirm":"forget"}`, 400},
		{"DELETE", "/api/v1/memory?project=other", `{"confirm":"forget"}`, 200},
		{"DELETE", "/api/v1/memory/m-ghost", "", 404},
	}
	for _, c := range cases {
		if got, body := call(t, ts, c.m, c.p, c.b); got != c.want {
			t.Errorf("%s %s: got %d want %d (%v)", c.m, c.p, got, c.want, body)
		}
	}
	_, body = call(t, ts, "GET", "/api/v1/memory?q=cookies", "")
	if rs := body["results"].([]any); len(rs) != 1 {
		t.Fatalf("search: %v", body)
	}
	_, body = call(t, ts, "GET", "/api/v1/memory/brief?project=demo", "")
	if b := body["brief"].(map[string]any); !strings.Contains(b["text"].(string), id) || body["on"] != false {
		t.Fatalf("brief: %v", body)
	}
	_, body = call(t, ts, "GET", "/api/v1/memory/status", "")
	if st := body["status"].(map[string]any); st["total"] != float64(1) {
		t.Fatalf("status: %v", body)
	}
	if code, _ := call(t, ts, "DELETE", "/api/v1/memory/"+id, ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, body := call(t, ts, "DELETE", "/api/v1/memory?all=true", `{"confirm":"forget"}`); code != 200 || body["forgotten"] != float64(0) {
		t.Fatalf("forget all: %d %v", code, body)
	}
	if code, _ := call(t, ts, "PATCH", "/api/v1/settings", `{"memory":{"brief":true,"project_brief":{"ghost":true}}}`); code != 400 {
		t.Fatalf("unknown project accepted: %d", code)
	}
	// Off again: 404, the file stays.
	if code, _ := call(t, ts, "PATCH", "/api/v1/settings", `{"memory":{"enabled":false}}`); code != 200 {
		t.Fatal("turn off")
	}
	if code, _ := call(t, ts, "GET", "/api/v1/memory", ""); code != 404 {
		t.Fatal("answered while off")
	}
	if _, err := os.Stat(filepath.Join(data, "memory.db")); err != nil {
		t.Fatal("file removed when turned off")
	}
}

func TestMemoryViewOnly(t *testing.T) {
	e := newPairEnv(t)
	const lan = "192.168.1.20:7433"
	dev := e.pairAs("view", "TV")
	for _, c := range []struct{ m, p string }{
		{"POST", "/api/v1/memory"},
		{"PATCH", "/api/v1/memory/m-1"},
		{"DELETE", "/api/v1/memory/m-1"},
		{"DELETE", "/api/v1/memory?all=true"},
	} {
		if w := e.do(c.m, lan, c.p, dev, `{}`); w.Code != 403 {
			t.Errorf("%s %s by a viewer: %d", c.m, c.p, w.Code)
		}
	}
	// Reading is allowed (here memory is off, so it is a 404, not a 403).
	if w := e.do("GET", lan, "/api/v1/memory", dev, ""); w.Code != 404 {
		t.Errorf("viewer read: %d", w.Code)
	}
}
