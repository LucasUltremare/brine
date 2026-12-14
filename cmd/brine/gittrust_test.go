package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// As root, a local clone of a repository owned by uid 1000 works once
// trustAllRepos has run. Other users only check the file it writes.
func TestTrustAllRepos(t *testing.T) {
	data := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := trustAllRepos(data); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(data, "gitconfig"))
	if !strings.Contains(string(b), "directory = *") || !strings.Contains(string(b), filepath.Join(home, ".gitconfig")) {
		t.Fatalf("gitconfig: %s", b)
	}
	if os.Getenv("GIT_CONFIG_GLOBAL") != filepath.Join(data, "gitconfig") {
		t.Fatal("GIT_CONFIG_GLOBAL not set")
	}
	// A restart after an in-place update inherits GIT_CONFIG_GLOBAL from the
	// old process: the file must not include itself.
	if err := trustAllRepos(data); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(data, "gitconfig"))
	if strings.Contains(string(b), filepath.Join(data, "gitconfig")) || !strings.Contains(string(b), filepath.Join(home, ".gitconfig")) {
		t.Fatalf("gitconfig after restart: %s", b)
	}
	if out, err := exec.Command("git", "config", "--global", "--list").CombinedOutput(); err != nil {
		t.Fatalf("git reads it: %v: %s", err, out)
	}
	if os.Geteuid() != 0 {
		return
	}
	src := filepath.Join(t.TempDir(), "src")
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q", src)
	run("-C", src, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init")
	if err := exec.Command("chown", "-R", "1000:1000", src).Run(); err != nil {
		t.Fatal(err)
	}
	run("clone", "-q", "--local", "--no-hardlinks", src, filepath.Join(t.TempDir(), "dst"))
}
