package main

import (
	"strings"
	"testing"
)

func TestReadSecrets(t *testing.T) {
	got, err := readSecrets(strings.NewReader("CLAUDE_CODE_OAUTH_TOKEN=abc=def\n\nOPENAI_API_KEY=x\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got["CLAUDE_CODE_OAUTH_TOKEN"] != "abc=def" || got["OPENAI_API_KEY"] != "x" {
		t.Fatalf("got %v", got)
	}
	for _, bad := range []string{"PATH=/tmp\n", "LD_PRELOAD=/x.so\n", "garbage\n", "lower=x\n"} {
		if _, err := readSecrets(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	// errors must never echo a value
	_, err = readSecrets(strings.NewReader("NOT_ALLOWED=supersecretvalue\n"))
	if err == nil || strings.Contains(err.Error(), "supersecretvalue") {
		t.Fatalf("error leaks value: %v", err)
	}
}

func TestCLIsMatchDaemon(t *testing.T) {
	for _, k := range []string{"claude", "codex", "gemini", "shell"} {
		if _, ok := clis[k]; !ok {
			t.Errorf("missing cli %s", k)
		}
	}
}
