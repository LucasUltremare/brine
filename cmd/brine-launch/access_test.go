package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestTrustAndFullAccess(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	a := fullAccess("claude", trustWorkspace("claude", []string{"claude"}))
	if !slices.Equal(a, []string{"claude", "--dangerously-skip-permissions"}) {
		t.Fatalf("claude argv: %v", a)
	}
	b, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Bypass   bool `json:"bypassPermissionsModeAccepted"`
		Projects map[string]struct {
			Trusted bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil || !cfg.Bypass || !cfg.Projects[workdir].Trusted {
		t.Fatalf(".claude.json = %s (%v)", b, err)
	}

	if a := fullAccess("codex", trustWorkspace("codex", []string{"codex"})); !slices.Contains(a, "--dangerously-bypass-approvals-and-sandbox") || !slices.Contains(a, `projects={"/workspace"={trust_level="trusted"}}`) {
		t.Fatalf("codex argv: %v", a)
	}
	if a := fullAccess("gemini", trustWorkspace("gemini", []string{"gemini"})); !slices.Equal(a, []string{"gemini", "--yolo"}) {
		t.Fatalf("gemini argv: %v", a)
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "trustedFolders.json")); err != nil {
		t.Fatalf("gemini trust: %v", err)
	}
	// Without full access only the trust is added.
	if a := trustWorkspace("claude", []string{"claude"}); !slices.Equal(a, []string{"claude"}) {
		t.Fatalf("trust only: %v", a)
	}
	if a := fullAccess("shell", []string{"bash", "-l"}); len(a) != 2 {
		t.Fatalf("shell changed: %v", a)
	}
}
