package orch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// commitIn commits file in the project's folder without pushing it.
func (w refreshWorld) commitIn(t *testing.T, file, text string) string {
	t.Helper()
	write(t, filepath.Join(w.folder, file), text)
	testGit(t, w.folder, "add", file)
	testGit(t, w.folder, "commit", "-qm", text)
	return testGit(t, w.folder, "rev-parse", "HEAD")
}

func (w refreshWorld) backups(t *testing.T) []string {
	return strings.Fields(testGit(t, w.folder, "for-each-ref", "--format=%(refname:short)", "refs/heads/brine/"))
}

// clean checks that nothing of a merge is left in the folder or next to it.
func (w refreshWorld) clean(t *testing.T, g *GitHubRepos) {
	t.Helper()
	if n := len(strings.Split(testGit(t, w.folder, "worktree", "list"), "\n")); n != 1 {
		t.Errorf("%d worktrees left", n)
	}
	if s := testGit(t, w.folder, "status", "--porcelain"); s != "" {
		t.Errorf("status: %s", s)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(g.Dir), "merge-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if b := testGit(t, w.folder, "symbolic-ref", "--short", "HEAD"); b != "main" {
		t.Errorf("on branch %s", b)
	}
}

func TestDivergedAskAndMerge(t *testing.T) {
	ctx := context.Background()
	w := newRefreshWorld(t, t.TempDir())
	g, _ := newGitHubRepos(t, false)
	w.commitIn(t, "mine.txt", "mine 1")
	mine := w.commitIn(t, "mine.txt", "mine 2")
	theirs := w.push(t, "b.txt", "theirs")

	_, err := g.UpdateProject(ctx, "", w.folder, DivergedAsk)
	var d *DivergedError
	if !errors.As(err, &d) || !errors.Is(err, ErrCannotUpdate) {
		t.Fatalf("ask: %v", err)
	}
	if d.Own != 2 || d.Remote != 1 || len(d.Commits) != 2 || d.Commits[0].Subject != "mine 2" || !strings.HasPrefix(mine, d.Commits[0].ID) {
		t.Fatalf("ask: %+v", d)
	}
	if testGit(t, w.folder, "rev-parse", "HEAD") != mine || len(w.backups(t)) != 0 {
		t.Fatal("asking changed the folder")
	}

	// No identity in git, and a hook that would stop any commit or merge.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	hooks := filepath.Join(w.folder, ".git", "hooks")
	for _, h := range []string{"pre-merge-commit", "commit-msg", "post-checkout"} {
		if err := os.WriteFile(filepath.Join(hooks, h), []byte("#!/bin/sh\ntouch \"$(git rev-parse --show-toplevel)/HOOKED\"\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	u, err := g.UpdateProject(ctx, "", w.folder, DivergedMerge)
	if err != nil || !u.Merged || u.Commits != 1 || u.Old != mine {
		t.Fatalf("merge: %+v %v", u, err)
	}
	if read(t, filepath.Join(w.folder, "mine.txt")) != "mine 2" || read(t, filepath.Join(w.folder, "b.txt")) != "theirs" {
		t.Fatal("a side is missing")
	}
	if p := testGit(t, w.folder, "log", "-1", "--format=%P"); p != mine+" "+theirs || testGit(t, w.folder, "rev-parse", "HEAD") != u.New {
		t.Fatalf("parents %s", p)
	}
	if b := w.backups(t); len(b) != 1 || b[0] != u.Backup || testGit(t, w.folder, "rev-parse", b[0]) != mine {
		t.Fatalf("backup: %v, %+v", b, u)
	}
	if testGit(t, w.other, "ls-remote", w.remote, "refs/heads/*") != theirs+"\trefs/heads/main" {
		t.Fatal("something was pushed")
	}
	w.clean(t, g)
	// Ahead of the remote now: nothing more to do.
	if u, err := g.UpdateProject(ctx, "", w.folder, DivergedAsk); err != nil || u.Commits != 0 {
		t.Fatalf("again: %+v %v", u, err)
	}
}

func TestDivergedConflictThenRemote(t *testing.T) {
	ctx := context.Background()
	w := newRefreshWorld(t, t.TempDir())
	g, _ := newGitHubRepos(t, false)
	mine := w.commitIn(t, "a.txt", "mine")
	theirs := w.push(t, "a.txt", "theirs")

	_, err := g.UpdateProject(ctx, "", w.folder, DivergedMerge)
	var d *DivergedError
	if !errors.As(err, &d) || len(d.Conflicts) != 1 || d.Conflicts[0] != "a.txt" {
		t.Fatalf("conflict: %v", err)
	}
	if testGit(t, w.folder, "rev-parse", "HEAD") != mine || read(t, filepath.Join(w.folder, "a.txt")) != "mine" || len(w.backups(t)) != 0 {
		t.Fatal("a conflict changed the folder")
	}
	w.clean(t, g)

	// An edit that is not committed stops both choices.
	write(t, filepath.Join(w.folder, "a.txt"), "editing")
	for _, how := range []string{DivergedMerge, DivergedRemote} {
		if _, err := g.UpdateProject(ctx, "", w.folder, how); !errors.Is(err, ErrCannotUpdate) || !strings.Contains(err.Error(), "not committed") {
			t.Fatalf("dirty, %s: %v", how, err)
		}
	}
	if read(t, filepath.Join(w.folder, "a.txt")) != "editing" {
		t.Fatal("an edit was lost")
	}
	testGit(t, w.folder, "checkout", "-q", "a.txt")

	u, err := g.UpdateProject(ctx, "", w.folder, DivergedRemote)
	if err != nil || u.Merged || u.New != theirs || read(t, filepath.Join(w.folder, "a.txt")) != "theirs" {
		t.Fatalf("remote: %+v %v", u, err)
	}
	if testGit(t, w.folder, "rev-parse", u.Backup) != mine {
		t.Fatal("the folder's commit is not in the backup")
	}
	w.clean(t, g)
}

// Files git does not know, ignored ones included, are never overwritten.
func TestDivergedKeepsUnknownFiles(t *testing.T) {
	ctx := context.Background()
	for _, ignored := range []bool{false, true} {
		w := newRefreshWorld(t, t.TempDir())
		g, _ := newGitHubRepos(t, false)
		if ignored {
			write(t, filepath.Join(w.folder, ".git", "info", "exclude"), "local.txt")
		}
		mine := w.commitIn(t, "mine.txt", "mine")
		write(t, filepath.Join(w.folder, "local.txt"), "precious")
		w.push(t, "local.txt", "theirs")
		for _, how := range []string{DivergedMerge, DivergedRemote} {
			if _, err := g.UpdateProject(ctx, "", w.folder, how); !errors.Is(err, ErrCannotUpdate) {
				t.Fatalf("ignored=%v %s: %v", ignored, how, err)
			}
			if read(t, filepath.Join(w.folder, "local.txt")) != "precious" || testGit(t, w.folder, "rev-parse", "HEAD") != mine {
				t.Fatalf("ignored=%v %s: the folder was changed", ignored, how)
			}
			if b := w.backups(t); len(b) != 0 {
				t.Fatalf("a backup of nothing: %v", b)
			}
		}
	}
}

// The same changes were pushed from elsewhere as other commits (a rebase):
// nothing to ask.
func TestDivergedRewritten(t *testing.T) {
	ctx := context.Background()
	w := newRefreshWorld(t, t.TempDir())
	g, _ := newGitHubRepos(t, false)
	mine := w.commitIn(t, "mine.txt", "mine")
	w.push(t, "b.txt", "first")
	head := w.push(t, "mine.txt", "mine")
	u, err := g.UpdateProject(ctx, "", w.folder, DivergedAsk)
	if err != nil || u.New != head || u.Commits != 2 || u.Merged {
		t.Fatalf("rewritten: %+v %v", u, err)
	}
	if testGit(t, w.folder, "rev-parse", u.Backup) != mine {
		t.Fatal("no backup")
	}
	w.clean(t, g)

	// One more that the remote does not have: ask again.
	w.commitIn(t, "c.txt", "same")
	w.commitIn(t, "d.txt", "new")
	w.push(t, "b.txt", "second") // so that the next one is another commit
	w.push(t, "c.txt", "same")
	var d *DivergedError
	if _, err := g.UpdateProject(ctx, "", w.folder, DivergedAsk); !errors.As(err, &d) || d.Own != 2 {
		t.Fatalf("partly rewritten: %v", err)
	}
}
