package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// githubRepo is a repository with the project already made from it, if any.
type githubRepo struct {
	orch.Repo
	Project string `json:"project,omitempty"`
	// Account is the GitHub account it was listed with, when one was asked for.
	Account string `json:"account,omitempty"`
}

func (s *Server) needGitHub(w http.ResponseWriter) bool {
	if s.GitHub == nil {
		writeErr(w, errors.Join(session.ErrConflict, errors.New("GitHub repositories are not available")))
		return false
	}
	return true
}

func githubErr(w http.ResponseWriter, err error) {
	if errors.Is(err, orch.ErrNotSignedIn) {
		err = errors.Join(session.ErrConflict, err)
	}
	writeErr(w, err)
}

// projectAt finds the project whose folder is path.
func (s *Server) projectAt(ctx context.Context, path string) (store.Project, bool) {
	ps, err := s.M.Projects(ctx)
	if err != nil {
		return store.Project{}, false
	}
	for _, p := range ps {
		if p.HostPath == path {
			return p, true
		}
	}
	return store.Project{}, false
}

// listGitHubRepos: GET /api/v1/github/repos[?account=ID][&refresh=1]
func (s *Server) listGitHubRepos(w http.ResponseWriter, r *http.Request) {
	if !s.needGitHub(w) {
		return
	}
	account := r.URL.Query().Get("account")
	rs, err := s.GitHub.List(r.Context(), account, r.URL.Query().Get("refresh") == "1")
	if err != nil {
		githubErr(w, err)
		return
	}
	ps, _ := s.M.Projects(r.Context())
	byPath := map[string]string{}
	for _, p := range ps {
		byPath[p.HostPath] = p.Name
	}
	out := make([]githubRepo, 0, len(rs))
	for _, x := range rs {
		out = append(out, githubRepo{Repo: x, Project: byPath[s.GitHub.Path(x.FullName)], Account: account})
	}
	writeJSON(w, 200, map[string]any{"repos": out})
}

// cloneGitHubRepo: POST /api/v1/github/clone {"repo": "owner/name",
// "account": ID} clones the repository (once) and makes it a project, which
// goes on using that account; the answer is that project.
func (s *Server) cloneGitHubRepo(w http.ResponseWriter, r *http.Request) {
	if !s.needGitHub(w) {
		return
	}
	var req struct {
		Repo    string `json:"repo"`
		Account string `json:"account"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if !orch.ValidRepo(req.Repo) {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("send {\"repo\": \"owner/name\"}")))
		return
	}
	// A large repository takes a while; a client going away must not leave a
	// half-made project.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 11*time.Minute)
	defer cancel()
	p, made, err := s.cloneProject(ctx, req.Account, req.Repo)
	if err != nil {
		githubErr(w, err)
		return
	}
	if !made {
		writeJSON(w, 200, p)
		return
	}
	s.log("project cloned from GitHub", "repo", req.Repo, "project", p.Name, "by", IdentityFrom(r.Context()).Name)
	s.auditUser(ctx, who(r), "clone_github_repo", p.Name, req.Repo, "ok")
	writeJSON(w, 201, p)
}

// cloneProject clones full (once) and finds or makes its project, which goes
// on using account; made says which.
func (s *Server) cloneProject(ctx context.Context, account, full string) (p store.Project, made bool, err error) {
	path, err := s.GitHub.Clone(ctx, account, full)
	if err != nil {
		return p, false, err
	}
	if p, ok := s.projectAt(ctx, path); ok {
		return p, false, nil
	}
	for _, name := range orch.ProjectNames(full) {
		if p, err = s.M.AddProject(ctx, path, name); !errors.Is(err, session.ErrConflict) {
			break
		}
	}
	if err != nil {
		return p, false, err
	}
	if account != "" && s.Accounts != nil && len(s.Accounts.GitHubAccounts(ctx)) > 1 {
		if err := s.Accounts.SetGitHubProject(ctx, p.ID, account); err != nil {
			s.log("the project's GitHub account was not saved", "project", p.Name, "err", err)
		}
		s.publishAccounts(ctx)
	}
	return p, true, nil
}

// listGitHubOwners: GET /api/v1/github/owners[?account=ID] lists who a new
// repository can belong to: the account, then its organizations.
func (s *Server) listGitHubOwners(w http.ResponseWriter, r *http.Request) {
	if !s.needGitHub(w) {
		return
	}
	owners, err := s.GitHub.Owners(r.Context(), r.URL.Query().Get("account"))
	if err != nil {
		githubErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"owners": owners})
}

// createGitHubRepo: POST /api/v1/github/repos {"name", "owner",
// "description", "private", "account"} creates a repository on GitHub, clones
// it and makes it a project. It is private unless "private" is false, and the
// account's own unless "owner" names an organization.
func (s *Server) createGitHubRepo(w http.ResponseWriter, r *http.Request) {
	if !s.needGitHub(w) {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Owner       string `json:"owner"`
		Description string `json:"description"`
		Private     *bool  `json:"private"`
		Account     string `json:"account"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	n := orch.NewRepo{Owner: req.Owner, Name: req.Name, Description: req.Description, Private: req.Private == nil || *req.Private}
	// The messages are for the person: say them as they are.
	fail := func(code int, err error) { writeJSON(w, code, map[string]string{"error": err.Error()}) }
	if err := n.Check(); err != nil {
		fail(http.StatusBadRequest, err)
		return
	}
	// A client going away must not leave a repository without its project.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Minute)
	defer cancel()
	repo, err := s.GitHub.Create(ctx, req.Account, n)
	if err != nil {
		s.auditUser(ctx, who(r), "create_github_repo", req.Name, req.Owner, "error")
		fail(http.StatusConflict, err)
		return
	}
	visibility := "public"
	if repo.Private {
		visibility = "private"
	}
	s.log("repository created on GitHub", "repo", repo.FullName, "visibility", visibility, "by", IdentityFrom(r.Context()).Name)
	s.auditUser(ctx, who(r), "create_github_repo", repo.FullName, visibility, "ok")
	p, _, err := s.cloneProject(ctx, req.Account, repo.FullName)
	if err != nil {
		fail(http.StatusConflict, fmt.Errorf("%s was created on GitHub, but it is not a project yet: %w. "+
			"Pick it from your GitHub repositories to try again", repo.FullName, err))
		return
	}
	writeJSON(w, 201, map[string]any{"project": p, "repo": githubRepo{Repo: repo, Project: p.Name, Account: req.Account}})
}

// nameGitHub asks GitHub who the accounts with no user name yet are. It runs
// after a sign-in closed; the name arrives as an accounts.changed event.
func (s *Server) nameGitHub() {
	if s.GitHub == nil || s.Accounts == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	changed := false
	for _, a := range s.Accounts.GitHubAccounts(ctx) {
		if a.Login != "" {
			continue
		}
		login, err := s.GitHub.Login(ctx, a.ID)
		if err == nil {
			err = s.Accounts.SetGitHubLogin(ctx, a.ID, login)
		}
		if err != nil {
			s.log("GitHub user name not read", "account", a.ID, "err", err)
			continue
		}
		changed = true
	}
	if changed {
		s.publishAccounts(ctx)
	}
}

// putGitHubDefault: PUT /api/v1/github/default {"account": ID} picks the
// account used by projects that did not choose one.
func (s *Server) putGitHubDefault(w http.ResponseWriter, r *http.Request) {
	if !s.accountsReady(w) {
		return
	}
	var req struct {
		Account string `json:"account"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Accounts.SetGitHubDefault(r.Context(), req.Account); err != nil {
		accountErr(w, err)
		return
	}
	s.auditUser(r.Context(), who(r), "set_github_default", req.Account, "", "ok")
	s.publishAccounts(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// putProjectGitHub: PUT /api/v1/projects/{id}/github {"account": ID} picks
// the GitHub account of one project ("": the default).
func (s *Server) putProjectGitHub(w http.ResponseWriter, r *http.Request) {
	if !s.accountsReady(w) {
		return
	}
	var req struct {
		Account string `json:"account"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	p, err := s.M.Store().Project(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Accounts.SetGitHubProject(r.Context(), p.ID, req.Account); err != nil {
		accountErr(w, err)
		return
	}
	s.auditUser(r.Context(), who(r), "set_project_github", p.Name, req.Account, "ok")
	s.publishAccounts(r.Context())
	w.WriteHeader(http.StatusNoContent)
}
