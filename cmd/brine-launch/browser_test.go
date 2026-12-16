package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readJSON(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return m
}

func TestAddBrowserMCP(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// The user's own servers and settings stay; a "browser" of their own wins.
	claude := filepath.Join(home, ".claude.json")
	if err := os.WriteFile(claude, []byte(`{"theme":"dark","mcpServers":{"mine":{"command":"x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	agy := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(agy), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agy, []byte(`{"mcpServers":{"browser":{"command":"my-browser"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	addBrowserMCP()
	addBrowserMCP() // idempotent

	c := readJSON(t, claude)
	servers := c["mcpServers"].(map[string]any)
	if c["theme"] != "dark" || servers["mine"] == nil {
		t.Fatalf("user config lost: %v", c)
	}
	if b := servers["browser"].(map[string]any); b["command"] != browserCommand || b["type"] != "stdio" {
		t.Fatalf("claude browser: %v", b)
	}
	a := readJSON(t, agy)
	if b := a["mcpServers"].(map[string]any)["browser"].(map[string]any); b["command"] != "my-browser" {
		t.Fatalf("user's own browser server replaced: %v", b)
	}
}

func TestAddBrowserMCPFreshHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	addBrowserMCP()
	a := readJSON(t, filepath.Join(home, ".gemini", "config", "mcp_config.json"))
	if b := a["mcpServers"].(map[string]any)["browser"].(map[string]any); b["command"] != browserCommand {
		t.Fatalf("antigravity browser: %v", a)
	}
}

func TestMergeJSONKeepsUnparsableFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	p := filepath.Join(home, "c.json")
	orig := "{\n  // the user's comment\n  \"mcpServers\": {}\n}\n"
	if err := os.WriteFile(p, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mergeJSON("c.json", func(m map[string]any) { m["x"] = 1 }); err == nil {
		t.Fatal("no error for a file that is not JSON")
	}
	if b, _ := os.ReadFile(p); string(b) != orig {
		t.Fatalf("file replaced: %s", b)
	}
	// An empty file is treated as missing.
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mergeJSON("c.json", func(m map[string]any) { m["x"] = 1 }); err != nil {
		t.Fatal(err)
	}
}

func TestChatHasNoBrowser(t *testing.T) {
	a, _ := chatArgv("codex", "0b6a5f8e-1c2d-4e3f-8a9b-0c1d2e3f4a5b", "", "")
	if s := strings.Join(a, " "); !strings.Contains(s, "mcp_servers.browser.enabled=false") {
		t.Fatalf("codex chat keeps the browser: %s", s)
	}
}

// The browser named in the image's config files is the one brine-launch adds.
func TestImageConfigNamesBrowser(t *testing.T) {
	for _, f := range []string{"../../image/etc/codex-config.toml", "../../image/etc/gemini-settings.json"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), browserCommand) {
			t.Fatalf("%s does not register %s", f, browserCommand)
		}
	}
	if _, err := os.Stat("../../image/" + browserCommand); err != nil {
		t.Fatal(err)
	}
}
