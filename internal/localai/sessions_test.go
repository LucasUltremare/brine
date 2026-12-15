package localai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// sessionOllama answers the calls sessions make. Models named "notools:*"
// cannot call tools.
type sessionOllama struct {
	mu      sync.Mutex
	version string
	models  []string
	shows   int
	created []map[string]any
}

func (f *sessionOllama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "GET /api/version":
		fmt.Fprintf(w, `{"version":%q}`, f.version)
	case "GET /api/tags":
		var ms []string
		for _, m := range f.models {
			ms = append(ms, fmt.Sprintf(`{"name":%q,"size":9300000000,"digest":"d-%s"}`, m, m))
		}
		fmt.Fprintf(w, `{"models":[%s]}`, strings.Join(ms, ","))
	case "POST /api/show":
		f.shows++
		caps := `["completion","tools"]`
		if strings.HasPrefix(body["model"].(string), "notools") {
			caps = `["completion"]`
		}
		fmt.Fprintf(w, `{"license":"long text","capabilities":%s}`, caps)
	case "POST /api/create":
		f.created = append(f.created, body)
		f.models = append(f.models, body["model"].(string))
		fmt.Fprint(w, `{"status":"success"}`)
	default:
		w.WriteHeader(404)
	}
}

func sessionSetup(t *testing.T, version string, models ...string) (*Service, *sessionOllama) {
	t.Helper()
	f := &sessionOllama{version: version, models: models}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	st := &memStore{m: map[string]string{SettingURL: ts.URL}}
	return &Service{St: st}, f
}

func TestSessionModels(t *testing.T) {
	s, f := sessionSetup(t, "0.14.1", "qwen3:14b", "notools:7b", ContextModel("qwen3:14b"))
	ms, err := s.SessionModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].Name != "notools:7b" || ms[0].Tools || ms[1].Name != "qwen3:14b" || !ms[1].Tools {
		t.Fatalf("models: %+v", ms)
	}
	if _, err := s.SessionModels(context.Background()); err != nil || f.shows != 2 {
		t.Fatalf("details are not cached: %d calls, %v", f.shows, err)
	}
	// The copies are Brine's: not in the status either.
	for _, m := range s.Status(context.Background()).Models {
		if IsContextModel(m.Name) {
			t.Fatalf("status lists the copy %s", m.Name)
		}
	}
}

func TestPrepareSession(t *testing.T) {
	ctx := context.Background()
	s, f := sessionSetup(t, "0.14.1", "qwen3:14b", "notools:7b")
	got, err := s.PrepareSession(ctx, "qwen3:14b")
	if err != nil || got != "qwen3:14b-brine-32k" {
		t.Fatalf("prepare: %q %v", got, err)
	}
	if len(f.created) != 1 || f.created[0]["from"] != "qwen3:14b" ||
		f.created[0]["parameters"].(map[string]any)["num_ctx"] != float64(SessionContext) {
		t.Fatalf("create: %+v", f.created)
	}
	// Once made, the copy is reused.
	if got, err := s.PrepareSession(ctx, "qwen3:14b"); err != nil || got != ContextModel("qwen3:14b") || len(f.created) != 1 {
		t.Fatalf("again: %q %v %d", got, err, len(f.created))
	}
	if _, err := s.PrepareSession(ctx, "notools:7b"); !errors.Is(err, ErrNoTools) {
		t.Fatalf("no tools: %v", err)
	}
	if _, err := s.PrepareSession(ctx, "llama3:8b"); !errors.Is(err, ErrInput) {
		t.Fatalf("not installed: %v", err)
	}
	if _, err := s.PrepareSession(ctx, ContextModel("qwen3:14b")); !errors.Is(err, ErrInput) {
		t.Fatalf("a copy as the model: %v", err)
	}
	if _, err := s.PrepareSession(ctx, "bad name!"); !errors.Is(err, ErrInput) {
		t.Fatalf("bad name: %v", err)
	}

	old, _ := sessionSetup(t, "0.13.5", "qwen3:14b")
	if _, err := old.PrepareSession(ctx, "qwen3:14b"); !errors.Is(err, ErrOld) {
		t.Fatalf("old ollama: %v", err)
	}
}

func TestVersionAtLeast(t *testing.T) {
	for _, c := range []struct {
		have string
		ok   bool
	}{{"0.14.0", true}, {"0.14.3", true}, {"0.15.0-rc1", true}, {"1.0.0", true}, {"0.13.9", false}, {"0.9.0", false}, {"dev", true}} {
		if got := versionAtLeast(c.have, MinOllamaVersion); got != c.ok {
			t.Errorf("%s: %v", c.have, got)
		}
	}
}
