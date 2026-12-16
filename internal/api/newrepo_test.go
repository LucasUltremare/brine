package api

import (
	"context"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/execx"
	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// ghBackend stands for GitHub: the user octo, and a repository that clones.
type ghBackend struct {
	okBackend
	mounts    []env.Mount
	posted    []string
	cloneFail bool
}

func (b *ghBackend) Create(ctx context.Context, s env.Spec) error {
	b.mounts = s.Mounts
	return b.okBackend.Create(ctx, s)
}

func (b *ghBackend) Exec(_ context.Context, _ string, argv []string, _ env.ExecOpts) (execx.Result, error) {
	switch {
	case slices.Contains(argv, "POST"):
		b.posted = argv
		private := "false"
		if slices.Contains(argv, "private=true") {
			private = "true"
		}
		return execx.Result{Stdout: []byte(`{"full_name":"octo/new-app","private":` + private + `}`)}, nil
	case strings.Contains(strings.Join(argv, " "), "clone -q"):
		if b.cloneFail {
			return execx.Result{Code: 128, Stdout: []byte("fatal: no network")}, nil
		}
		for _, m := range b.mounts {
			if m.Target == env.Workdir {
				for _, a := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "README"}} {
					if out, err := exec.Command("git", append([]string{"-C", m.Source}, a...)...).CombinedOutput(); err != nil {
						return execx.Result{Code: 1, Stdout: out}, nil
					}
				}
			}
		}
		return execx.Result{}, nil
	}
	return execx.Result{Stdout: []byte("octo\n")}, nil
}

func TestCreateGitHubRepo(t *testing.T) {
	ctx := context.Background()
	start := func(t *testing.T) (*httptest.Server, *ghBackend, *store.Store) {
		dir := t.TempDir()
		st, err := store.Open(filepath.Join(dir, "brine.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		be := &ghBackend{okBackend: okBackend{names: map[string]string{}}}
		m := session.New(st, be, gitx.New(), session.Config{DataDir: dir, Image: "img", MaxActive: 1})
		gh := &orch.GitHubRepos{Backend: be, Image: "img", Instance: "i-test", Dir: filepath.Join(dir, "repos"),
			GitHub: func(context.Context, string, string) (string, error) { return "/gh", nil }}
		ts := httptest.NewServer((&Server{M: m, GitHub: gh}).Handler())
		t.Cleanup(ts.Close)
		return ts, be, st
	}

	ts, be, st := start(t)
	if code, b := call(t, ts, "GET", "/api/v1/github/owners", ""); code != 200 || len(b["owners"].([]any)) != 1 {
		t.Fatalf("owners: %d %v", code, b)
	}
	if code, b := call(t, ts, "POST", "/api/v1/github/repos", `{"name":"no good"}`); code != 400 || be.posted != nil {
		t.Fatalf("bad name: %d %v", code, b)
	}
	// Private unless told otherwise, and a project right away.
	code, b := call(t, ts, "POST", "/api/v1/github/repos", `{"name":"new-app"}`)
	if code != 201 || !slices.Contains(be.posted, "private=true") {
		t.Fatalf("create: %d %v %q", code, b, be.posted)
	}
	if repo := b["repo"].(map[string]any); repo["full_name"] != "octo/new-app" || repo["project"] != "new-app" {
		t.Fatalf("repo: %v", repo)
	}
	ps, err := st.Projects(ctx)
	if err != nil || len(ps) != 1 || ps[0].Name != "new-app" {
		t.Fatalf("projects: %+v %v", ps, err)
	}

	ts, be, _ = start(t)
	be.cloneFail = true
	code, b = call(t, ts, "POST", "/api/v1/github/repos", `{"name":"new-app","private":false}`)
	if msg, _ := b["error"].(string); code != 409 || !strings.Contains(msg, "octo/new-app was created on GitHub") || !strings.Contains(msg, "no network") {
		t.Fatalf("clone failed: %d %v", code, b)
	}
	if !slices.Contains(be.posted, "private=false") {
		t.Fatalf("public: %q", be.posted)
	}
}
