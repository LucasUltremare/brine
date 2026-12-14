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
	if s.Orch != nil {
		s.Orch.Gate.Audit(ctx, store.AuditEntry{Actor: who(r), Action: "remove_project", Target: p.Name, Detail: p.HostPath, Outcome: "ok"})
	}
	s.log("project removed", "project", p.Name)
	w.WriteHeader(http.StatusNoContent)
}
