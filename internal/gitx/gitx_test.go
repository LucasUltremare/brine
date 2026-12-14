package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	run(t, dir, "config", "user.name", "Test User")
	run(t, dir, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "init")
	return dir
}

func TestCloneIsIndependent(t *testing.T) {
	src := repo(t)
	dst := filepath.Join(t.TempDir(), "ws")
	g := New()
	ctx := context.Background()
	if err := g.Clone(ctx, CloneOpts{Source: src, Dest: dst, Branch: "brine/alpha"}); err != nil {
		t.Fatal(err)
	}
	if b := run(t, dst, "branch", "--show-current"); b != "brine/alpha\n" {
		t.Fatalf("branch = %q", b)
	}
	if n := run(t, dst, "config", "user.name"); n != "Test User\n" {
		t.Fatalf("identity not copied: %q", n)
	}
	if r := run(t, dst, "remote"); r != "host\n" {
		t.Fatalf("remote = %q", r)
	}

	// A hook planted in the clone must not exist in the host repo.
	hook := filepath.Join(dst, ".git", "hooks", "post-checkout")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho pwned\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(src, ".git", "hooks", "post-checkout")); err == nil {
		t.Fatal("hook leaked into host repo")
	}

	// No object file may share an inode with the host repo (no hardlinks).
	srcIno := map[uint64]bool{}
	filepath.Walk(filepath.Join(src, ".git", "objects"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			srcIno[inode(fi)] = true
		}
		return nil
	})
	filepath.Walk(filepath.Join(dst, ".git", "objects"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && srcIno[inode(fi)] {
			t.Errorf("object shares inode with host repo: %s", p)
		}
		return nil
	})
}

func TestCloneRejects(t *testing.T) {
	src := repo(t)
	g := New()
	ctx := context.Background()
	for _, b := range []string{"main", "brine/", "brine/../x", "brine/A B", "-x"} {
		if err := g.Clone(ctx, CloneOpts{Source: src, Dest: filepath.Join(t.TempDir(), "d"), Branch: b}); err == nil {
			t.Errorf("branch %q accepted", b)
		}
	}
	if err := g.Clone(ctx, CloneOpts{Source: src, Dest: t.TempDir(), Branch: "brine/x"}); err == nil {
		t.Error("existing destination accepted")
	}
	if _, err := g.TopLevel(ctx, t.TempDir()); err == nil {
		t.Error("non-repo accepted")
	}
}

func TestErrLine(t *testing.T) {
	in := "Cloning into 'a'...\nfatal: detected dubious ownership in repository at '/x/.git'\nTo add an exception...\n\nPlease make sure you have the correct access rights\nand the repository exists.\n"
	if got := errLine([]byte(in)); got != "fatal: detected dubious ownership in repository at '/x/.git'" {
		t.Fatalf("got %q", got)
	}
	if got := errLine([]byte("just this\n")); got != "just this" {
		t.Fatalf("got %q", got)
	}
}
