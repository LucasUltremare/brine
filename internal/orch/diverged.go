package orch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A project's folder and its remote can each have commits the other lacks:
// someone committed in the folder and did not push, or pushed the same work
// rewritten. Brine then says what is only in the folder, and the person picks
// what to do. Whatever they pick, a branch keeps the folder's commits.

// What to do with a folder that has commits of its own.
const (
	// DivergedAsk changes nothing and returns a *DivergedError.
	DivergedAsk = ""
	// DivergedMerge merges the remote's commits into the folder's branch.
	DivergedMerge = "merge"
	// DivergedRemote moves the folder's branch to the remote's.
	DivergedRemote = "remote"
)

// maxOwn is how many of the folder's own commits are listed.
const maxOwn = 10

// OwnCommit is a commit that only the project's folder has.
type OwnCommit struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
}

// DivergedError says that the folder and the remote both have commits of
// their own, and which ones only the folder has.
type DivergedError struct {
	Branch string `json:"branch"`
	// Own counts the folder's commits, Remote the remote's.
	Own     int         `json:"own"`
	Remote  int         `json:"remote"`
	Commits []OwnCommit `json:"commits"` // newest first, at most maxOwn
	// Conflicts are the files a merge could not settle (after trying one).
	Conflicts []string `json:"conflicts,omitempty"`
}

func (e *DivergedError) Error() string {
	if len(e.Conflicts) > 0 {
		return fmt.Sprintf("%v: both sides changed the same lines of %s. Nothing was changed", ErrCannotUpdate, strings.Join(e.Conflicts, ", "))
	}
	return fmt.Sprintf("%v: %s has %s only in its folder, and the remote has %s", ErrCannotUpdate, e.Branch, commits(e.Own), commits(e.Remote))
}

func (e *DivergedError) Unwrap() error { return ErrCannotUpdate }

func commits(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return strconv.Itoa(n) + " commits"
}

// reconcile brings a diverged folder (at u.Old, clean) to head's code. It
// fills in u only when the folder moved.
func (g *GitHubRepos) reconcile(ctx context.Context, dir, head, how string, u *ProjectUpdate) error {
	const short = 30 * time.Second
	d, rewritten, err := diverged(ctx, dir, u.Branch, u.Old, head)
	if err != nil {
		return err
	}
	if rewritten {
		// The remote has every one of these changes already.
		how = DivergedRemote
	}
	target := head
	switch how {
	case DivergedRemote:
	case DivergedMerge:
		if target, err = g.mergeAside(ctx, dir, u.Old, head, d); err != nil {
			return err
		}
	default:
		return d
	}

	backup := "brine/backup-" + strings.ReplaceAll(u.Branch, "/", "-") + "-" + time.Now().UTC().Format("20060102-150405")
	if _, err := folderGit(ctx, short, dir, "branch", "--no-track", backup, u.Old); err != nil {
		return err
	}
	unchanged := func(err error) error {
		_, _ = folderGit(ctx, short, dir, "branch", "-D", backup)
		return fmt.Errorf("%w: %w", ErrCannotUpdate, err)
	}
	// Someone may be working in the folder right now.
	if now, err := folderGit(ctx, short, dir, "rev-parse", "--verify", "HEAD"); err != nil || now != u.Old {
		return unchanged(errors.New("its folder changed meanwhile; try again"))
	}
	// Like switching branches: git refuses to overwrite files it does not
	// have, unlike a hard reset.
	if _, err := folderGit(ctx, 5*time.Minute, dir, "checkout", "--quiet", "--no-track", "--no-overwrite-ignore", "-B", u.Branch, target); err != nil {
		return unchanged(err)
	}
	u.New, u.Commits, u.Backup, u.Merged = target, d.Remote, backup, how == DivergedMerge
	return nil
}

// diverged describes what each side has. rewritten: the remote already has
// the changes of all the folder's commits, as other commits (a rebase or a
// squash of one).
func diverged(ctx context.Context, dir, branch, old, head string) (d *DivergedError, rewritten bool, err error) {
	const short = 30 * time.Second
	d = &DivergedError{Branch: branch, Commits: []OwnCommit{}}
	for _, c := range []struct {
		n     *int
		spec  string
		extra string
	}{{&d.Own, head + ".." + old, ""}, {&d.Remote, old + ".." + head, ""}} {
		s, err := folderGit(ctx, short, dir, "rev-list", "--count", c.spec)
		if err != nil {
			return nil, false, err
		}
		*c.n, _ = strconv.Atoi(s)
	}
	log, err := folderGit(ctx, short, dir, "log", "--no-show-signature", "--no-color", "--max-count="+strconv.Itoa(maxOwn), "--format=%h%x09%s", head+".."+old)
	if err != nil {
		return nil, false, err
	}
	for _, line := range strings.Split(log, "\n") {
		id, subject, _ := strings.Cut(line, "\t")
		d.Commits = append(d.Commits, OwnCommit{ID: id, Subject: subject})
	}
	// `git cherry` compares changes, not ids, and leaves merges out: with one
	// among them it cannot tell.
	merges, err := folderGit(ctx, short, dir, "rev-list", "--count", "--merges", head+".."+old)
	if err != nil || merges != "0" {
		return d, false, err
	}
	out, err := folderGit(ctx, 2*time.Minute, dir, "cherry", head, old)
	if err != nil {
		return nil, false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "- ") {
			return d, false, nil
		}
	}
	return d, true, nil
}

// mergeAside merges head into old in a worktree of its own, so a conflict
// never shows up in the project's folder. It returns the merge commit.
func (g *GitHubRepos) mergeAside(ctx context.Context, dir, old, head string, d *DivergedError) (string, error) {
	if err := os.MkdirAll(filepath.Dir(g.Dir), 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(g.Dir), "merge-")
	if err != nil {
		return "", err
	}
	tree := filepath.Join(tmp, "tree")
	defer func() {
		// Also when the caller gave up: nothing stays registered in the folder.
		c := context.WithoutCancel(ctx)
		_, _ = folderGit(c, time.Minute, dir, "worktree", "remove", "--force", tree)
		_ = os.RemoveAll(tmp)
		_, _ = folderGit(c, time.Minute, dir, "worktree", "prune")
	}()
	if _, err := folderGit(ctx, 5*time.Minute, dir, "worktree", "add", "--quiet", "--detach", tree, old); err != nil {
		return "", err
	}
	// A server may have no git identity, and signing could ask for a password.
	args := []string{"-c", "commit.gpgsign=false", "-c", "rerere.enabled=false"}
	if _, err := folderGit(ctx, 30*time.Second, tree, "config", "user.email"); err != nil {
		args = append(args, "-c", "user.name=Brine", "-c", "user.email=brine@localhost")
	}
	msg := "Merge the remote's " + d.Branch
	if _, err := folderGit(ctx, 5*time.Minute, tree, append(args, "merge", "--quiet", "--no-ff", "--no-edit", "-m", msg, head)...); err != nil {
		files, derr := folderGit(ctx, 30*time.Second, tree, "diff", "--name-only", "--diff-filter=U")
		if derr != nil || files == "" {
			return "", fmt.Errorf("%w: %w", ErrCannotUpdate, err)
		}
		d.Conflicts = strings.Split(files, "\n")
		return "", d
	}
	return folderGit(ctx, 30*time.Second, tree, "rev-parse", "--verify", "HEAD")
}
