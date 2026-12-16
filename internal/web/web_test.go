package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCSPFrames(t *testing.T) {
	h := HandlerFrames(func(r *http.Request) []string {
		if strings.HasPrefix(r.Host, "127.0.0.1") {
			return []string{"http://127.0.0.1:7440", "http://127.0.0.1:7441"}
		}
		return nil
	})
	csp := func(host string) string {
		r := httptest.NewRequest("GET", "http://"+host+"/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Header().Get("Content-Security-Policy")
	}
	got := csp("127.0.0.1:7433")
	for _, want := range []string{"frame-src http://127.0.0.1:7440 http://127.0.0.1:7441;", "frame-ancestors 'none'", "default-src 'self'"} {
		if !strings.Contains(got, want) {
			t.Errorf("CSP %q lacks %q", got, want)
		}
	}
	if got := csp("brine.example.com"); !strings.Contains(got, "frame-src 'none'") {
		t.Errorf("no preview here, yet %q", got)
	}
	if got := csp("127.0.0.1:7433"); strings.Contains(got, "frame-src 'self'") || strings.Contains(got, "frame-src *") {
		t.Errorf("frames too much: %q", got)
	}
}
