package orch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/execx"
)

func TestValidRepo(t *testing.T) {
	for _, ok := range []string{"octo/hello", "Octo-Org/my.repo_2", "a/b"} {
		if !ValidRepo(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "octo", "octo/", "/repo", "octo/repo/x", "../x", "octo/..", "o c/x", "octo/r;rm", "octo/$(x)"} {
		if ValidRepo(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestProjectNames(t *testing.T) {
	got := ProjectNames("Octo-Org/My.Cool_Repo")
	if got[0] != "my-cool-repo" || got[1] != "octo-org-my-cool-repo" {
		t.Errorf("got %q", got)
	}
	if n := ProjectNames("o/" + strings.Repeat("x", 80))[0]; len(n) != 40 {
		t.Errorf("not capped at 40: %q", n)
	}
	if n := ProjectNames("o/___")[0]; n != "repo" {
		t.Errorf("empty slug: %q", n)
	}
}

func TestParseRepos(t *testing.T) {
	out := `{"full_name":"octo/a","description":"A","private":true,"default_branch":"main","pushed_at":"2026-12-01T00:00:00Z"}

{"full_name":"octo/b","private":false,"fork":true}
{"full_name":"bad name/x"}
`
	rs, err := parseRepos([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 || rs[0].FullName != "octo/a" || !rs[0].Private || rs[0].DefaultBranch != "main" || !rs[1].Fork {
		t.Fatalf("got %+v", rs)
	}
	if _, err := parseRepos([]byte("not json\n")); err == nil {
		t.Error("garbage accepted")
	}
}

// ghFake answers gh and git like the real container would.
type ghFake struct {
	*fake
	listOut  string
	cloneErr bool
	removed  []string
	// answer, when set, answers first; false leaves it to the rest.
	answer func(argv []string) (execx.Result, bool)
}

func (f *ghFake) Exec(ctx context.Context, name string, argv []string, o env.ExecOpts) (execx.Result, error) {
	_, _ = f.fake.Exec(ctx, name, argv, o)
	if f.answer != nil {
		if r, ok := f.answer(argv); ok {
			return r, nil
		}
	}
	if argv[0] == "gh" {
		return execx.Result{Stdout: []byte(f.listOut)}, nil
	}
	if f.cloneErr {
		return execx.Result{Code: 128, Stdout: []byte("fatal: repository not found")}, nil
	}
	// The clone lands in the folder mounted at /workspace.
	for _, m := range f.specs[name].Mounts {
		if m.Target == env.Workdir {
			_ = os.MkdirAll(filepath.Join(m.Source, ".git"), 0o700)
		}
	}
	return execx.Result{}, nil
}

func (f *ghFake) Remove(ctx context.Context, name string) error {
	f.removed = append(f.removed, name)
	return f.fake.Remove(ctx, name)
}

// signIns stands for accounts.Manager.GitHubDir: "/gh/<project><account>".
func signIns(on func() bool) GitHubDir {
	return func(_ context.Context, project, account string) (string, error) {
		if !on() {
			return "", ErrNotSignedIn
		}
		return "/gh/" + project + account, nil
	}
}

func newGitHubRepos(t *testing.T, signedIn bool) (*GitHubRepos, *ghFake) {
	be := &ghFake{fake: &fake{state: map[string]env.Container{}, specs: map[string]env.Spec{}}}
	g := &GitHubRepos{Backend: be, Image: "brine-base:dev", Instance: "i-test",
		GitHub: signIns(func() bool { return signedIn }), Dir: t.TempDir()}
	return g, be
}

func TestGitHubReposList(t *testing.T) {
	ctx := context.Background()
	g, _ := newGitHubRepos(t, false)
	if _, err := g.List(ctx, "", false); !errors.Is(err, ErrNotSignedIn) {
		t.Fatalf("signed out: %v", err)
	}

	g, be := newGitHubRepos(t, true)
	be.listOut = `{"full_name":"octo/a"}` + "\n" + `{"full_name":"octo/b","private":true}` + "\n"
	rs, err := g.List(ctx, "", false)
	if err != nil || len(rs) != 2 || rs[1].FullName != "octo/b" {
		t.Fatalf("list: %v %+v", err, rs)
	}
	if len(be.execs) != 1 || be.execs[0][1] != "gh" {
		t.Fatalf("execs: %v", be.execs)
	}
	// The sign-in folder is mounted, never read by Brine, and the container goes.
	spec := be.specs[be.execs[0][0]]
	mounted := false
	for _, m := range spec.Mounts {
		mounted = mounted || (m.Source == "/gh/" && m.Target == "/home/brine/.config/gh")
	}
	if !mounted || !spec.HomeTmpfs || len(be.removed) != 1 || be.removed[0] != spec.Name {
		t.Errorf("spec %+v, removed %v", spec, be.removed)
	}

	if _, err := g.List(ctx, "", false); err != nil || len(be.execs) != 1 {
		t.Errorf("not cached: %v, %d execs", err, len(be.execs))
	}
	if _, err := g.List(ctx, "", true); err != nil || len(be.execs) != 2 {
		t.Errorf("refresh: %v, %d execs", err, len(be.execs))
	}

	// Another account: its own sign-in and its own cache.
	be.listOut = `{"full_name":"work/c"}` + "\n"
	if rs, err := g.List(ctx, "github-0a1b2c3d", false); err != nil || len(rs) != 1 || len(be.execs) != 3 {
		t.Fatalf("other account: %v %+v", err, rs)
	}
	if m := be.specs[be.execs[2][0]].Mounts; len(m) != 1 || m[0].Source != "/gh/github-0a1b2c3d" {
		t.Fatalf("other account's mounts: %+v", m)
	}
	if rs, _ := g.List(ctx, "", false); len(rs) != 2 {
		t.Fatalf("the default account's list: %+v", rs)
	}
	be.listOut = "octocat\n"
	if l, err := g.Login(ctx, "github-0a1b2c3d"); err != nil || l != "octocat" {
		t.Fatalf("login: %q %v", l, err)
	}
}

func TestGitHubReposClone(t *testing.T) {
	ctx := context.Background()
	g, be := newGitHubRepos(t, true)
	if _, err := g.Clone(ctx, "", "octo/../x"); err == nil {
		t.Fatal("bad name accepted")
	}

	p, err := g.Clone(ctx, "", "Octo/Hello")
	if err != nil || p != filepath.Join(g.Dir, "octo", "hello") {
		t.Fatalf("clone: %q %v", p, err)
	}
	if last := be.execs[len(be.execs)-1]; last[len(last)-1] != "Octo/Hello" {
		t.Errorf("clone argv: %v", last)
	}
	n := len(be.execs)
	if p2, err := g.Clone(ctx, "", "octo/hello"); err != nil || p2 != p || len(be.execs) != n {
		t.Errorf("existing clone not reused: %q %v %d", p2, err, len(be.execs))
	}

	be.cloneErr = true
	if _, err := g.Clone(ctx, "", "octo/missing"); err == nil || !strings.Contains(err.Error(), "repository not found") {
		t.Fatalf("failed clone: %v", err)
	}
	if _, err := os.Stat(g.Path("octo/missing")); !os.IsNotExist(err) {
		t.Errorf("failed clone left its folder: %v", err)
	}

	g, _ = newGitHubRepos(t, false)
	if _, err := g.Clone(ctx, "", "octo/hello"); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("signed out: %v", err)
	}
}
