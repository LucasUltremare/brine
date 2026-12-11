package api

import (
	"net/http"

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
	_ = s.M.Store().SetSetting(ctx, orch.SettingDefaultPush+p.ID, "")
	if s.Orch != nil {
		s.Orch.Gate.Audit(ctx, store.AuditEntry{Actor: who(r), Action: "remove_project", Target: p.Name, Detail: p.HostPath, Outcome: "ok"})
	}
	s.log("project removed", "project", p.Name)
	w.WriteHeader(http.StatusNoContent)
}
