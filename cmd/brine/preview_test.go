package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/preview"
)

func TestPreviewFrames(t *testing.T) {
	p := &previewSetup{}
	if p.frames(httptest.NewRequest("GET", "http://127.0.0.1:7433/", nil)) != nil || p.handler() != nil || p.ports() != nil {
		t.Fatal("preview off, yet something is served")
	}
	p.svc = preview.New(preview.Config{Ports: []int{7440, 7441}})
	defer p.close()
	for host, want := range map[string]string{
		"127.0.0.1:7433":      "http://127.0.0.1:7440 http://127.0.0.1:7441",
		"localhost:7433":      "http://localhost:7440 http://localhost:7441",
		"[::1]:7433":          "http://[::1]:7440 http://[::1]:7441",
		"192.168.1.20:7433":   "", // no network manager: not a preview host
		"brine.example.com":   "",
		"evil.example.com:80": "",
	} {
		r := httptest.NewRequest("GET", "http://"+host+"/", nil)
		r.Host = host
		if got := strings.Join(p.frames(r), " "); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
	if _, err := startPreview("80", "127.0.0.1", nil, nil, nil, nil, nil); err == nil {
		t.Error("a privileged first port was accepted")
	}
	if p, err := startPreview("off", "127.0.0.1", nil, nil, nil, nil, nil); err != nil || p.svc != nil {
		t.Error("off is not off")
	}
}
