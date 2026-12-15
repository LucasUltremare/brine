package main

import (
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLocalEnv(t *testing.T) {
	in := []string{"PATH=/usr/bin", "ANTHROPIC_API_KEY=sk-fake", "CLAUDE_CODE_OAUTH_TOKEN=oauth", "ANTHROPIC_BASE_URL=https://api.anthropic.com", "HOME=/home/brine"}
	out, err := localEnv(in, "http://host.containers.internal:7434/llm/", "qwen3:14b", "test-token")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"ANTHROPIC_API_KEY=sk-fake", "CLAUDE_CODE_OAUTH_TOKEN=oauth", "ANTHROPIC_BASE_URL=https://api.anthropic.com"} {
		if slices.Contains(out, bad) {
			t.Fatalf("%s kept", bad)
		}
	}
	for _, want := range []string{"PATH=/usr/bin", "HOME=/home/brine",
		"ANTHROPIC_BASE_URL=http://host.containers.internal:7434/llm", "ANTHROPIC_AUTH_TOKEN=test-token",
		"ANTHROPIC_MODEL=qwen3:14b", "ANTHROPIC_DEFAULT_HAIKU_MODEL=qwen3:14b", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS=" + localMaxOutput} {
		if !slices.Contains(out, want) {
			t.Fatalf("missing %s in %v", want, out)
		}
	}
	for _, c := range []struct{ url, model, tok string }{
		{"", "m", "t"}, {"file:///etc", "m", "t"}, {"http://x/llm", "", "t"}, {"http://x/llm", "m\nX=1", "t"}, {"http://x/llm", "m", ""},
	} {
		if _, err := localEnv(nil, c.url, c.model, c.tok); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}

func TestDirectOllamaWarning(t *testing.T) {
	refuse := func(string, string, time.Duration) (net.Conn, error) { return nil, errors.New("refused") }
	if got := directOllama(refuse); got != "" {
		t.Fatalf("unreachable: %q", got)
	}
	open := func(_, addr string, _ time.Duration) (net.Conn, error) {
		if addr != "10.0.2.2:11434" {
			return nil, errors.New("refused")
		}
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}
	got := directOllama(open)
	if got != "10.0.2.2:11434" {
		t.Fatalf("reachable: %q", got)
	}
	if b := localBanner("qwen3:14b", got); !strings.Contains(b, "beta") || !strings.Contains(b, "Warning") || !strings.Contains(b, got) {
		t.Fatalf("banner: %s", b)
	}
	if b := localBanner("qwen3:14b", ""); strings.Contains(b, "Warning") {
		t.Fatalf("banner warns without reason: %s", b)
	}
}
