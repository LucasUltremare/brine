package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/localai"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// fakeOllama is the smallest Ollama the API needs: one model installed,
// pulls that finish at once, deletes of that one model.
func fakeOllama(t *testing.T) *httptest.Server {
	t.Helper()
	installed := true
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/version":
			fmt.Fprint(w, `{"version":"0.13.5"}`)
		case "GET /api/tags":
			if installed {
				fmt.Fprint(w, `{"models":[{"name":"qwen3:14b","size":9300000000}]}`)
			} else {
				fmt.Fprint(w, `{"models":[]}`)
			}
		case "GET /api/ps":
			fmt.Fprint(w, `{"models":[]}`)
		case "POST /api/pull":
			fmt.Fprintln(w, `{"status":"pulling manifest"}`)
			fmt.Fprintln(w, `{"status":"success"}`)
		case "DELETE /api/delete":
			if !installed {
				w.WriteHeader(404)
				fmt.Fprint(w, `{"error":"not found"}`)
				return
			}
			installed = false
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func localAIServer(t *testing.T, with bool, setup ...func(*session.Manager)) (*httptest.Server, *store.Store) {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := session.New(st, &okBackend{names: map[string]string{}}, gitx.New(), session.Config{DataDir: data, Image: "img", MaxActive: 1})
	for _, f := range setup {
		f(m)
	}
	srv := &Server{M: m}
	if with {
		srv.LocalAI = &localai.Service{St: st}
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, st
}

func TestLocalAIAPI(t *testing.T) {
	ts, st := localAIServer(t, true)
	ollama := fakeOllama(t)

	// The default address has nothing in tests' reach, or the fake: point
	// it at the fake first, and check a bad address is refused.
	if code, _ := call(t, ts, "PATCH", "/api/v1/local-ai/settings", `{"url":"not a url"}`); code != 400 {
		t.Fatalf("bad url: %d", code)
	}
	if code, body := call(t, ts, "PATCH", "/api/v1/local-ai/settings", `{"url":"`+ollama.URL+`/"}`); code != 200 || body["url"] != ollama.URL {
		t.Fatalf("set url: %d %v", code, body)
	}
	code, body := call(t, ts, "GET", "/api/v1/local-ai", "")
	if models, _ := body["models"].([]any); code != 200 || body["reachable"] != true || len(models) != 1 {
		t.Fatalf("status: %d %v", code, body)
	}

	if code, _ := call(t, ts, "POST", "/api/v1/local-ai/models", `{"name":"qwen3 14b"}`); code != 400 {
		t.Fatalf("bad name: %d", code)
	}
	code, body = call(t, ts, "POST", "/api/v1/local-ai/models", `{"name":"hf.co/user/repo:Q4_K_M"}`)
	if code != 202 || body["name"] != "hf.co/user/repo:Q4_K_M" {
		t.Fatalf("pull: %d %v", code, body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		req, _ := http.NewRequest("GET", ts.URL+"/api/v1/local-ai/pulls", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if strings.Contains(string(b), `"state":"done"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pull never finished: %s", b)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Names with a slash and a colon go in the path as they are.
	if code, _ := call(t, ts, "DELETE", "/api/v1/local-ai/pulls/hf.co/user/repo:Q4_K_M", ""); code != 200 {
		t.Fatalf("clear finished pull: %d", code)
	}
	if code, _ := call(t, ts, "DELETE", "/api/v1/local-ai/pulls/hf.co/user/repo:Q4_K_M", ""); code != 404 {
		t.Fatalf("clear again: %d", code)
	}
	if code, _ := call(t, ts, "DELETE", "/api/v1/local-ai/models/qwen3:14b", ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := call(t, ts, "DELETE", "/api/v1/local-ai/models/qwen3:14b", ""); code != 404 {
		t.Fatalf("delete again: %d", code)
	}

	log, err := st.Audit(context.Background(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := len(log) - 1; i >= 0; i-- {
		e := log[i]
		got = append(got, e.Action+"|"+e.Target+"|"+strings.SplitN(e.Outcome, ":", 2)[0])
	}
	want := []string{
		"set_local_ai||failed",
		"set_local_ai||ok",
		"pull_local_model|qwen3 14b|failed",
		"pull_local_model|hf.co/user/repo:Q4_K_M|ok",
		"cancel_local_model_pull|hf.co/user/repo:Q4_K_M|ok",
		"cancel_local_model_pull|hf.co/user/repo:Q4_K_M|failed (HTTP 404)",
		"remove_local_model|qwen3:14b|ok",
		"remove_local_model|qwen3:14b|failed (HTTP 404)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("audit:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Without Ollama the status still answers, saying so; a pull is refused.
func TestLocalAIWithoutOllama(t *testing.T) {
	ts, _ := localAIServer(t, true)
	gone := httptest.NewServer(http.NotFoundHandler())
	url := gone.URL
	gone.Close()
	call(t, ts, "PATCH", "/api/v1/local-ai/settings", `{"url":"`+url+`"}`)
	code, body := call(t, ts, "GET", "/api/v1/local-ai", "")
	if code != 200 || body["reachable"] != false || body["error"] == "" {
		t.Fatalf("status: %d %v", code, body)
	}
	if code, _ := call(t, ts, "POST", "/api/v1/local-ai/models", `{"name":"qwen3:8b"}`); code != 409 {
		t.Fatalf("pull without Ollama: %d", code)
	}
}

func TestLocalAIMissing(t *testing.T) {
	ts, _ := localAIServer(t, false)
	if code, _ := call(t, ts, "GET", "/api/v1/local-ai", ""); code != 409 {
		t.Fatalf("status: %d", code)
	}
}

func TestLocalAICatalogAndFit(t *testing.T) {
	ts, _ := localAIServer(t, true)
	call(t, ts, "PATCH", "/api/v1/local-ai/settings", `{"url":"`+fakeOllama(t).URL+`"}`)
	code, body := call(t, ts, "GET", "/api/v1/local-ai/catalog", "")
	models, _ := body["models"].([]any)
	if code != 200 || len(models) == 0 || body["machine"] != nil || body["context"] != float64(localai.DefaultContext) {
		t.Fatalf("catalog: %d %v", code, body)
	}
	first, _ := models[0].(map[string]any)
	if fit, _ := first["fit"].(map[string]any); fit["verdict"] != "unknown" {
		t.Fatalf("fit without hardware: %v", first)
	}
	code, body = call(t, ts, "POST", "/api/v1/local-ai/fit", `{"name":"qwen3:14b"}`)
	if code != 200 || body["source"] != "catalog" || body["name"] != "qwen3:14b" {
		t.Fatalf("fit: %d %v", code, body)
	}
	if code, _ := call(t, ts, "POST", "/api/v1/local-ai/fit", `{"name":"evil.example/a/b:1"}`); code != 400 {
		t.Fatalf("other registry: %d", code)
	}
}

func TestLocalSessionModels(t *testing.T) {
	ts, _ := localAIServer(t, true)
	call(t, ts, "PATCH", "/api/v1/local-ai/settings", `{"url":"`+fakeOllama(t).URL+`"}`)
	code, body := call(t, ts, "GET", "/api/v1/local-ai/session-models", "")
	models, _ := body["models"].([]any)
	if code != 200 || len(models) != 1 || body["enabled"] != false || body["context"] != float64(localai.SessionContext) {
		t.Fatalf("session models: %d %v", code, body)
	}
	// The fake cannot say what the model does: it counts as no tools.
	if m, _ := models[0].(map[string]any); m["name"] != "qwen3:14b" || m["tools"] != false {
		t.Fatalf("model: %v", m)
	}
	// A local session without the proxy is refused, and nothing is created.
	code, _ = call(t, ts, "POST", "/api/v1/sessions", `{"project":"x","cli":"local","model":"qwen3:14b"}`)
	if code != 409 {
		t.Fatalf("local session while off: %d", code)
	}
}

func TestLocalSessionModelsBlocked(t *testing.T) {
	ts, _ := localAIServer(t, true, func(m *session.Manager) {
		m.SetLocal(session.LocalConfig{URL: "http://10.0.2.2:7434/llm", Token: func(string) string { return "t" }, HostLoopback: true,
			Prepare: func(_ context.Context, model string) (string, error) { return model, nil }})
	})
	call(t, ts, "PATCH", "/api/v1/local-ai/settings", `{"url":"`+fakeOllama(t).URL+`"}`)
	code, body := call(t, ts, "GET", "/api/v1/local-ai/session-models", "")
	if code != 200 || body["enabled"] != false || body["blocked"] != "loopback" {
		t.Fatalf("session models: %d %v", code, body)
	}
}

func TestLocalOtherRuntime(t *testing.T) {
	ts, _ := localAIServer(t, true)
	lm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"qwen2.5-coder-14b"}]}`)
	}))
	defer lm.Close()
	if code, _ := call(t, ts, "PATCH", "/api/v1/local-ai/other", `{"url":"http://x/v1/models"}`); code != 400 {
		t.Fatalf("bad url: %d", code)
	}
	if code, body := call(t, ts, "PATCH", "/api/v1/local-ai/other", `{"url":"`+lm.URL+`/v1"}`); code != 200 || body["url"] != lm.URL {
		t.Fatalf("set: %d %v", code, body)
	}
	code, body := call(t, ts, "GET", "/api/v1/local-ai/other", "")
	if models, _ := body["models"].([]any); code != 200 || body["reachable"] != true || len(models) != 1 {
		t.Fatalf("other: %d %v", code, body)
	}
}
