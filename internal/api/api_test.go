package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/execx"
	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// okBackend accepts everything; the API tests only care about HTTP behaviour.
// onExec, when set, sees each exec (argv and stdin).
type okBackend struct {
	names  map[string]string
	onExec func(argv []string, stdin string)
}

func (b *okBackend) Name() string                                       { return "ok" }
func (b *okBackend) Detect(context.Context) (env.Info, error)           { return env.Info{}, nil }
func (b *okBackend) ImagePresent(context.Context, string) (bool, error) { return true, nil }
func (b *okBackend) Create(_ context.Context, s env.Spec) error {
	b.names[s.Name] = "running"
	return nil
}
func (b *okBackend) Exec(_ context.Context, _ string, argv []string, o env.ExecOpts) (execx.Result, error) {
	if b.onExec != nil {
		var in []byte
		if o.Stdin != nil {
			in, _ = io.ReadAll(o.Stdin)
		}
		b.onExec(argv, string(in))
	}
	return execx.Result{Stdout: []byte("screen text\n")}, nil
}
func (b *okBackend) Pause(context.Context, string) error   { return nil }
func (b *okBackend) Unpause(context.Context, string) error { return nil }
func (b *okBackend) Stop(context.Context, string) error    { return nil }
func (b *okBackend) Start(context.Context, string) error   { return nil }
func (b *okBackend) Remove(_ context.Context, n string) error {
	delete(b.names, n)
	return nil
}
func (b *okBackend) AttachCommand(string) (string, []string, []string, error) {
	return "/bin/sh", []string{"-c", "stty -echo; cat"}, os.Environ(), nil
}
func (b *okBackend) RunCommand(env.Spec) (string, []string, []string, error) {
	return "/bin/sh", []string{"-c", "stty -echo; cat"}, os.Environ(), nil
}
func (b *okBackend) List(context.Context) ([]env.Container, error) { return nil, nil }
func (b *okBackend) Stats(context.Context, []string) (map[string]env.Stats, error) {
	return nil, nil
}

// lastManager is the manager behind the latest server(t).
var lastManager *session.Manager

func server(t *testing.T) *httptest.Server {
	t.Helper()
	return serverWith(t, &okBackend{names: map[string]string{}})
}

func serverWith(t *testing.T, b *okBackend) *httptest.Server {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	repo := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}, {"-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "i"}} {
		c := exec.Command("git", a...)
		c.Dir = repo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	m := session.New(st, b, gitx.New(), session.Config{DataDir: data, Image: "img", MaxActive: 1})
	if _, err := m.AddProject(context.Background(), repo, "demo"); err != nil {
		t.Fatal(err)
	}
	lastManager = m
	ts := httptest.NewServer((&Server{M: m}).Handler())
	t.Cleanup(ts.Close)
	return ts
}

func call(t *testing.T, ts *httptest.Server, method, path, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAPIStatusCodes(t *testing.T) {
	ts := server(t)
	cases := []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/api/v1/sessions", `{"project":"demo","cli":"nope"}`, 400},
		{"POST", "/api/v1/sessions", `{"project":"demo","cli":"shell","extra":1}`, 400},
		{"POST", "/api/v1/sessions", `{"project":"missing","cli":"shell"}`, 400},
		{"POST", "/api/v1/sessions", `{"project":"demo","cli":"shell","name":"one"}`, 201},
		{"POST", "/api/v1/sessions", `{"project":"demo","cli":"shell"}`, 429}, // cap = 1
		{"GET", "/api/v1/sessions/one", "", 200},
		{"GET", "/api/v1/sessions/one/screen", "", 200},
		{"GET", "/api/v1/sessions/ghost", "", 404},
		{"POST", "/api/v1/sessions/one/resume", "", 409},
		{"GET", "/api/v1/sessions/one/shells", "", 200},
		{"POST", "/api/v1/sessions/one/shells", "", 201},
		{"DELETE", "/api/v1/sessions/one/shells/sh-1", "", 204},
		{"DELETE", "/api/v1/sessions/one/shells/main", "", 400}, // only extra shells can be closed
		{"DELETE", "/api/v1/sessions/one/shells/-t", "", 400},
		{"GET", "/api/v1/sessions/ghost/shells", "", 404},
		{"POST", "/api/v1/sessions/one/explode", "", 400},
		{"DELETE", "/api/v1/sessions/one", "", 400}, // purge must be explicit
		{"DELETE", "/api/v1/sessions/one?purge=yes", "", 400},
		{"DELETE", "/api/v1/sessions/one?purge=true", "", 204},
		{"GET", "/api/v1/sessions/one", "", 404},
	}
	for _, c := range cases {
		got, body := call(t, ts, c.method, c.path, c.body)
		if got != c.want {
			t.Errorf("%s %s: got %d want %d (%v)", c.method, c.path, got, c.want, body)
		}
	}
}

func TestListenUnixOwnerOnly(t *testing.T) {
	dir, err := os.MkdirTemp("", "brn")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "d", "s.sock")
	l, err := ListenUnix(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	st, _ := os.Stat(sock)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %o", st.Mode().Perm())
	}
	if _, err := ListenUnix(sock); err == nil {
		t.Fatal("second daemon allowed on a live socket")
	}
}

func TestAuthWrap(t *testing.T) {
	ts := server(t)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	a := &Auth{Token: strings.Repeat("a", 64), Port: "7433"}
	h := a.Wrap(ok, ok)
	_ = ts

	do := func(method, host, path, origin, cookie, body string) int {
		r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: CookieName, Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	good := strings.Repeat("a", 64)
	cases := []struct {
		name                                     string
		method, host, path, origin, cookie, body string
		want                                     int
	}{
		{"rebinding host", "GET", "evil.example:7433", "/api/v1/sessions", "", good, "", 403},
		{"wrong port", "GET", "127.0.0.1:9999", "/api/v1/sessions", "", good, "", 403},
		{"ui shell is public", "GET", "127.0.0.1:7433", "/", "", "", "", 204},
		{"api needs cookie", "GET", "127.0.0.1:7433", "/api/v1/sessions", "", "", "", 401},
		{"bad cookie", "GET", "localhost:7433", "/api/v1/sessions", "", "nope", "", 401},
		{"good cookie", "GET", "localhost:7433", "/api/v1/sessions", "", good, "", 204},
		{"post without origin", "POST", "127.0.0.1:7433", "/api/v1/sessions", "", good, "{}", 403},
		{"post cross origin", "POST", "127.0.0.1:7433", "/api/v1/sessions", "http://evil.example", good, "{}", 403},
		{"post same origin", "POST", "127.0.0.1:7433", "/api/v1/sessions", "http://127.0.0.1:7433", good, "{}", 204},
		{"login wrong token", "POST", "127.0.0.1:7433", "/api/v1/auth/local", "http://127.0.0.1:7433", "", `{"token":"x"}`, 401},
		{"login right token", "POST", "127.0.0.1:7433", "/api/v1/auth/local", "http://127.0.0.1:7433", "", `{"token":"` + good + `"}`, 204},
	}
	for _, c := range cases {
		if got := do(c.method, c.host, c.path, c.origin, c.cookie, c.body); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

func TestTokenFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ui-token")
	a, err := LoadOrCreateToken(p)
	if err != nil || len(a) != 64 {
		t.Fatal(err, a)
	}
	b, _ := LoadOrCreateToken(p)
	if a != b {
		t.Fatal("token not persistent")
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
}
