package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// upstream is a repository cloned from a remote that others push to.
func upstream(t *testing.T) (folder string, push func(string) string) {
	t.Helper()
	root := t.TempDir()
	remote, folder := filepath.Join(root, "remote.git"), filepath.Join(root, "folder")
	other := repo(t)
	run(t, root, "init", "-q", "--bare", "-b", "main", remote)
	run(t, other, "remote", "add", "origin", remote)
	run(t, other, "push", "-q", "origin", "main")
	run(t, root, "clone", "-q", remote, folder)
	run(t, folder, "config", "user.name", "Test User")
	run(t, folder, "config", "user.email", "test@example.invalid")
	return folder, func(msg string) string {
		t.Helper()
		run(t, other, "commit", "-q", "--allow-empty", "-m", msg)
		run(t, other, "push", "-q", "origin", "HEAD")
		return rev(t, other, "HEAD")
	}
}

func rev(t *testing.T, dir, ref string) string {
	t.Helper()
	return strings.TrimSpace(run(t, dir, "rev-parse", ref))
}

func TestFetchOriginMovesOnlyTracking(t *testing.T) {
	ctx := context.Background()
	g := New()
	folder, push := upstream(t)
	run(t, folder, "branch", "topic")
	// A mirror-like refspec would move the user's own branches.
	run(t, folder, "config", "remote.origin.fetch", "+refs/heads/*:refs/heads/*")
	hook := filepath.Join(folder, ".git", "hooks", "reference-transaction")
	_ = os.MkdirAll(filepath.Dir(hook), 0o755)
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch \"$(git rev-parse --git-dir)/HOOKED\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := rev(t, folder, "HEAD")
	_ = os.Remove(filepath.Join(folder, ".git", "HOOKED"))
	head := push("two")
	if err := g.FetchOrigin(ctx, folder); err != nil {
		t.Fatal(err)
	}
	if got := rev(t, folder, "refs/remotes/origin/main"); got != head {
		t.Fatalf("origin/main = %s, want %s", got, head)
	}
	if rev(t, folder, "main") != old || rev(t, folder, "topic") != old {
		t.Fatal("a branch of the user's moved")
	}
	for _, f := range []string{"HOOKED", "FETCH_HEAD"} {
		if _, err := os.Stat(filepath.Join(folder, ".git", f)); err == nil {
			t.Errorf("%s was made in the user's repository", f)
		}
	}
	run(t, folder, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	if err := g.FetchOrigin(ctx, folder); err == nil || !strings.HasPrefix(err.Error(), "git fetch:") {
		t.Fatalf("a missing remote: %v", err)
	}
}

func TestStartOf(t *testing.T) {
	ctx := context.Background()
	g := New()
	folder, push := upstream(t)
	at := func(what string, want Start) {
		t.Helper()
		if got := g.StartOf(ctx, folder); got != want {
			t.Errorf("%s: %+v, want %+v", what, got, want)
		}
	}
	at("up to date", Start{})
	head := push("two")
	if err := g.FetchOrigin(ctx, folder); err != nil {
		t.Fatal(err)
	}
	behind := Start{Fetch: "refs/remotes/origin/main", Commit: head}
	at("behind", behind)
	run(t, folder, "remote", "set-head", "origin", "--delete")
	at("behind, no origin/HEAD", behind)

	run(t, folder, "checkout", "-q", "-b", "topic")
	at("another branch", Start{})
	run(t, folder, "checkout", "-q", "--detach")
	at("detached", Start{})
	run(t, folder, "checkout", "-q", "main")
	run(t, folder, "commit", "-q", "--allow-empty", "-m", "mine")
	at("diverged", Start{})
	run(t, folder, "merge", "-q", "origin/main")
	at("ahead", Start{})
	if got := g.StartOf(ctx, repo(t)); got != (Start{}) {
		t.Errorf("no origin: %+v", got)
	}
}

func TestStartFromUpstream(t *testing.T) {
	ctx := context.Background()
	g := New()
	folder, push := upstream(t)
	old := rev(t, folder, "HEAD")
	head := push("two")
	if err := g.FetchOrigin(ctx, folder); err != nil {
		t.Fatal(err)
	}
	start := g.StartOf(ctx, folder)

	fresh := filepath.Join(t.TempDir(), "fresh")
	if err := g.Clone(ctx, CloneOpts{Source: folder, Dest: fresh, Branch: "brine/a", Ref: start.Commit, Fetch: start.Fetch}); err != nil {
		t.Fatal(err)
	}
	spare := filepath.Join(t.TempDir(), "spare")
	if err := g.PrepareSpare(ctx, folder, spare, start); err != nil {
		t.Fatal(err)
	}
	if err := g.AdoptSpare(ctx, spare, "brine/a"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{fresh, spare} {
		if rev(t, d, "HEAD") != head || run(t, d, "branch", "--show-current") != "brine/a\n" {
			t.Errorf("%s is not at the remote's commit", d)
		}
		// What others pushed is not the session's own change.
		if base := strings.TrimSpace(run(t, d, "merge-base", "HEAD", "host/HEAD")); base != head {
			t.Errorf("changes are counted from %s, want %s", base, head)
		}
		if s := run(t, d, "status", "--porcelain"); s != "" {
			t.Errorf("not clean: %q", s)
		}
	}
	if rev(t, folder, "HEAD") != old {
		t.Fatal("the folder moved")
	}

	for _, bad := range []Start{{Fetch: "refs/heads/main", Commit: head}, {Fetch: start.Fetch, Commit: "main"}, {Fetch: "--upload-pack=x", Commit: head}} {
		if err := g.PrepareSpare(ctx, folder, filepath.Join(t.TempDir(), "x"), bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestBundle(t *testing.T) {
	ctx := context.Background()
	g := New()
	folder, push := upstream(t)
	clone := filepath.Join(t.TempDir(), "ws")
	if err := g.Clone(ctx, CloneOpts{Source: folder, Dest: clone, Branch: "brine/a"}); err != nil {
		t.Fatal(err)
	}
	have := rev(t, clone, "HEAD")
	head := push("two")
	if err := g.FetchOrigin(ctx, folder); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "b.bundle")
	// Commits the folder does not know, and what is not a commit, are skipped.
	if err := g.Bundle(ctx, folder, "refs/remotes/origin/main", out, []string{strings.Repeat("0", 40), "--all", have}); err != nil {
		t.Fatal(err)
	}
	run(t, clone, "fetch", "-q", out, "refs/remotes/origin/main:refs/remotes/host/new")
	if got := rev(t, clone, "refs/remotes/host/new"); got != head {
		t.Fatalf("got %s, want %s", got, head)
	}
	if n := strings.TrimSpace(run(t, clone, "bundle", "list-heads", out)); n != head+" refs/remotes/origin/main" {
		t.Fatalf("heads: %q", n)
	}
	if err := g.Bundle(ctx, folder, "refs/heads/main", out, nil); err == nil {
		t.Fatal("a branch of the user's was bundled")
	}
}
