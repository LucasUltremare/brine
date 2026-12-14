package orch

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/execx"
	"github.com/LucasUltremare/brine/internal/store"
)

// prFake answers gh the way a test says; it records what it was asked.
type prFake struct {
	*fake
	res   execx.Result
	argv  []string
	stdin string
	spec  env.Spec
}

func (g *prFake) Exec(_ context.Context, name string, argv []string, o env.ExecOpts) (execx.Result, error) {
	g.argv = argv
	if o.Stdin != nil {
		b, _ := io.ReadAll(o.Stdin)
		g.stdin = string(b)
	}
	g.spec = g.fake.specs[name]
	return g.res, nil
}

func newPRPub(res execx.Result) (*Publisher, *prFake) {
	g := &prFake{fake: &fake{state: map[string]env.Container{}, specs: map[string]env.Spec{}}, res: res}
	return &Publisher{Backend: g, Image: "img", Instance: "i", GitHubDir: "/data/gh",
		SignedIn: func(context.Context) bool { return true }}, g
}

func TestParsePRURL(t *testing.T) {
	if u := ParsePRURL("Creating pull request\nhttps://github.com/o/r.x/pull/12\n"); u != "https://github.com/o/r.x/pull/12" {
		t.Fatalf("got %q", u)
	}
	if u := ParsePRURL("https://evil.example/o/r/pull/1 https://github.com/o/r/issues/3"); u != "" {
		t.Fatalf("accepted %q", u)
	}
}

func TestOpenPR(t *testing.T) {
	ctx := context.Background()
	x := store.Session{ID: "s-1", Name: "api-1", Branch: "brine/api-1"}
	plan := PublishPlan{Repo: "https://github.com/o/r.git", To: "brine/api-1", Default: "main"}

	p, g := newPRPub(execx.Result{Stdout: []byte("https://github.com/o/r/pull/9\n")})
	u, err := p.OpenPR(ctx, x, plan, PROptions{Title: "-x; rm -rf /", Body: "body $(x)\n", Draft: true})
	if err != nil || u != "https://github.com/o/r/pull/9" {
		t.Fatalf("open: %q %v", u, err)
	}
	if got := strings.Join(g.argv, "|"); got != "gh|pr|create|--repo|o/r|--head|brine/api-1|--title=-x; rm -rf /|--body-file|-|--base|main|--draft" {
		t.Fatalf("argv: %s", got)
	}
	if g.stdin != "body $(x)\n" {
		t.Fatalf("body: %q", g.stdin)
	}
	// Only the GitHub sign-in is mounted: never the session's clone.
	if len(g.spec.Mounts) != 1 || g.spec.Mounts[0].Source != "/data/gh" || g.spec.Mounts[0].ReadOnly {
		t.Fatalf("mounts: %+v", g.spec.Mounts)
	}
	if len(g.fake.state) != 0 {
		t.Fatal("container left behind")
	}

	// Already open: gh fails but says where.
	p, _ = newPRPub(execx.Result{Code: 1, Stderr: []byte("a pull request for branch \"b\" into branch \"main\" already exists:\nhttps://github.com/o/r/pull/3\n")})
	if u, err := p.OpenPR(ctx, x, plan, PROptions{Title: "t"}); err != nil || !strings.HasSuffix(u, "/pull/3") {
		t.Fatalf("existing: %q %v", u, err)
	}

	// gh not signed in: the reason comes through.
	p, _ = newPRPub(execx.Result{Code: 4, Stderr: []byte("To get started with GitHub CLI, please run:  gh auth login\n")})
	if _, err := p.OpenPR(ctx, x, plan, PROptions{Title: "t"}); err == nil || !strings.Contains(err.Error(), "not signed in") || !strings.Contains(err.Error(), "gh auth login") {
		t.Fatalf("signed out: %v", err)
	}

	// Nothing to merge: said in plain words.
	p, _ = newPRPub(execx.Result{Code: 1, Stderr: []byte("pull request create failed: GraphQL: No commits between main and b\n")})
	if _, err := p.OpenPR(ctx, x, plan, PROptions{Title: "t"}); err == nil || !strings.Contains(err.Error(), "has no commits that main") {
		t.Fatalf("failure: %v", err)
	}

	// Refusals before anything runs.
	p, g = newPRPub(execx.Result{})
	if _, err := p.OpenPR(ctx, x, PublishPlan{Repo: plan.Repo, To: "main", Default: "main", ToDefault: true}, PROptions{Title: "t"}); err == nil {
		t.Fatal("pull request from the default branch")
	}
	if _, err := p.OpenPR(ctx, x, plan, PROptions{Title: "a\nb"}); err == nil {
		t.Fatal("multi-line title accepted")
	}
	p.SignedIn = func(context.Context) bool { return false }
	if _, err := p.OpenPR(ctx, x, plan, PROptions{Title: "t"}); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("no sign-in: %v", err)
	}
	if g.argv != nil {
		t.Fatal("gh ran")
	}
}
