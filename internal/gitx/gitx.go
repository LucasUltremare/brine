// Package gitx prepares a session's own copy of a project.
//
// Each session gets a `git clone --local --no-hardlinks` of the project. The
// session owns that clone's .git entirely: nothing the agent writes there
// (hooks, config, objects) can reach the host repository. --no-hardlinks
// matters: with hardlinks, a process in the container could chmod and rewrite
// an object file that is the same inode as the host repo's.
//
// Rule for the rest of the daemon: host-side git never runs inside a session
// clone after the container has started, because the agent controls that
// clone's config (core.fsmonitor, filters and hooks would run on the host).
package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/execx"
)

// Git runs the host's git binary.
type Git struct {
	Bin string
	Run execx.Runner
}

// New finds git on PATH.
func New() Git { return Git{Bin: "git", Run: execx.OS{}} }

func (g Git) git(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	return g.gitEnv(ctx, timeout, append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1"), args...)
}

func (g Git) gitEnv(ctx context.Context, timeout time.Duration, env []string, args ...string) (string, error) {
	r, err := g.Run.Run(ctx, g.Bin, args, execx.Opts{Timeout: timeout, Env: env})
	if err != nil {
		return "", err
	}
	if r.Code != 0 {
		msg := errLine(r.Stderr)
		if r.TimedOut {
			msg = "timed out"
		}
		for len(args) > 2 && (args[0] == "-C" || args[0] == "-c") {
			args = args[2:]
		}
		sub := args[0]
		return "", fmt.Errorf("git %s: %s", sub, msg)
	}
	return strings.TrimSpace(string(r.Stdout)), nil
}

// TopLevel returns the root of the git repository containing path.
func (g Git) TopLevel(ctx context.Context, path string) (string, error) {
	out, err := g.git(ctx, 15*time.Second, "-C", path, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", errors.New("not a git repository: " + path)
	}
	return out, nil
}

var branchRe = regexp.MustCompile(`^brine/[a-z0-9][a-z0-9._-]{0,62}$`)

// ValidBranch reports whether b is a branch name Brine creates.
func ValidBranch(b string) bool { return branchRe.MatchString(b) && !strings.Contains(b, "..") }

// Head returns the commit id HEAD points to.
func (g Git) Head(ctx context.Context, repo string) (string, error) {
	return g.git(ctx, 15*time.Second, "-C", repo, "rev-parse", "--verify", "HEAD")
}

// Upstream is where origin's default branch stands, as the host repository
// last fetched it.
type Upstream struct {
	Branch string // main
	Ref    string // refs/remotes/origin/main
	Commit string
}

// Start is where a new session's branch begins.
type Start struct {
	// Fetch is a ref of the host repository the clone fetches before it
	// checks out Commit, which only that ref may reach ("" = none).
	Fetch string
	// Commit is the starting commit ("" = the host's HEAD).
	Commit string
}

var commitRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// ValidCommit reports whether s is a full commit id (SHA-1 or SHA-256).
func ValidCommit(s string) bool { return commitRe.MatchString(s) }

// FetchOrigin updates the host repository's remote-tracking refs from
// origin, with the user's own credentials (the system's git settings may name
// their helper) and without ever asking for any. Only refs/remotes/origin/*
// move, whatever remote.origin.fetch says (--refmap=): the user's branches,
// index and files stay as they are, and no hook of theirs runs.
func (g Git) FetchOrigin(ctx context.Context, repo string) error {
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_ASKPASS=", "SSH_ASKPASS=")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	_, err := g.gitEnv(ctx, 20*time.Second, env, "-C", repo, "-c", "core.hooksPath="+os.DevNull,
		"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--refmap=",
		"origin", "+refs/heads/*:refs/remotes/origin/*")
	return err
}

// StartOf is where a new session of the host repository begins: its HEAD,
// unless the folder is on origin's default branch and only behind it. Then it
// is that branch's newest commit, as last fetched; the folder stays where it
// is. A folder on another branch, or with commits of its own, is where the
// user works from, and so does the session.
func (g Git) StartOf(ctx context.Context, repo string) Start {
	up, ok := g.OnDefault(ctx, repo)
	if !ok {
		return Start{}
	}
	head, err := g.Head(ctx, repo)
	if err != nil || head == up.Commit || !g.IsAncestor(ctx, repo, head, up.Commit) {
		return Start{}
	}
	return Start{Fetch: up.Ref, Commit: up.Commit}
}

// OnDefault reports whether the host repository has origin's default branch
// checked out, and where origin's stands.
func (g Git) OnDefault(ctx context.Context, repo string) (Upstream, bool) {
	up, err := g.DefaultUpstream(ctx, repo)
	return up, err == nil && g.CurrentBranch(ctx, repo) == up.Branch
}

// DefaultUpstream finds origin's default branch in the host repository:
// origin/HEAD, else origin/main or origin/master.
func (g Git) DefaultUpstream(ctx context.Context, repo string) (Upstream, error) {
	var refs []string
	if r, err := g.git(ctx, 15*time.Second, "-C", repo, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil && strings.HasPrefix(r, "refs/remotes/origin/") {
		refs = append(refs, r)
	}
	refs = append(refs, "refs/remotes/origin/main", "refs/remotes/origin/master")
	for _, r := range refs {
		c, err := g.git(ctx, 15*time.Second, "-C", repo, "rev-parse", "--verify", "--quiet", r+"^{commit}")
		if err == nil && ValidCommit(c) {
			return Upstream{Branch: strings.TrimPrefix(r, "refs/remotes/origin/"), Ref: r, Commit: c}, nil
		}
	}
	return Upstream{}, errors.New("origin has no default branch here")
}

// CurrentBranch is the branch the host repository has checked out ("" when
// HEAD is detached).
func (g Git) CurrentBranch(ctx context.Context, repo string) string {
	b, err := g.git(ctx, 15*time.Second, "-C", repo, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return b
}

// IsAncestor reports whether commit a is b or one of b's ancestors.
func (g Git) IsAncestor(ctx context.Context, repo, a, b string) bool {
	_, err := g.git(ctx, time.Minute, "-C", repo, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// Bundle writes a git bundle of ref (minus the history of the commits in
// have that repo knows) to the file out. Commits repo does not know are skipped,
// so the bundle's prerequisites are all in the receiving clone.
func (g Git) Bundle(ctx context.Context, repo, ref, out string, have []string) error {
	if !strings.HasPrefix(ref, "refs/remotes/origin/") {
		return fmt.Errorf("invalid ref %q", ref)
	}
	args := []string{"-C", repo, "bundle", "create", "--quiet", out, ref}
	known := 0
	for _, c := range have {
		if known == 20 {
			break
		}
		if !ValidCommit(c) {
			continue
		}
		if _, err := g.git(ctx, 15*time.Second, "-C", repo, "cat-file", "-e", c+"^{commit}"); err == nil {
			args = append(args, "^"+c)
			known++
		}
	}
	_, err := g.git(ctx, 5*time.Minute, args...)
	return err
}

// PrepareSpare makes a ready-to-use clone of source at dest, at start, before
// any session exists. A spare has never been mounted in a container, so
// host-side git may still run in it.
func (g Git) PrepareSpare(ctx context.Context, source, dest string, start Start) error {
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("destination already exists: %s", dest)
	}
	args := []string{"clone", "--local", "--no-hardlinks", "--quiet", "--origin", "host"}
	if start.Commit != "" {
		args = append(args, "--no-checkout")
	}
	if _, err := g.git(ctx, 10*time.Minute, append(args, source, dest)...); err != nil {
		return err
	}
	if start.Commit != "" {
		if err := g.fetchStart(ctx, dest, start); err != nil {
			return err
		}
		if _, err := g.git(ctx, 5*time.Minute, "-C", dest, "checkout", "--quiet", "--detach", start.Commit); err != nil {
			return err
		}
	}
	g.copyIdentity(ctx, source, dest)
	return nil
}

// fetchStart brings start.Fetch's commits from the host repository into a
// fresh clone (a local clone only copies the host's branches), and makes
// host/HEAD the starting commit: what a session changed is counted from there.
func (g Git) fetchStart(ctx context.Context, dest string, start Start) error {
	if start.Fetch == "" {
		return nil
	}
	if !strings.HasPrefix(start.Fetch, "refs/remotes/origin/") || !ValidCommit(start.Commit) {
		return fmt.Errorf("invalid start %q at %q", start.Fetch, start.Commit)
	}
	if _, err := g.git(ctx, 5*time.Minute, "-C", dest, "fetch", "--quiet", "--no-tags", "host", start.Fetch); err != nil {
		return err
	}
	_, err := g.git(ctx, 15*time.Second, "-C", dest, "update-ref", "refs/remotes/host/HEAD", start.Commit)
	return err
}

// AdoptSpare turns a spare (already moved to its final path) into a session
// clone by creating the session branch at the current commit. No files in
// the working tree change.
func (g Git) AdoptSpare(ctx context.Context, dir, branch string) error {
	if !ValidBranch(branch) {
		return fmt.Errorf("invalid branch %q", branch)
	}
	_, err := g.git(ctx, time.Minute, "-C", dir, "checkout", "--quiet", "-b", branch)
	return err
}

func (g Git) copyIdentity(ctx context.Context, source, dest string) {
	for _, k := range []string{"user.name", "user.email"} {
		v, err := g.git(ctx, 10*time.Second, "-C", source, "config", "--get", k)
		if err == nil && v != "" {
			_, _ = g.git(ctx, 10*time.Second, "-C", dest, "config", k, v)
		}
	}
}

// CloneOpts describes one session clone.
type CloneOpts struct {
	Source string // project root on the host (trusted)
	Dest   string // empty, non-existing directory under Brine's data dir
	Branch string // brine/<name>
	Ref    string // starting point; empty = the project's current HEAD
	// Fetch is a host ref to fetch first, so Ref may be a commit only it
	// reaches (origin's default branch).
	Fetch string
}

// Clone creates the session's copy and checks out a new branch. The remote
// pointing at the host repo is renamed "host" so tools in the container don't
// mistake it for a pushable origin. The user's git identity is copied into
// the clone's local config, so commits are attributed to them.
func (g Git) Clone(ctx context.Context, o CloneOpts) error {
	if !ValidBranch(o.Branch) {
		return fmt.Errorf("invalid branch %q", o.Branch)
	}
	if _, err := os.Stat(o.Dest); err == nil {
		return fmt.Errorf("destination already exists: %s", o.Dest)
	}
	args := []string{"clone", "--local", "--no-hardlinks", "--quiet", "--origin", "host", "--no-checkout", o.Source, o.Dest}
	if _, err := g.git(ctx, 10*time.Minute, args...); err != nil {
		return err
	}
	ref := o.Ref
	if ref == "" {
		ref = "HEAD"
	}
	if strings.HasPrefix(ref, "-") {
		return fmt.Errorf("invalid ref %q", ref)
	}
	if err := g.fetchStart(ctx, o.Dest, Start{Fetch: o.Fetch, Commit: o.Ref}); err != nil {
		return err
	}
	if _, err := g.git(ctx, 5*time.Minute, "-C", o.Dest, "checkout", "--quiet", "-b", o.Branch, ref); err != nil {
		return err
	}
	g.copyIdentity(ctx, o.Source, o.Dest)
	return nil
}

// errLine picks the line that says why git failed: its first "fatal:" or
// "error:" line, else the last line (git often ends with generic advice,
// such as "Please make sure you have the correct access rights").
func errLine(stderr []byte) string {
	for _, l := range strings.Split(string(stderr), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "fatal: ") || strings.HasPrefix(l, "error: ") {
			return l
		}
	}
	return execx.LastLine(stderr)
}
