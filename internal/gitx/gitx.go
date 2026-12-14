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
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1")
	r, err := g.Run.Run(ctx, g.Bin, args, execx.Opts{Timeout: timeout, Env: env})
	if err != nil {
		return "", err
	}
	if r.Code != 0 {
		msg := errLine(r.Stderr)
		if r.TimedOut {
			msg = "timed out"
		}
		sub := args[0]
		if sub == "-C" && len(args) > 2 {
			sub = args[2]
		}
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

// PrepareSpare makes a ready-to-use clone of source's HEAD at dest, before
// any session exists. A spare has never been mounted in a container, so
// host-side git may still run in it.
func (g Git) PrepareSpare(ctx context.Context, source, dest string) error {
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("destination already exists: %s", dest)
	}
	if _, err := g.git(ctx, 10*time.Minute, "clone", "--local", "--no-hardlinks", "--quiet", "--origin", "host", source, dest); err != nil {
		return err
	}
	g.copyIdentity(ctx, source, dest)
	return nil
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
