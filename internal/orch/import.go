package orch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/store"
)

// ImportSource is a branch to bring into a session's clone.
type ImportSource struct {
	// Name is what the session sees it as: from/<Name>.
	Name string
	// Clone is the session clone holding the branch ("": it is on GitHub).
	Clone  string
	Branch string
}

// Imported says what an import found on GitHub.
type Imported struct {
	// Default is the default branch, brought in as github/<Default>.
	Default string
	// Tags are the repository's v* tags.
	Tags []string
}

// importScript runs in a container of its own, like a push: session clones
// are untrusted and only read, over git's own transport. $1 URL, $2 the
// default branch, $3 extra safe.directory (or ""), then for each source its
// name, its folder ("-": on GitHub) and its branch. The result is a bundle in
// the session's home, mounted at /out.
const importScript = `set -eu
url=$1 def=$2
[ -n "$3" ] && git config --global --add safe.directory "$3"
shift 3
git init -q --bare /tmp/import
cd /tmp/import
remote() { git -c credential.helper= -c 'credential.https://github.com.helper=!gh auth git-credential' "$@"; }
remote fetch -q --no-tags "$url" "refs/heads/$def:refs/remotes/github/$def" || { echo "brine-import: missing $def"; exit 3; }
remote ls-remote --tags --refs "$url" 'v*' > /tmp/tags || { echo "brine-import: missing the tags"; exit 3; }
sed 's|.*refs/tags/|brine-tag: |' /tmp/tags
while [ $# -gt 0 ]; do
  if [ "$2" = - ]; then
    remote fetch -q --no-tags "$url" "refs/heads/$3:refs/remotes/from/$1" || { echo "brine-import: missing $1"; exit 3; }
  else
    git fetch -q --no-tags "file://$2" "refs/heads/$3:refs/remotes/from/$1" || { echo "brine-import: missing $1"; exit 3; }
  fi
  shift 3
done
mkdir -p /out/.brine
git bundle create -q /out/.brine/import.bundle --all
`

// Import fetches the default branch from GitHub, and the sources, into a
// bundle in the session's home; the session's own container takes it from
// there (session.ApplyImport). The session never sees the GitHub sign-in.
func (p *Publisher) Import(ctx context.Context, x store.Session, sources []ImportSource) (Imported, error) {
	var got Imported
	if p.Remote == nil && (p.SignedIn == nil || !p.SignedIn(ctx)) {
		return got, errors.New("GitHub is not connected: sign in under Settings → Accounts → GitHub")
	}
	plan, err := p.Plan(ctx, x, "")
	if err != nil {
		return got, err
	}
	if plan.Default == "" {
		return got, errors.New("the project's default branch is unknown (no origin/HEAD)")
	}
	got.Default = plan.Default
	safe := ""
	if len(p.SafeDirs) > 0 {
		safe = p.SafeDirs[0]
	}
	mounts := []env.Mount{{Source: filepath.Join(filepath.Dir(x.ClonePath), "home"), Target: "/out"}}
	argv := []string{"sh", "-c", importScript, "sh", plan.Repo, plan.Default, safe}
	for i, s := range sources {
		if !validBranch(s.Name) || !validBranch(s.Branch) {
			return got, fmt.Errorf("bad branch name %q", s.Branch)
		}
		dir := "-"
		if s.Clone != "" {
			dir = "/src/" + strconv.Itoa(i)
			mounts = append(mounts, env.Mount{Source: s.Clone, Target: dir, ReadOnly: true})
		}
		argv = append(argv, s.Name, dir, s.Branch)
	}
	if p.GitHubDir != "" {
		mounts = append(mounts, env.Mount{Source: p.GitHubDir, Target: "/home/brine/.config/gh"})
	}
	if plan.mount != nil {
		mounts = append(mounts, *plan.mount)
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "brine-l-" + hex.EncodeToString(b)
	if err := p.Backend.Create(ctx, env.Spec{
		Name: name, Image: p.Image, Hostname: "brine-import",
		Labels:    map[string]string{env.LabelLogin: "publish", env.LabelInstance: p.Instance},
		Mounts:    mounts,
		Env:       map[string]string{"TERM": "dumb"},
		Limits:    env.Limits{CPUs: 1, MemoryMB: 1024, PIDs: 256},
		Cmd:       []string{"brine-launch", "init"},
		HomeTmpfs: true,
	}); err != nil {
		return got, fmt.Errorf("import container: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = p.Backend.Remove(cctx, name)
	}()
	r, err := p.Backend.Exec(ctx, name, argv, env.ExecOpts{Timeout: 3 * time.Minute})
	if err != nil {
		return got, err
	}
	missing := ""
	for _, l := range strings.Split(string(r.Stdout), "\n") {
		if t, ok := strings.CutPrefix(l, "brine-tag: "); ok {
			got.Tags = append(got.Tags, strings.TrimSpace(t))
		} else if m, ok := strings.CutPrefix(l, "brine-import: missing "); ok {
			missing = m
		}
	}
	if r.Code != 0 {
		why := lastLines(strings.TrimSpace(string(r.Stderr)), 2)
		if missing != "" {
			return got, fmt.Errorf("could not read %s: %s", missing, why)
		}
		return got, fmt.Errorf("bringing the branches in: %s", why)
	}
	return got, nil
}

var versionRe = regexp.MustCompile(`^v(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

// ValidRelease reports whether s names a release: a version tag (v1.2.3) or
// the step from the latest one (patch, minor, major).
func ValidRelease(s string) bool {
	return s == "patch" || s == "minor" || s == "major" || versionRe.MatchString(s)
}

// NextRelease turns what was asked for into a tag, given the existing ones.
func NextRelease(want string, tags []string) (string, error) {
	if versionRe.MatchString(want) {
		if slices.Contains(tags, want) {
			return "", fmt.Errorf("the release %s already exists", want)
		}
		return want, nil
	}
	last := []int{0, 0, 0}
	for _, t := range tags {
		m := versionRe.FindStringSubmatch(t)
		if m == nil {
			continue
		}
		v := make([]int, 3)
		for i := range v {
			v[i], _ = strconv.Atoi(m[i+1])
		}
		if slices.Compare(v, last) > 0 {
			last = v
		}
	}
	switch want {
	case "patch":
		last = []int{last[0], last[1], last[2] + 1}
	case "minor":
		last = []int{last[0], last[1] + 1, 0}
	case "major":
		last = []int{last[0] + 1, 0, 0}
	default:
		return "", fmt.Errorf("bad release %q", want)
	}
	return fmt.Sprintf("v%d.%d.%d", last[0], last[1], last[2]), nil
}
