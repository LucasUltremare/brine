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
	"time"
)

// fakeOllama answers like Ollama's API. A pull of "slow:*" streams until
// the request ends; "missing:*" is unknown; "broken:*" fails midway.
type fakeOllama struct {
	mu      sync.Mutex
	models  []string
	deleted []string
	pulled  []string
	release chan struct{} // closed: slow pulls finish
}

func (f *fakeOllama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/version":
		fmt.Fprint(w, `{"version":"0.13.5"}`)
	case "GET /api/tags":
		f.mu.Lock()
		defer f.mu.Unlock()
		var ms []string
		for _, m := range f.models {
			ms = append(ms, fmt.Sprintf(`{"name":%q,"size":9300000000,"modified_at":"2026-12-01T10:00:00Z","details":{"family":"qwen3","parameter_size":"14.8B","quantization_level":"Q4_K_M"}}`, m))
		}
		fmt.Fprintf(w, `{"models":[%s]}`, strings.Join(ms, ","))
	case "GET /api/ps":
		fmt.Fprint(w, `{"models":[{"name":"qwen3:14b","size":10000,"size_vram":8000}]}`)
	case "DELETE /api/delete":
		f.mu.Lock()
		defer f.mu.Unlock()
		for i, m := range f.models {
			if m == body.Model {
				f.models = append(f.models[:i], f.models[i+1:]...)
				f.deleted = append(f.deleted, m)
				return
			}
		}
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"error":"model '%s' not found"}`, body.Model)
	case "POST /api/pull":
		if !body.Stream {
			w.WriteHeader(400)
			return
		}
		f.mu.Lock()
		f.pulled = append(f.pulled, body.Model)
		f.mu.Unlock()
		if strings.HasPrefix(body.Model, "missing") {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"error":"pull model manifest: file does not exist"}`)
			return
		}
		fl := w.(http.Flusher)
		line := func(s string) { fmt.Fprintln(w, s); fl.Flush() }
		line(`{"status":"pulling manifest"}`)
		line(`{"status":"pulling aaa","digest":"sha256:aaa","total":1000,"completed":250}`)
		line(`{"status":"pulling bbb","digest":"sha256:bbb","total":100,"completed":100}`)
		if strings.HasPrefix(body.Model, "broken") {
			line(`{"error":"max retries exceeded: connection reset"}`)
			return
		}
		if strings.HasPrefix(body.Model, "slow") {
			select {
			case <-r.Context().Done():
				return
			case <-f.release:
			}
		}
		line(`{"status":"pulling aaa","digest":"sha256:aaa","total":1000,"completed":1000}`)
		line(`{"status":"verifying sha256 digest"}`)
		line(`{"status":"writing manifest"}`)
		f.mu.Lock()
		f.models = append(f.models, body.Model)
		f.mu.Unlock()
		line(`{"status":"success"}`)
	default:
		w.WriteHeader(404)
	}
}

type memStore struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memStore) Setting(_ context.Context, k string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	return v, ok, nil
}

func (s *memStore) SetSetting(_ context.Context, k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}

type recorder struct {
	mu     sync.Mutex
	events []string
	pulls  []PullStatus
}

func (r *recorder) publish(typ string, d any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, typ)
	if p, ok := d.(PullStatus); ok {
		r.pulls = append(r.pulls, p)
	}
}

func setup(t *testing.T) (*Service, *fakeOllama, *recorder) {
	t.Helper()
	f := &fakeOllama{models: []string{"qwen3:14b"}, release: make(chan struct{})}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	t.Cleanup(func() {
		select {
		case <-f.release:
		default:
			close(f.release)
		}
	})
	rec := &recorder{}
	st := &memStore{m: map[string]string{SettingURL: ts.URL}}
	return &Service{St: st, Publish: rec.publish}, f, rec
}

// wait polls until the named download reaches state.
func wait(t *testing.T, s *Service, name, state string) PullStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, p := range s.Pulls() {
			if p.Name == name && p.State == state {
				return p
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s never reached %s: %+v", name, state, s.Pulls())
	return PullStatus{}
}

func TestNormalizeName(t *testing.T) {
	ok := map[string]string{
		"qwen3:14b":                        "qwen3:14b",
		" llama3.2 ":                       "llama3.2:latest",
		"hf.co/bartowski/Some-GGUF:Q4_K_M": "hf.co/bartowski/Some-GGUF:Q4_K_M",
		"library/gemma3":                   "library/gemma3:latest",
		"user/model:v1.0-q8_0":             "user/model:v1.0-q8_0",
	}
	for in, want := range ok {
		if got, err := NormalizeName(in); err != nil || got != want {
			t.Errorf("NormalizeName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", ":14b", "qwen3:", "a b", "qwen3:14b;rm", "../x", "a/../b", "-x", "a//b", "a:b:c", "x?y", strings.Repeat("a", 201)} {
		if _, err := NormalizeName(in); !errors.Is(err, ErrInput) {
			t.Errorf("NormalizeName(%q) accepted", in)
		}
	}
}

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://127.0.0.1:11434/": "http://127.0.0.1:11434",
		"https://gpu.lan:8443":    "https://gpu.lan:8443",
	} {
		if got, err := NormalizeURL(in); err != nil || got != want {
			t.Errorf("NormalizeURL(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"127.0.0.1:11434", "ftp://x", "http://", "http://u:p@x", "http://x/api", "http://x?a=1", "file:///etc"} {
		if _, err := NormalizeURL(in); !errors.Is(err, ErrInput) {
			t.Errorf("NormalizeURL(%q) accepted", in)
		}
	}
}

func TestStatus(t *testing.T) {
	s, _, _ := setup(t)
	st := s.Status(context.Background())
	if !st.Reachable || st.Version != "0.13.5" || len(st.Models) != 1 || st.Models[0].Details.ParameterSize != "14.8B" ||
		len(st.Loaded) != 1 || st.Loaded[0].SizeVRAM != 8000 {
		t.Fatalf("status = %+v", st)
	}
}

func TestStatusWithoutOllama(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	url := ts.URL
	ts.Close() // nothing listens there now
	s := &Service{St: &memStore{m: map[string]string{SettingURL: url}}}
	st := s.Status(context.Background())
	if st.Reachable || st.Error == "" || st.Models == nil || st.Pulls == nil {
		t.Fatalf("status = %+v", st)
	}
	if _, err := s.StartPull(context.Background(), "qwen3:8b"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("pull without Ollama: %v", err)
	}
}

func TestPullProgressAndDone(t *testing.T) {
	s, f, rec := setup(t)
	p, err := s.StartPull(context.Background(), "gemma3")
	if err != nil || p.Name != "gemma3:latest" {
		t.Fatalf("start: %+v %v", p, err)
	}
	done := wait(t, s, "gemma3:latest", PullDone)
	if done.Total != 1100 || done.Completed != 1100 {
		t.Fatalf("done totals = %+v", done)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var sawPartial, changed bool
	for _, x := range rec.pulls {
		if x.State == PullRunning && x.Completed > 0 && x.Completed < x.Total {
			sawPartial = true
		}
	}
	for _, e := range rec.events {
		changed = changed || e == EventChanged
	}
	if !sawPartial || !changed {
		t.Fatalf("events: partial=%v changed=%v %+v", sawPartial, changed, rec.pulls)
	}
	if st := s.Status(context.Background()); len(st.Models) != 2 || len(f.pulled) != 1 {
		t.Fatalf("after pull: %+v %v", st.Models, f.pulled)
	}
}

func TestPullFailures(t *testing.T) {
	s, _, _ := setup(t)
	ctx := context.Background()
	if _, err := s.StartPull(ctx, "missing:1b"); err != nil {
		t.Fatal(err)
	}
	if p := wait(t, s, "missing:1b", PullFailed); !strings.Contains(p.Error, "no model called") {
		t.Fatalf("missing: %+v", p)
	}
	if _, err := s.StartPull(ctx, "broken:1b"); err != nil {
		t.Fatal(err)
	}
	if p := wait(t, s, "broken:1b", PullFailed); !strings.Contains(p.Error, "connection reset") {
		t.Fatalf("broken: %+v", p)
	}
	if _, err := s.StartPull(ctx, "bad name"); !errors.Is(err, ErrInput) {
		t.Fatalf("bad name: %v", err)
	}
}

// Downloads run one at a time; a waiting one can be cancelled before it
// starts and a running one stops; asking twice queues once.
func TestPullQueueAndCancel(t *testing.T) {
	s, f, _ := setup(t)
	ctx := context.Background()
	for _, n := range []string{"slow:a", "slow:b", "qwen3:8b", "slow:a"} {
		if _, err := s.StartPull(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(s.Pulls()); got != 3 {
		t.Fatalf("pulls = %+v", s.Pulls())
	}
	for p := wait(t, s, "slow:a", PullRunning); p.Completed == 0; p = wait(t, s, "slow:a", PullRunning) {
		time.Sleep(5 * time.Millisecond) // until Ollama is sending it
	}
	wait(t, s, "slow:b", PullQueued)
	if _, err := s.CancelPull("slow:b"); err != nil {
		t.Fatal(err)
	}
	wait(t, s, "slow:b", PullCanceled)
	if _, err := s.CancelPull("slow:a"); err != nil {
		t.Fatal(err)
	}
	wait(t, s, "slow:a", PullCanceled)
	wait(t, s, "qwen3:8b", PullDone)
	f.mu.Lock()
	pulled := strings.Join(f.pulled, ",")
	f.mu.Unlock()
	if pulled != "slow:a,qwen3:8b" {
		t.Fatalf("Ollama was asked for %s", pulled)
	}
	// Forgetting a finished one, then an unknown one.
	if _, err := s.CancelPull("qwen3:8b"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CancelPull("qwen3:8b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second cancel: %v", err)
	}
}

func TestDelete(t *testing.T) {
	s, f, rec := setup(t)
	ctx := context.Background()
	if err := s.Delete(ctx, "qwen3:14b"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "qwen3:14b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if len(f.deleted) != 1 || rec.events[len(rec.events)-1] != EventChanged {
		t.Fatalf("deleted %v events %v", f.deleted, rec.events)
	}
}

func TestSettings(t *testing.T) {
	s, _, _ := setup(t)
	ctx := context.Background()
	got, err := s.SetSettings(ctx, Settings{URL: "http://gpu-box.lan:11434/"})
	if err != nil || got.URL != "http://gpu-box.lan:11434" {
		t.Fatalf("set: %+v %v", got, err)
	}
	if _, err := s.SetSettings(ctx, Settings{URL: "gpu-box"}); !errors.Is(err, ErrInput) {
		t.Fatalf("bad url: %v", err)
	}
	if got, _ := s.SetSettings(ctx, Settings{}); got.URL != DefaultURL {
		t.Fatalf("reset: %+v", got)
	}
}
