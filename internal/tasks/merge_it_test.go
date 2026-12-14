package tasks

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// TestMergeIntegration merges two sessions and a remote branch in real
// containers, then pushes to main with a tag. Opt in as for
// orch.TestPublishIntegration (BRINE_IT_DIR, BRINE_IT_IMAGE).
func TestMergeIntegration(t *testing.T) {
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
	dir, err := os.MkdirTemp(root, "merge-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	git := func(d string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", d, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	remote, proj, other := filepath.Join(dir, "remote.git"), filepath.Join(dir, "proj"), filepath.Join(dir, "other")
	git(dir, "init", "-q", "--bare", "-b", "main", remote)
	git(dir, "init", "-q", "-b", "main", proj)
	git(proj, "config", "user.name", "t")
	git(proj, "config", "user.email", "t@t")
	git(proj, "commit", "-q", "--allow-empty", "-m", "init")
	git(proj, "tag", "v0.1.11")
	git(proj, "remote", "add", "origin", remote)
	git(proj, "push", "-q", "origin", "main", "v0.1.11")
	git(proj, "fetch", "-q", "origin")
	git(proj, "remote", "set-head", "origin", "main")
	// GitHub moved on since: a commit on main, and a branch nobody has here.
	git(dir, "clone", "-q", remote, other)
	git(other, "commit", "-q", "--allow-empty", "-m", "newer main")
	git(other, "push", "-q", "origin", "main")
	git(other, "checkout", "-q", "-b", "docs", "HEAD~1")
	git(other, "commit", "-q", "--allow-empty", "-m", "docs work")
	git(other, "push", "-q", "origin", "docs")

	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(data, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() }) // after the sessions are deleted
	m := session.New(st, be, gitx.New(), session.Config{DataDir: data, Image: image})
	if _, err := m.AddProject(ctx, proj, "demo"); err != nil {
		t.Fatal(err)
	}
	create := func(name string) store.Session {
		t.Helper()
		x, _, err := m.Create(ctx, session.CreateRequest{Project: "demo", CLI: "shell", Name: name})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = m.Delete(context.Background(), x.ID, session.DeletePurge) })
		return x
	}
	sh := func(x store.Session, script string) string {
		t.Helper()
		r, err := be.Exec(ctx, x.ContainerName, []string{"sh", "-c", "cd /workspace && " + script}, env.ExecOpts{Timeout: time.Minute})
		if err != nil || r.Code != 0 {
			t.Fatalf("%s: %v %s%s", script, err, r.Stdout, r.Stderr)
		}
		return strings.TrimSpace(string(r.Stdout))
	}
	pub := &orch.Publisher{Backend: be, Image: image, Instance: "i-test", St: st, SafeDirs: []string{"/remote"},
		Remote: func(context.Context, store.Session) (string, *env.Mount, error) {
			return "file:///remote", &env.Mount{Source: remote, Target: "/remote"}, nil
		}}
	im := OrchImporter{P: pub, M: m}

	a, b := create("one"), create("two")
	sh(a, "echo a > a.txt && git add . && git commit -qm 'work a'")
	sh(b, "echo b > b.txt")
	p, _ := st.Project(ctx, "demo")
	branches := []string{"one", "brine/two", "docs"}
	if err := im.Check(ctx, p.ID, branches); err == nil || !strings.Contains(err.Error(), "two has uncommitted work") {
		t.Fatalf("uncommitted work: %v", err)
	}
	sh(b, "git add . && git commit -qm 'work b'")
	if err := im.Check(ctx, p.ID, branches); err != nil {
		t.Fatal(err)
	}
	// A stopped session's branch is still there to merge.
	if _, err := m.Do(ctx, a.ID, session.Stop); err != nil {
		t.Fatal(err)
	}

	x := create("merge")
	if _, err := im.Import(ctx, x, []string{"nope"}, true); err == nil || !strings.Contains(err.Error(), "could not read nope") {
		t.Fatalf("missing branch: %v", err)
	}
	got, err := im.Import(ctx, x, branches, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Default != "main" || len(got.Tags) != 1 || got.Tags[0] != "v0.1.11" {
		t.Fatalf("imported %+v", got)
	}
	if s := sh(x, "git log -1 --format=%s"); s != "newer main" {
		t.Fatalf("starts at %q", s)
	}
	sh(x, "for b in one two docs; do git merge -q --no-edit from/$b; done")
	d, err := m.Diff(ctx, x.ID)
	if err != nil || len(d.Files) != 2 {
		t.Fatalf("diff %+v %v", d, err)
	}
	tag, err := orch.NextRelease("minor", got.Tags)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (OrchPublisher{P: pub}).Publish(ctx, x, PublishOptions{Direct: true, Tag: "v0.1.11"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("a taken tag: %v", err)
	}
	if s := git(remote, "log", "-1", "--format=%s", "main"); s != "newer main" {
		t.Fatalf("main moved although the tag was refused: %q", s)
	}
	if _, err := (OrchPublisher{P: pub}).Publish(ctx, x, PublishOptions{Direct: true, Tag: tag}); err != nil {
		t.Fatal(err)
	}
	log := git(remote, "log", "--format=%s", "main")
	for _, want := range []string{"work a", "work b", "docs work", "newer main"} {
		if !strings.Contains(log, want) {
			t.Errorf("main lacks %q:\n%s", want, log)
		}
	}
	if git(remote, "rev-parse", "v0.2.0") != git(remote, "rev-parse", "main") {
		t.Error("v0.2.0 is not main")
	}
}
