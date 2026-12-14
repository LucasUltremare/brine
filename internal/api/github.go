package api

import (
	"context"
	"errors"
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

// listGitHubRepos: GET /api/v1/github/repos[?refresh=1]
func (s *Server) listGitHubRepos(w http.ResponseWriter, r *http.Request) {
	if !s.needGitHub(w) {
		return
	}
	rs, err := s.GitHub.List(r.Context(), r.URL.Query().Get("refresh") == "1")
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
		out = append(out, githubRepo{Repo: x, Project: byPath[s.GitHub.Path(x.FullName)]})
	}
	writeJSON(w, 200, map[string]any{"repos": out})
}

// cloneGitHubRepo: POST /api/v1/github/clone {"repo": "owner/name"} clones the
// repository (once) and makes it a project; the answer is that project.
func (s *Server) cloneGitHubRepo(w http.ResponseWriter, r *http.Request) {
	if !s.needGitHub(w) {
		return
	}
	var req struct {
		Repo string `json:"repo"`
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
	path, err := s.GitHub.Clone(ctx, req.Repo)
	if err != nil {
		githubErr(w, err)
		return
	}
	if p, ok := s.projectAt(ctx, path); ok {
		writeJSON(w, 200, p)
		return
	}
	var p store.Project
	for _, name := range orch.ProjectNames(req.Repo) {
		if p, err = s.M.AddProject(ctx, path, name); !errors.Is(err, session.ErrConflict) {
			break
		}
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.log("project cloned from GitHub", "repo", req.Repo, "project", p.Name, "by", IdentityFrom(r.Context()).Name)
	s.auditUser(ctx, who(r), "clone_github_repo", p.Name, req.Repo, "ok")
	writeJSON(w, 201, p)
}
