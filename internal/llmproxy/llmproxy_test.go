package llmproxy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// upstream records what reaches the model server.
type upstream struct {
	mu    sync.Mutex
	paths []string
	body  map[string]any
	hdr   http.Header
	block chan struct{} // non-nil: hold requests until closed
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u.block != nil {
		<-u.block
	}
	u.mu.Lock()
	u.paths = append(u.paths, r.Method+" "+r.URL.RequestURI())
	u.hdr = r.Header.Clone()
	_ = json.NewDecoder(r.Body).Decode(&u.body)
	u.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Set-Cookie", "x=y")
	io.WriteString(w, "event: message_start\ndata: {}\n\n")
}

const (
	good    = "tok-running"
	stopped = "tok-stopped"
)

func setup(t *testing.T) (*httptest.Server, *upstream, *Proxy) {
	t.Helper()
	u := &upstream{}
	up := httptest.NewServer(u)
	t.Cleanup(up.Close)
	p := &Proxy{
		Check: func(tok string) (string, bool) {
			switch tok {
			case good:
				return "s-1", true
			case stopped:
				return "s-2", true
			}
			return "", false
		},
		Resolve: func(_ context.Context, id string) (Target, error) {
			if id == "s-1" {
				return Target{BaseURL: up.URL, Model: "qwen3:14b-brine-32k"}, nil
			}
			return Target{}, errors.New("this session has ended")
		},
	}
	mux := http.NewServeMux()
	mux.Handle(Prefix+"/", p)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, u, p
}

func call(t *testing.T, srv *httptest.Server, method, path, tok string, hdr map[string]string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(`{"model":"claude-opus-4","max_tokens":10,"messages":[]}`))
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestForwardsWithTheSessionsModel(t *testing.T) {
	srv, u, _ := setup(t)
	resp, body := call(t, srv, "POST", "/llm/v1/messages?beta=true", good, map[string]string{
		"Anthropic-Version": "2023-06-01", "Cookie": "session=secret", "X-Api-Key": "other",
	})
	if resp.StatusCode != 200 || !strings.Contains(body, "message_start") {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("response headers: %v", resp.Header)
	}
	if len(u.paths) != 1 || u.paths[0] != "POST /v1/messages" {
		t.Fatalf("upstream got %v (the query is dropped)", u.paths)
	}
	if u.body["model"] != "qwen3:14b-brine-32k" || u.body["max_tokens"] != float64(10) {
		t.Fatalf("body: %v", u.body)
	}
	for _, h := range []string{"Authorization", "Cookie", "X-Api-Key"} {
		if u.hdr.Get(h) != "" {
			t.Fatalf("%s reached the model server", h)
		}
	}
	if u.hdr.Get("Anthropic-Version") != "2023-06-01" {
		t.Fatalf("anthropic-version was dropped: %v", u.hdr)
	}
	// x-api-key works as the token too.
	if resp, _ := call(t, srv, "POST", "/llm/v1/messages/count_tokens", "", map[string]string{"X-Api-Key": good}); resp.StatusCode != 200 {
		t.Fatalf("x-api-key: %d", resp.StatusCode)
	}
}

func TestInvalidToken(t *testing.T) {
	srv, u, _ := setup(t)
	for _, tok := range []string{"", "nope", good + "x"} {
		resp, body := call(t, srv, "POST", "/llm/v1/messages", tok, nil)
		if resp.StatusCode != 401 || !strings.Contains(body, "authentication_error") {
			t.Fatalf("token %q: %d %s", tok, resp.StatusCode, body)
		}
	}
	// Without a token even a forbidden route says only "unauthorized".
	if resp, _ := call(t, srv, "POST", "/llm/api/pull", "", nil); resp.StatusCode != 401 {
		t.Fatalf("forbidden route without token: %d", resp.StatusCode)
	}
	if len(u.paths) != 0 {
		t.Fatalf("upstream was called: %v", u.paths)
	}
}

func TestForbiddenRoutes(t *testing.T) {
	srv, u, _ := setup(t)
	for _, c := range []struct{ method, path string }{
		{"POST", "/llm/api/pull"},
		{"DELETE", "/llm/api/delete"},
		{"POST", "/llm/api/create"},
		{"POST", "/llm/api/chat"},
		{"POST", "/llm/api/generate"},
		{"GET", "/llm/api/tags"},
		{"GET", "/llm/v1/models"},
		{"POST", "/llm/v1/chat/completions"},
		{"GET", "/llm/v1/messages"},
		{"POST", "/llm/v1/messages/../../api/pull"},
		{"POST", "/llm/v1/messages/"},
		{"POST", "/llm"},
	} {
		resp, _ := call(t, srv, c.method, c.path, good, nil)
		if resp.StatusCode != 403 && resp.StatusCode != 404 && resp.StatusCode != 301 && resp.StatusCode != 307 {
			t.Errorf("%s %s: %d", c.method, c.path, resp.StatusCode)
		}
	}
	if len(u.paths) != 0 {
		t.Fatalf("upstream was called: %v", u.paths)
	}
}

func TestEndedSession(t *testing.T) {
	srv, u, _ := setup(t)
	resp, body := call(t, srv, "POST", "/llm/v1/messages", stopped, nil)
	if resp.StatusCode != 403 || !strings.Contains(body, "ended") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if len(u.paths) != 0 {
		t.Fatalf("upstream was called: %v", u.paths)
	}
}

func TestRefusesBrowsersAndBadBodies(t *testing.T) {
	srv, _, _ := setup(t)
	if resp, _ := call(t, srv, "POST", "/llm/v1/messages", good, map[string]string{"Origin": "http://evil.example"}); resp.StatusCode != 403 {
		t.Fatalf("origin: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/llm/v1/messages", strings.NewReader(`[1,2]`))
	req.Header.Set("Authorization", "Bearer "+good)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("not an object: %d", resp.StatusCode)
	}
	big := strings.NewReader(`{"x":"` + strings.Repeat("a", MaxBody) + `"}`)
	req, _ = http.NewRequest("POST", srv.URL+"/llm/v1/messages", big)
	req.Header.Set("Authorization", "Bearer "+good)
	if resp, err = http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		if resp.StatusCode != 413 {
			t.Fatalf("too big: %d", resp.StatusCode)
		}
	}
}

func TestInFlightLimit(t *testing.T) {
	srv, u, p := setup(t)
	u.block = make(chan struct{})
	var wg sync.WaitGroup
	codes := make(chan int, MaxInFlight+1)
	for range MaxInFlight {
		wg.Go(func() {
			resp, _ := call(t, srv, "POST", "/llm/v1/messages", good, nil)
			codes <- resp.StatusCode
		})
	}
	// Wait until all of them hold a slot.
	for {
		p.mu.Lock()
		n := p.inFlight["s-1"]
		p.mu.Unlock()
		if n == MaxInFlight {
			break
		}
		runtime.Gosched()
	}
	if resp, _ := call(t, srv, "POST", "/llm/v1/messages", good, nil); resp.StatusCode != 429 {
		t.Fatalf("over the limit: %d", resp.StatusCode)
	}
	close(u.block)
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != 200 {
			t.Fatalf("held request: %d", c)
		}
	}
	if len(p.inFlight) != 0 {
		t.Fatalf("slots not released: %v", p.inFlight)
	}
}

func TestChatMachineNamesReadiedModels(t *testing.T) {
	u := &upstream{}
	up := httptest.NewServer(u)
	defer up.Close()
	p := &Proxy{
		Check: func(tok string) (string, bool) { return "s-machine", tok == "tok-machine" },
		Resolve: func(context.Context, string) (Target, error) {
			return Target{BaseURL: up.URL, Allow: func(m string) bool { return strings.HasSuffix(m, "-brine-32k") }}, nil
		},
	}
	srv := httptest.NewServer(p)
	defer srv.Close()
	send := func(body string) int {
		req, _ := http.NewRequest("POST", srv.URL+"/llm/v1/messages", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok-machine")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := send(`{"model":"qwen3:14b-brine-32k","messages":[]}`); c != 200 || u.body["model"] != "qwen3:14b-brine-32k" {
		t.Fatalf("readied model: %d %v", c, u.body)
	}
	for _, b := range []string{`{"model":"qwen3:14b","messages":[]}`, `{"model":"","messages":[]}`, `{"messages":[]}`, `{"model":7}`} {
		if c := send(b); c != 403 {
			t.Fatalf("%s: %d", b, c)
		}
	}
	if len(u.paths) != 1 {
		t.Fatalf("upstream calls: %v", u.paths)
	}
}
