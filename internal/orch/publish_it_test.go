package orch

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/store"
)

// TestPublishIntegration pushes from a real container. Opt in with
// BRINE_IT_DIR (a folder the container runtime can mount) and the image in
// BRINE_IT_IMAGE (default brine-base:dev).
func TestPublishIntegration(t *testing.T) {
	root := os.Getenv("BRINE_IT_DIR")
	if root == "" {
		t.Skip("set BRINE_IT_DIR to run against a real container runtime")
	}
	image := os.Getenv("BRINE_IT_IMAGE")
	if image == "" {
		image = "brine-base:dev"
	}
	ctx := context.Background()
	be, _, err := env.Choose(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(root, "publish-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	git := func(d string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", d, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	remote := filepath.Join(dir, "remote.git")
	clone := filepath.Join(dir, "clone")
	os.MkdirAll(clone, 0o755)
	git(dir, "init", "-q", "--bare", remote)
	git(clone, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(clone, "a.txt"), []byte("one\n"), 0o644)
	git(clone, "add", ".")
	git(clone, "commit", "-q", "-m", "one")
	git(clone, "checkout", "-q", "-b", "brine/api-1")
	os.WriteFile(filepath.Join(clone, "a.txt"), []byte("two\n"), 0o644)
	git(clone, "commit", "-qam", "two")
	// a hook planted in the session must not run when publishing
	os.WriteFile(filepath.Join(clone, ".git", "hooks", "pre-push"), []byte("#!/bin/sh\ntouch /workspace/PWNED\nexit 1\n"), 0o755)

	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := store.Project{ID: "p-1", Name: "api", HostPath: clone}
	st.AddProject(ctx, p)
	pub := &Publisher{Backend: be, Image: image, Instance: "i-test", St: st, SafeDirs: []string{"/remote"},
		Remote: func(context.Context, store.Session) (string, *env.Mount, error) {
			return "file:///remote", &env.Mount{Source: remote, Target: "/remote"}, nil
		}}
	x := store.Session{ID: "s-000000000001", ProjectID: "p-1", Name: "api-1", Branch: "brine/api-1", ClonePath: clone}
	plan, err := pub.Plan(ctx, x, "")
	if err != nil || plan.To != "brine/api-1" || plan.ToDefault {
		t.Fatalf("plan %+v %v", plan, err)
	}
	out, err := pub.Push(ctx, x, plan)
	if err != nil {
		t.Fatalf("push: %v", err)
	}
	t.Log(out)
	if got := git(remote, "log", "--format=%s", "brine/api-1"); got != "two\none" {
		t.Fatalf("remote log %q", got)
	}
	if _, err := os.Stat(filepath.Join(clone, "PWNED")); err == nil {
		t.Fatal("the session's pre-push hook ran")
	}
	// nothing the default branch does not have: refused, no branch left behind
	git(clone, "push", "-q", "--no-verify", remote, "main")
	git(clone, "branch", "brine/empty", "main")
	empty := x
	empty.Branch = "brine/empty"
	if _, err := pub.Push(ctx, empty, PublishPlan{Repo: "file:///remote", To: "brine/empty", Default: "main", mount: plan.mount}); err == nil || !strings.Contains(err.Error(), "no commits that main") {
		t.Fatalf("empty push: %v", err)
	}
	if got := git(remote, "branch", "--list", "brine/empty"); got != "" {
		t.Fatalf("empty branch was pushed: %q", got)
	}
	// A secret the repository already has does not block new work; one in a
	// new commit does, also after a later commit removed it.
	// Put together here, so this file holds nothing a scan would stop.
	key := func(tail string) []byte { return []byte("aws_key = \"AK" + "IA" + tail + "\"\n") }
	fresh := func(name string) store.Session {
		git(clone, "checkout", "-q", "-B", name, "main")
		s := x
		s.Branch = name
		return s
	}
	commit := func(file string, b []byte) {
		os.WriteFile(filepath.Join(clone, file), b, 0o644)
		git(clone, "add", ".")
		git(clone, "commit", "-q", "-m", file)
	}
	old := fresh("brine/old")
	commit("old.txt", key("Q3W7ERTY"+"LKJH5GFD"))
	oldPlan := PublishPlan{Repo: "file:///remote", To: "brine/old", Default: "main", mount: plan.mount}
	if _, err := pub.Push(ctx, old, oldPlan); !errors.Is(err, ErrSecrets) {
		t.Fatalf("a secret in a new commit: %v", err)
	}
	git(clone, "push", "-q", "--no-verify", remote, "brine/old")
	commit("fine.txt", []byte("fine\n"))
	if out, err := pub.Push(ctx, old, oldPlan); err != nil || !strings.Contains(out, "1 new commits") {
		t.Fatalf("a secret already in the repository: %v %s", err, out)
	}
	commit("later.txt", key("ZX4CVBNM"+"P6OIUYTR"))
	commit("later.txt", []byte("gone\n"))
	if _, err := pub.Push(ctx, old, oldPlan); !errors.Is(err, ErrSecrets) || !strings.Contains(err.Error(), "later.txt") {
		t.Fatalf("a secret removed again: %v", err)
	}
	// The remote cannot be read: everything is scanned.
	if _, err := pub.Push(ctx, old, PublishPlan{Repo: "file:///nowhere", To: "brine/old", Default: "main", mount: plan.mount}); !errors.Is(err, ErrSecrets) || !strings.Contains(err.Error(), "old.txt") {
		t.Fatalf("unreadable remote: %v", err)
	}
	git(clone, "checkout", "-q", "-f", "brine/api-1")
	// with the default branch known, a branch with commits still goes
	plan.Default = "main"
	// diverged remote: refused, never forced
	git(clone, "reset", "-q", "--hard", "HEAD~1")
	os.WriteFile(filepath.Join(clone, "a.txt"), []byte("three\n"), 0o644)
	git(clone, "commit", "-qam", "three")
	if _, err := pub.Push(ctx, x, plan); err == nil || !strings.Contains(err.Error(), "never force-pushes") {
		t.Fatalf("diverged push: %v", err)
	}
	if got := git(remote, "log", "-1", "--format=%s", "brine/api-1"); got != "two" {
		t.Fatalf("remote changed: %q", got)
	}
}
