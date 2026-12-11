package main

import (
	"os"
	"path/filepath"
	"testing"
)

// With an API key, Codex reads a home in /tmp: the user's mounted
// instructions are linked into it, empty placeholders are not.
func TestLinkCodexSetup(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "AGENTS.md"), []byte("be brief"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Mkdir(filepath.Join(src, "prompts"), 0o700)
	linkCodexSetupFrom(src, dst)
	if b, err := os.ReadFile(filepath.Join(dst, "AGENTS.md")); err != nil || string(b) != "be brief" {
		t.Fatalf("AGENTS.md: %q %v", b, err)
	}
	if fi, err := os.Stat(filepath.Join(dst, "prompts")); err != nil || !fi.IsDir() {
		t.Fatalf("prompts: %v", err)
	}

	empty, dst2 := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(empty, "AGENTS.md"), nil, 0o600)
	linkCodexSetupFrom(empty, dst2)
	if ents, _ := os.ReadDir(dst2); len(ents) != 0 {
		t.Fatalf("linked a placeholder: %v", ents)
	}
}
