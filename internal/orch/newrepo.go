package orch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/LucasUltremare/brine/internal/execx"
)

// Creating a repository on GitHub, under one of the connected accounts or an
// organization it belongs to. It starts with a README: a session needs a
// commit to work from.

// NewRepo is a repository to create.
type NewRepo struct {
	// Owner is the account's user name or an organization ("": the account).
	Owner       string
	Name        string
	Description string
	Private     bool
}

var (
	// ErrNewRepo: what was asked for is not a repository GitHub could create.
	ErrNewRepo = errors.New("invalid repository")

	ownerRe       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}$`)
	newRepoNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
)

// maxRepoDescription is GitHub's limit.
const maxRepoDescription = 350

// Check says what is wrong with n (ErrNewRepo), before anything is created.
func (n NewRepo) Check() error {
	switch {
	case n.Owner != "" && !ownerRe.MatchString(n.Owner):
		return fmt.Errorf("%w: %q is not a GitHub user or organization name", ErrNewRepo, n.Owner)
	case !newRepoNameRe.MatchString(n.Name) || n.Name == "." || n.Name == "..":
		return fmt.Errorf("%w: a name has up to 100 letters, digits, dots, dashes and underscores", ErrNewRepo)
	case strings.HasSuffix(strings.ToLower(n.Name), ".git"), strings.HasSuffix(strings.ToLower(n.Name), ".wiki"):
		return fmt.Errorf("%w: GitHub does not take names that end in .git or .wiki", ErrNewRepo)
	case utf8.RuneCountInString(n.Description) > maxRepoDescription:
		return fmt.Errorf("%w: the description has more than %d characters", ErrNewRepo, maxRepoDescription)
	case strings.ContainsFunc(n.Description, unicode.IsControl):
		return fmt.Errorf("%w: the description has to be one line", ErrNewRepo)
	}
	return nil
}

// ownersScript prints the account's user name, then its organizations. A
// sign-in that may not list them still gets its own name.
const ownersScript = `set -eu
gh api --jq .login user
gh api --paginate --jq '.[].login' 'user/orgs?per_page=100' 2>/dev/null || true
`

// Owners are the names an account ("": the default) can create repositories
// under: itself first, then its organizations. Whether an organization lets
// its members create any is only known by trying.
func (g *GitHubRepos) Owners(ctx context.Context, account string) ([]string, error) {
	dir, err := g.GitHub.dir(ctx, "", account)
	if err != nil {
		return nil, err
	}
	r, err := g.run(ctx, dir, nil, []string{"sh", "-c", ownersScript}, time.Minute)
	if err != nil {
		return nil, err
	}
	if r.Code != 0 {
		return nil, fmt.Errorf("could not read your GitHub account: %s", ghRefusal(r))
	}
	out := []string{}
	for _, l := range strings.Split(string(r.Stdout), "\n") {
		if l = strings.TrimSpace(l); ownerRe.MatchString(l) {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("could not read your GitHub account: unexpected answer from GitHub")
	}
	return out, nil
}

// Create creates n with an account ("": the default) and returns it. The
// repository is in List right away.
func (g *GitHubRepos) Create(ctx context.Context, account string, n NewRepo) (Repo, error) {
	if err := n.Check(); err != nil {
		return Repo{}, err
	}
	dir, err := g.GitHub.dir(ctx, "", account)
	if err != nil {
		return Repo{}, err
	}
	me, err := g.login(ctx, dir)
	if err != nil {
		return Repo{}, err
	}
	if !ownerRe.MatchString(me) {
		return Repo{}, errors.New("unexpected answer from GitHub: no user name")
	}
	path := "user/repos"
	if n.Owner == "" {
		n.Owner = me
	} else if !strings.EqualFold(n.Owner, me) {
		path = "orgs/" + n.Owner + "/repos"
	}
	full := n.Owner + "/" + n.Name
	// Clone would take a folder left there (a repository of that name, since
	// deleted on GitHub) for this one.
	if g.cloned(full) {
		return Repo{}, fmt.Errorf("this computer already has a clone of a repository named %s, in %s: "+
			"choose another name, or move that folder away", full, g.Path(full))
	}
	// -f sends the text as it is (-F would read "@file").
	r, err := g.run(ctx, dir, nil, []string{"gh", "api", "--method", "POST", "--jq", repoJQ, path,
		"-f", "name=" + n.Name, "-f", "description=" + n.Description,
		"-F", "private=" + strconv.FormatBool(n.Private), "-F", "auto_init=true"}, time.Minute)
	if err != nil {
		return Repo{}, err
	}
	if r.Code != 0 {
		return Repo{}, fmt.Errorf("GitHub did not create %s: %s", full, ghRefusal(r))
	}
	rs, err := parseRepos(r.Stdout)
	if err != nil || len(rs) != 1 {
		return Repo{}, fmt.Errorf("%s was created, but GitHub's answer was not understood: look for it in the list of repositories", full)
	}
	g.mu.Lock()
	if c, ok := g.cache[dir]; ok {
		c.repos = append([]Repo{rs[0]}, c.repos...)
		g.cache[dir] = c
	}
	g.mu.Unlock()
	return rs[0], nil
}

// ghRefusal is the reason in a failed `gh api`: GitHub's answer on stdout
// when there is one, else what gh printed.
func ghRefusal(r execx.Result) string {
	var b struct {
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(r.Stdout, &b) == nil && b.Message != "" {
		out := strings.TrimRight(b.Message, ".")
		for _, e := range b.Errors {
			if e.Message != "" {
				out += ": " + e.Message
			}
		}
		return out
	}
	return lastLines(string(r.Stderr)+string(r.Stdout), 3)
}
