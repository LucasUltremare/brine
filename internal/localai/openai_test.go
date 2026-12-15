package localai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeOpenAIURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://127.0.0.1:1234":     "http://127.0.0.1:1234",
		" http://127.0.0.1:1234/ ":  "http://127.0.0.1:1234",
		"http://127.0.0.1:8080/v1/": "http://127.0.0.1:8080",
		"https://lm.example:443/v1": "https://lm.example:443",
	} {
		if got, err := NormalizeOpenAIURL(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"127.0.0.1:1234", "ftp://x", "http://u:p@x", "http://x/v1/models", "http://x?a=1", "http://"} {
		if _, err := NormalizeOpenAIURL(bad); !errors.Is(err, ErrInput) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestOtherRuntime(t *testing.T) {
	ctx := context.Background()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" {
			w.WriteHeader(404)
			return
		}
		fmt.Fprint(w, `{"object":"list","data":[{"id":"qwen2.5-coder-14b","owned_by":"organization_owner"},{"id":"a-model"},{"id":""}]}`)
	}))
	defer ts.Close()
	s := &Service{St: &memStore{m: map[string]string{}}}
	if st := s.OtherRuntime(ctx); st.URL != "" || st.Reachable || len(st.Models) != 0 {
		t.Fatalf("none set: %+v", st)
	}
	if _, err := s.SetOpenAIURL(ctx, ts.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	st := s.OtherRuntime(ctx)
	if !st.Reachable || st.URL != ts.URL || len(st.Models) != 2 || st.Models[0].ID != "a-model" {
		t.Fatalf("listed: %+v", st)
	}
	if _, err := s.SetOpenAIURL(ctx, ""); err != nil || s.OpenAIURL(ctx) != "" {
		t.Fatalf("cleared: %v", err)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	s.SetOpenAIURL(ctx, gone.URL)
	if st := s.OtherRuntime(ctx); st.Reachable || st.Error == "" {
		t.Fatalf("unreachable: %+v", st)
	}
}
