package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// answerSession: POST /api/v1/sessions/{id}/answer {"allow": true|false}
// replies to the permission prompt the session waits on.
func (s *Server) answerSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Allow *bool `json:"allow"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.Allow == nil {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New(`send {"allow": true} or {"allow": false}`)))
		return
	}
	x, err := s.M.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	act := s.M.Activity(x.ID) // before answering: what was allowed or denied
	if err := s.M.Answer(r.Context(), x.ID, *req.Allow); err != nil {
		writeErr(w, err)
		return
	}
	if s.Orch != nil {
		detail := strings.TrimSpace(act.Tool + " " + act.Detail)
		action := map[bool]string{true: "allow", false: "deny"}[*req.Allow]
		s.Orch.Gate.Audit(r.Context(), store.AuditEntry{Actor: who(r), Action: action, Target: x.Name, Detail: detail, Outcome: "ok"})
	}
	writeJSON(w, 200, map[string]bool{"allow": *req.Allow})
}

// sessionChanges: GET /api/v1/sessions/{id}/changes
func (s *Server) sessionChanges(w http.ResponseWriter, r *http.Request) {
	c, err := s.M.Changes(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, c)
}
