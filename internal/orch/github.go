package orch

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/execx"
)

// GitHubRepos lists the repositories the GitHub sign-in can reach and clones
// one to start sessions on. Like Publisher, Brine never opens the sign-in
// folder itself: gh runs in a short-lived container that mounts it.
type GitHubRepos struct {
	Backend  env.Backend
	Image    string
	Instance string
	// GitHubDir is the GitHub sign-in folder (Settings → Accounts).
	GitHubDir string
	// SignedIn reports whether that sign-in exists.
	SignedIn func(ctx context.Context) bool
	// Dir is where clones go: Dir/owner/repo.
	Dir string

	mu       sync.Mutex
	cache    []Repo
	cachedAt time.Time
	cloning  map[string]bool
	updating map[string]bool // project folders being updated (refresh.go)

	testRemote *env.Mount // tests: a local repository in GitHub's place
}

// Repo is one repository.
type Repo struct {
	FullName      string `json:"full_name"`
	Description   string `json:"description,omitempty"`
	Private       bool   `json:"private"`
	Fork          bool   `json:"fork,omitempty"`
	Archived      bool   `json:"archived,omitempty"`
	DefaultBranch string `json:"default_branch,omitempty"`
	PushedAt      string `json:"pushed_at,omitempty"`
}

// ErrNotSignedIn: GitHub is not connected.
var ErrNotSignedIn = errors.New("GitHub is not connected: sign in under Settings → Accounts → GitHub")

const (
	repoCacheFor = time.Minute
	maxRepos     = 2000
)

var repoNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)

// ValidRepo reports whether s is an owner/repo name.
func ValidRepo(s string) bool {
	if !repoNameRe.MatchString(s) {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

// Path is where full (owner/repo) is cloned.
func (g *GitHubRepos) Path(full string) string {
	owner, repo, _ := strings.Cut(full, "/")
	return filepath.Join(g.Dir, strings.ToLower(owner), strings.ToLower(repo))
}

// listCmd prints one JSON object per repository: owned, shared with the user
// and in their organizations, most recently pushed first.
var listCmd = []string{"gh", "api", "--paginate",
	"--jq", `.[] | {full_name, description, private, fork, archived, default_branch, pushed_at}`,
	"user/repos?per_page=100&sort=pushed&affiliation=owner,collaborator,organization_member"}

// List returns the repositories, cached for a minute unless refresh.
func (g *GitHubRepos) List(ctx context.Context, refresh bool) ([]Repo, error) {
	if g.SignedIn == nil || !g.SignedIn(ctx) {
		return nil, ErrNotSignedIn
	}
	g.mu.Lock()
	if !refresh && g.cache != nil && time.Since(g.cachedAt) < repoCacheFor {
		rs := g.cache
		g.mu.Unlock()
		return rs, nil
	}
	g.mu.Unlock()
	r, err := g.run(ctx, nil, listCmd, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	if r.Code != 0 {
		return nil, fmt.Errorf("could not list your GitHub repositories: %s", lastLines(string(r.Stderr)+string(r.Stdout), 4))
	}
	rs, err := parseRepos(r.Stdout)
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	g.cache, g.cachedAt = rs, time.Now()
	g.mu.Unlock()
	return rs, nil
}

func parseRepos(out []byte) ([]Repo, error) {
	rs := []Repo{}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r Repo
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, fmt.Errorf("unexpected answer from GitHub: %w", err)
		}
		if ValidRepo(r.FullName) && len(rs) < maxRepos {
			rs = append(rs, r)
		}
	}
	return rs, sc.Err()
}

// cloneScript runs in the clone container: $1 is owner/repo. gh gives git
// the credentials for this one command; nothing is written to the clone's
// config, so its origin is a plain https URL.
const cloneScript = `set -eu
git -c credential.helper= -c 'credential.https://github.com.helper=!gh auth git-credential' \
  clone -q "https://github.com/$1.git" /workspace 2>&1
`

// Clone clones full (owner/repo) into Path(full) and returns that path. An
// existing clone is returned as it is.
func (g *GitHubRepos) Clone(ctx context.Context, full string) (string, error) {
	if !ValidRepo(full) {
		return "", fmt.Errorf("%q is not an owner/repository name", full)
	}
	if g.SignedIn == nil || !g.SignedIn(ctx) {
		return "", ErrNotSignedIn
	}
	dest := g.Path(full)
	if fi, err := os.Stat(filepath.Join(dest, ".git")); err == nil && fi.IsDir() {
		return dest, nil
	}
	key := strings.ToLower(full)
	g.mu.Lock()
	if g.cloning == nil {
		g.cloning = map[string]bool{}
	}
	if g.cloning[key] {
		g.mu.Unlock()
		return "", fmt.Errorf("%s is already being cloned; wait for it to finish", full)
	}
	g.cloning[key] = true
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.cloning, key)
		g.mu.Unlock()
	}()

	// A leftover from a failed clone would make git refuse the folder.
	_ = os.RemoveAll(dest)
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return "", err
	}
	r, err := g.run(ctx, []env.Mount{{Source: dest, Target: env.Workdir}},
		[]string{"sh", "-c", cloneScript, "sh", full}, 10*time.Minute)
	if err == nil && r.Code != 0 {
		err = fmt.Errorf("could not clone %s: %s", full, lastLines(string(r.Stdout)+string(r.Stderr), 6))
	}
	if err != nil {
		_ = os.RemoveAll(dest)
		return "", err
	}
	return dest, nil
}

// run executes argv in a fresh container with the GitHub sign-in mounted.
func (g *GitHubRepos) run(ctx context.Context, mounts []env.Mount, argv []string, timeout time.Duration) (execx.Result, error) {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "brine-l-" + hex.EncodeToString(b)
	mounts = append(mounts, env.Mount{Source: g.GitHubDir, Target: "/home/brine/.config/gh"})
	spec := env.Spec{
		Name: name, Image: g.Image, Hostname: "brine-github",
		Labels:    map[string]string{env.LabelLogin: "github-repos", env.LabelInstance: g.Instance},
		Mounts:    mounts,
		Env:       map[string]string{"TERM": "dumb", "GH_PROMPT_DISABLED": "1"},
		Limits:    env.Limits{CPUs: 1, MemoryMB: 1024, PIDs: 256},
		Cmd:       []string{"brine-launch", "init"},
		HomeTmpfs: true,
	}
	if err := g.Backend.Create(ctx, spec); err != nil {
		return execx.Result{}, fmt.Errorf("GitHub container: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = g.Backend.Remove(cctx, name)
	}()
	return g.Backend.Exec(ctx, name, argv, env.ExecOpts{Timeout: timeout})
}

// ProjectNames are the project names to try for full, best first: the
// repository's name, then owner-repo.
func ProjectNames(full string) []string {
	owner, repo, _ := strings.Cut(full, "/")
	return []string{projectSlug(repo), projectSlug(owner + "-" + repo)}
}

func projectSlug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if len(out) > 40 {
		out = strings.TrimRight(out[:40], "-")
	}
	if out == "" {
		out = "repo"
	}
	return out
}
