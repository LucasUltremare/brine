package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/store"
)

// renameProject: PATCH /api/v1/projects/{id} {"name": "..."}
func (s *Server) renameProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	p, err := s.M.RenameProject(r.Context(), r.PathValue("id"), req.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, p)
}

// updateProject: POST /api/v1/projects/{id}/update brings the project's
// folder up to its remote. 409 says why it could not; with "diverged" when
// the folder has commits of its own, and then {"diverged": "merge"} or
// {"diverged": "remote"} in the request picks what to do.
func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	if !s.needGitHub(w) {
		return
	}
	var req struct {
		Diverged string `json:"diverged"`
	}
	if err := decode(r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, err)
		return
	}
	if !slices.Contains([]string{orch.DivergedAsk, orch.DivergedMerge, orch.DivergedRemote}, req.Diverged) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `diverged is "merge" or "remote"`})
		return
	}
	// A client going away must not stop git halfway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 16*time.Minute)
	defer cancel()
	p, err := s.M.Store().Project(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	u, err := s.GitHub.UpdateProject(ctx, p.ID, p.HostPath, req.Diverged)
	if err != nil {
		s.auditUser(ctx, who(r), "update_project", p.Name, "", "error")
		// Either way the message is for the person: say it as it is.
		code := http.StatusBadGateway
		if errors.Is(err, orch.ErrCannotUpdate) || errors.Is(err, orch.ErrNotSignedIn) {
			code = http.StatusConflict
		}
		out := map[string]any{"error": err.Error()}
		var d *orch.DivergedError
		if errors.As(err, &d) {
			out["diverged"] = d
		}
		writeJSON(w, code, out)
		return
	}
	if s.Watch != nil {
		s.Watch.Updated(p.ID)
	}
	s.log("project updated from its remote", "project", p.Name, "commits", u.Commits)
	s.auditUser(ctx, who(r), "update_project", p.Name, strings.TrimSpace(u.Branch+" +"+strconv.Itoa(u.Commits)+" "+u.Backup), "ok")
	writeJSON(w, 200, u)
}

// removeProject: DELETE /api/v1/projects/{id} forgets a project with no
// sessions left. Its folder on disk stays.
func (s *Server) removeProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.M.Store().Project(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.M.RemoveProject(ctx, p.ID); err != nil {
		writeErr(w, err)
		return
	}
	// "Also forget what Brine remembers about it?" (default no).
	if r.URL.Query().Get("forget_memory") == "true" {
		if st, err := s.Memory.Store(ctx); err == nil && st != nil {
			if _, err := st.ForgetProject(ctx, p.ID, who(r)); err != nil {
				s.log("forgetting the project's memory failed", "project", p.Name, "err", err)
			}
		}
	}
	_ = s.M.Store().SetSetting(ctx, orch.SettingDefaultPush+p.ID, "")
	if s.Tasks != nil {
		_ = s.Tasks.SetPushDefault(ctx, p.ID, false)
	}
	if s.Accounts != nil {
		_ = s.Accounts.SetGitHubProject(ctx, p.ID, "")
	}
	if s.Orch != nil {
		s.Orch.Gate.Audit(ctx, store.AuditEntry{Actor: who(r), Action: "remove_project", Target: p.Name, Detail: p.HostPath, Outcome: "ok"})
	}
	s.log("project removed", "project", p.Name)
	w.WriteHeader(http.StatusNoContent)
}
