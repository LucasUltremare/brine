package orch

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/LucasUltremare/brine/internal/accounts"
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
	// GitHub finds the sign-in folder to use (Settings → Accounts).
	GitHub GitHubDir
	// Dir is where clones go: Dir/owner/repo.
	Dir string

	mu       sync.Mutex
	cache    map[string]repoCache // by sign-in folder
	cloning  map[string]bool
	updating map[string]bool // project folders being updated (refresh.go)

	testRemote *env.Mount // tests: a local repository in GitHub's place
}

type repoCache struct {
	repos []Repo
	at    time.Time
}

// GitHubDir finds the folder of a GitHub sign-in: account's, or with "" the
// one project uses (its choice, else the default account). The error is
// ErrNotSignedIn, possibly with more to say. It is
// accounts.Manager.GitHubDir.
type GitHubDir func(ctx context.Context, project, account string) (string, error)

func (f GitHubDir) dir(ctx context.Context, project, account string) (string, error) {
	if f == nil {
		return "", ErrNotSignedIn
	}
	return f(ctx, project, account)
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
var ErrNotSignedIn = accounts.ErrGitHubOff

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

// repoJQ keeps a Repo's fields of GitHub's answer.
const repoJQ = `{full_name, description, private, fork, archived, default_branch, pushed_at}`

// cloned reports whether full has a clone here.
func (g *GitHubRepos) cloned(full string) bool {
	fi, err := os.Stat(filepath.Join(g.Path(full), ".git"))
	return err == nil && fi.IsDir()
}

// listCmd prints one JSON object per repository: owned, shared with the user
// and in their organizations, most recently pushed first.
var listCmd = []string{"gh", "api", "--paginate",
	"--jq", ".[] | " + repoJQ,
	"user/repos?per_page=100&sort=pushed&affiliation=owner,collaborator,organization_member"}

// List returns the repositories an account ("": the default) can reach,
// cached for a minute unless refresh.
func (g *GitHubRepos) List(ctx context.Context, account string, refresh bool) ([]Repo, error) {
	dir, err := g.GitHub.dir(ctx, "", account)
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	c, ok := g.cache[dir]
	g.mu.Unlock()
	if ok && !refresh && time.Since(c.at) < repoCacheFor {
		return c.repos, nil
	}
	r, err := g.run(ctx, dir, nil, listCmd, 2*time.Minute)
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
	if g.cache == nil {
		g.cache = map[string]repoCache{}
	}
	g.cache[dir] = repoCache{repos: rs, at: time.Now()}
	g.mu.Unlock()
	return rs, nil
}

// Login asks GitHub for an account's user name, and forgets the list cached
// for it: the sign-in may be someone else's now.
func (g *GitHubRepos) Login(ctx context.Context, account string) (string, error) {
	dir, err := g.GitHub.dir(ctx, "", account)
	if err != nil {
		return "", err
	}
	g.mu.Lock()
	delete(g.cache, dir)
	g.mu.Unlock()
	return g.login(ctx, dir)
}

// login is the user name of the sign-in in dir.
func (g *GitHubRepos) login(ctx context.Context, dir string) (string, error) {
	r, err := g.run(ctx, dir, nil, []string{"gh", "api", "--jq", ".login", "user"}, time.Minute)
	if err != nil {
		return "", err
	}
	if r.Code != 0 {
		return "", fmt.Errorf("GitHub: %s", lastLines(string(r.Stderr)+string(r.Stdout), 3))
	}
	return strings.TrimSpace(string(r.Stdout)), nil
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

// Clone clones full (owner/repo) into Path(full) with an account ("": the
// default) and returns that path. An existing clone is returned as it is.
func (g *GitHubRepos) Clone(ctx context.Context, account, full string) (string, error) {
	if !ValidRepo(full) {
		return "", fmt.Errorf("%q is not an owner/repository name", full)
	}
	login, err := g.GitHub.dir(ctx, "", account)
	if err != nil {
		return "", err
	}
	dest := g.Path(full)
	if g.cloned(full) {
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
	r, err := g.run(ctx, login, []env.Mount{{Source: dest, Target: env.Workdir}},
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

// run executes argv in a fresh container with the GitHub sign-in in the
// folder login mounted.
func (g *GitHubRepos) run(ctx context.Context, login string, mounts []env.Mount, argv []string, timeout time.Duration) (execx.Result, error) {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "brine-l-" + hex.EncodeToString(b)
	mounts = append(mounts, env.Mount{Source: login, Target: "/home/brine/.config/gh"})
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
