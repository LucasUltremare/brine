package accounts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Several GitHub accounts. Each is a sign-in of its own, with its own folder:
// "github" (the first) and "github-<8 hex>" (the others). One is the default;
// a project can use another.

// GitHubID is the GitHub card, and its first sign-in.
const GitHubID = "github"

// maxGitHub bounds how many GitHub accounts can be connected.
const maxGitHub = 10

var (
	extraGitHubRe = regexp.MustCompile(`^github-[0-9a-f]{8}$`)
	// Letters, digits and dashes; "_" only in managed (enterprise) users.
	githubLoginRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}$`)
)

// ErrGitHubOff: GitHub is not connected.
var ErrGitHubOff = errors.New("GitHub is not connected: sign in under Settings → Accounts → GitHub")

const settingGitHubDefault = "account.github.default"

func settingGitHubProject(project string) string { return "github.project." + project }

// GitHubAccount is one connected GitHub sign-in.
type GitHubAccount struct {
	ID string `json:"id"`
	// Login is the GitHub user name ("": not known yet).
	Login       string    `json:"login,omitempty"`
	Default     bool      `json:"default"`
	ConnectedAt time.Time `json:"connected_at"`
}

// IsGitHub reports whether id is a GitHub sign-in, connected or not.
func IsGitHub(id string) bool { return id == GitHubID || extraGitHubRe.MatchString(id) }

// NewGitHubID is an id for one more GitHub sign-in. Nothing is kept until
// that sign-in finishes.
func NewGitHubID() string { return GitHubID + "-" + randomHex(4) }

// GitHubAccounts lists the connected GitHub accounts, oldest first.
func (m *Manager) GitHubAccounts(ctx context.Context) []GitHubAccount {
	ids := []string{GitHubID}
	dirs, _ := filepath.Glob(m.Dir(GitHubID + "-*"))
	for _, d := range dirs {
		if id := filepath.Base(d); extraGitHubRe.MatchString(id) {
			ids = append(ids, id)
		}
	}
	out := []GitHubAccount{}
	added := map[string]string{}
	for _, id := range ids {
		p, _ := find(id)
		if at, ok := m.signedIn(p); ok {
			out = append(out, GitHubAccount{ID: id, Login: m.setting(ctx, key(id, "login")), ConnectedAt: at})
			added[id] = m.setting(ctx, key(id, "at"))
		}
	}
	// A sign-in older than this list has no "at": it comes first.
	slices.SortStableFunc(out, func(a, b GitHubAccount) int { return strings.Compare(added[a.ID], added[b.ID]) })
	if len(out) > 0 {
		def := m.setting(ctx, settingGitHubDefault)
		i := slices.IndexFunc(out, func(a GitHubAccount) bool { return a.ID == def })
		out[max(i, 0)].Default = true
	}
	return out
}

// GitHubDir is the sign-in folder to use: account's, or with "" the one
// project uses (its own choice, else the default account). A project whose
// account was disconnected gets an error, never another account: its work
// must not go out under the wrong name.
func (m *Manager) GitHubDir(ctx context.Context, project, account string) (string, error) {
	list := m.GitHubAccounts(ctx)
	has := func(id string) bool {
		return slices.ContainsFunc(list, func(a GitHubAccount) bool { return a.ID == id })
	}
	if account != "" {
		if !has(account) {
			return "", ErrGitHubOff
		}
		return m.Dir(account), nil
	}
	if project != "" {
		id, _, err := m.cfg.Store.Setting(ctx, settingGitHubProject(project))
		if err != nil {
			return "", err
		}
		if id != "" {
			if !has(id) {
				return "", fmt.Errorf("%w, or choose another account in the project's settings (the one it uses was disconnected)", ErrGitHubOff)
			}
			return m.Dir(id), nil
		}
	}
	for _, a := range list {
		if a.Default {
			return m.Dir(a.ID), nil
		}
	}
	return "", ErrGitHubOff
}

// SetGitHubDefault makes a connected account the one used by projects that
// did not choose.
func (m *Manager) SetGitHubDefault(ctx context.Context, id string) error {
	if err := m.needGitHub(ctx, id); err != nil {
		return err
	}
	return m.cfg.Store.SetSetting(ctx, settingGitHubDefault, id)
}

// SetGitHubProject chooses the account a project uses ("": the default).
func (m *Manager) SetGitHubProject(ctx context.Context, project, id string) error {
	if id != "" {
		if err := m.needGitHub(ctx, id); err != nil {
			return err
		}
	}
	return m.cfg.Store.SetSetting(ctx, settingGitHubProject(project), id)
}

// SetGitHubLogin records an account's user name.
func (m *Manager) SetGitHubLogin(ctx context.Context, id, login string) error {
	if !githubLoginRe.MatchString(login) {
		return fmt.Errorf("%w: not a GitHub user name", ErrInput)
	}
	if err := m.needGitHub(ctx, id); err != nil {
		return err
	}
	return m.cfg.Store.SetSetting(ctx, key(id, "login"), login)
}

func (m *Manager) needGitHub(ctx context.Context, id string) error {
	if slices.ContainsFunc(m.GitHubAccounts(ctx), func(a GitHubAccount) bool { return a.ID == id }) {
		return nil
	}
	return fmt.Errorf("%w: that GitHub account is not connected", ErrNotFound)
}

// githubProjects are the projects that chose an account.
func (m *Manager) githubProjects(ctx context.Context) map[string]string {
	ps, err := m.cfg.Store.Projects(ctx)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, p := range ps {
		if id := m.setting(ctx, settingGitHubProject(p.ID)); id != "" {
			out[p.ID] = id
		}
	}
	return out
}

// githubEnded tidies up after a GitHub sign-in closed: a finished one is
// dated (its user name may have changed), and an extra one that was given up
// leaves nothing behind.
func (m *Manager) githubEnded(ctx context.Context, p provider) {
	if _, ok := m.signedIn(p); !ok {
		if p.id != GitHubID {
			_ = os.RemoveAll(m.Dir(p.id))
		}
		return
	}
	_ = m.cfg.Store.SetSetting(ctx, key(p.id, "login"), "")
	if m.setting(ctx, key(p.id, "at")) == "" {
		_ = m.cfg.Store.SetSetting(ctx, key(p.id, "at"), time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z"))
	}
}
