package orch

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/execx"
)

func TestNewRepoCheck(t *testing.T) {
	for _, ok := range []NewRepo{
		{Name: "my-app"}, {Name: ".github", Owner: "saltbe-dev"}, {Name: "a_b.c", Description: "Olá, \"mundo\" @file $(x)"},
		{Name: "x", Description: strings.Repeat("é", 350)},
	} {
		if err := ok.Check(); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	for _, bad := range []NewRepo{
		{}, {Name: "."}, {Name: ".."}, {Name: "a/b"}, {Name: "my app"}, {Name: "x.git"}, {Name: "x.WIKI"}, {Name: strings.Repeat("x", 101)},
		{Name: "x", Owner: "../user"}, {Name: "x", Owner: "a/b"}, {Name: "x", Owner: "-x"},
		{Name: "x", Description: "two\nlines"}, {Name: "x", Description: strings.Repeat("x", 351)},
	} {
		if err := bad.Check(); !errors.Is(err, ErrNewRepo) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

// github answers for the user "octo"; posted keeps the last creation.
func github(posted *[]string, refuse string) func([]string) (execx.Result, bool) {
	return func(argv []string) (execx.Result, bool) {
		switch {
		case slices.Contains(argv, "POST"):
			*posted = argv
			if refuse != "" {
				return execx.Result{Code: 1, Stdout: []byte(refuse), Stderr: []byte("gh: failed (HTTP 422)\n")}, true
			}
			return execx.Result{Stdout: []byte(`{"full_name":"Octo/New-App","private":true,"default_branch":"main"}` + "\n")}, true
		case argv[0] == "gh" && slices.Contains(argv, ".login"):
			return execx.Result{Stdout: []byte("Octo\n")}, true
		}
		return execx.Result{}, false
	}
}

func TestCreateRepo(t *testing.T) {
	ctx := context.Background()
	const work = "github-0a1b2c3d"
	g, be := newGitHubRepos(t, true)
	var posted []string
	be.answer = github(&posted, "")
	be.listOut = `{"full_name":"octo/old"}` + "\n"
	if _, err := g.List(ctx, work, false); err != nil {
		t.Fatal(err)
	}

	r, err := g.Create(ctx, work, NewRepo{Name: "New-App", Description: "@/etc/passwd", Private: true})
	if err != nil || r.FullName != "Octo/New-App" || !r.Private {
		t.Fatalf("create: %+v %v", r, err)
	}
	call := strings.Join(posted, " ")
	for _, want := range []string{" user/repos ", "-f name=New-App", "-f description=@/etc/passwd", "-F private=true", "-F auto_init=true"} {
		if !strings.Contains(call, want) {
			t.Errorf("no %q in %q", want, call)
		}
	}
	// With the account asked for, and in its list without asking GitHub again.
	last := be.execs[len(be.execs)-1][0]
	if m := be.specs[last].Mounts; len(m) != 1 || m[0].Source != "/gh/"+work {
		t.Errorf("mounts: %+v", m)
	}
	n := len(be.execs)
	if rs, err := g.List(ctx, work, false); err != nil || len(rs) != 2 || rs[0].FullName != "Octo/New-App" || len(be.execs) != n {
		t.Errorf("list: %+v %v", rs, err)
	}

	// The account by name is not an organization; another name is.
	if _, err := g.Create(ctx, "", NewRepo{Owner: "octo", Name: "a"}); err != nil || !slices.Contains(posted, "user/repos") || !slices.Contains(posted, "private=false") {
		t.Errorf("own name: %v %q", err, posted)
	}
	if _, err := g.Create(ctx, "", NewRepo{Owner: "saltbe-dev", Name: "a"}); err != nil || !slices.Contains(posted, "orgs/saltbe-dev/repos") {
		t.Errorf("organization: %v %q", err, posted)
	}
}

func TestCreateRepoRefused(t *testing.T) {
	ctx := context.Background()
	g, be := newGitHubRepos(t, true)
	var posted []string
	be.answer = github(&posted, `{"message":"Repository creation failed.","errors":[{"message":"name already exists on this account"}],"status":"422"}`)
	_, err := g.Create(ctx, "", NewRepo{Name: "taken"})
	if err == nil || err.Error() != "GitHub did not create Octo/taken: Repository creation failed: name already exists on this account" {
		t.Errorf("refused: %v", err)
	}

	// A clone left from a repository since deleted would pass for the new one.
	if err := os.MkdirAll(filepath.Join(g.Path("octo/stale"), ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	posted = nil
	if _, err := g.Create(ctx, "", NewRepo{Name: "Stale"}); err == nil || !strings.Contains(err.Error(), "already has a clone") || posted != nil {
		t.Errorf("a folder is in the way: %v, posted %q", err, posted)
	}
	if _, err := g.Create(ctx, "", NewRepo{Name: "no good"}); !errors.Is(err, ErrNewRepo) || posted != nil {
		t.Errorf("bad name: %v", err)
	}
	g, _ = newGitHubRepos(t, false)
	if _, err := g.Create(ctx, "", NewRepo{Name: "x"}); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("signed out: %v", err)
	}
	if _, err := g.Owners(ctx, ""); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("signed out: %v", err)
	}
}

// Owners runs its real script against a stand-in for gh.
func TestOwners(t *testing.T) {
	for name, c := range map[string]struct{ orgs, want string }{
		"organizations": {`printf 'acme\nsaltbe-dev\n'`, "octo acme saltbe-dev"},
		"none":          {`:`, "octo"},
		"not allowed":   {`echo '{"message":"Forbidden"}'; echo "gh: Forbidden (HTTP 403)" >&2; exit 1`, "octo"},
	} {
		bin := t.TempDir()
		gh := "#!/bin/sh\ncase \"$*\" in\n*user/orgs*) " + c.orgs + " ;;\n*) echo octo ;;\nesac\n"
		if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
			t.Fatal(err)
		}
		g, be := newGitHubRepos(t, true)
		be.answer = func(argv []string) (execx.Result, bool) {
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
			out, err := cmd.Output()
			if err != nil {
				return execx.Result{Code: 1, Stderr: []byte(err.Error())}, true
			}
			return execx.Result{Stdout: out}, true
		}
		got, err := g.Owners(context.Background(), "")
		if err != nil || strings.Join(got, " ") != c.want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}
