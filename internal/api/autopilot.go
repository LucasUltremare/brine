package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// planErr maps the store's refusals to 400.
func planErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrInvalid) {
		err = errors.Join(session.ErrBadRequest, err)
	}
	writeErr(w, err)
}

// getPlan: GET /api/v1/plan → the active plan ({"plan": null} when none).
func (s *Server) getPlan(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	p, err := s.Orch.Plan(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"plan": p})
}

// putPlan: PUT /api/v1/plan {"title", "steps": [{"text","session","state","note","was"}]}
// replaces the plan (Paste and Edit). The user needs no approval.
func (s *Server) putPlan(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	var req struct {
		Title string        `json:"title"`
		Steps []orch.StepIn `json:"steps"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	ctx := r.Context()
	p, err := s.Orch.SetPlan(ctx, req.Title, req.Steps)
	if err != nil {
		planErr(w, err)
		return
	}
	s.Orch.Gate.Audit(ctx, store.AuditEntry{Actor: who(r), Action: "set_plan", Target: "plan", Kind: store.KindPlan,
		Detail: fmt.Sprintf("%q, %d steps", p.Title, len(p.Steps)), Outcome: "ok"})
	writeJSON(w, 200, map[string]any{"plan": p})
}

// patchStep: PATCH /api/v1/plan/steps/{n} {"state","session","note"} marks one step.
func (s *Server) patchStep(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("bad step number")))
		return
	}
	var req struct {
		State   *string `json:"state"`
		Session *string `json:"session"`
		Note    *string `json:"note"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	st, err := s.Orch.MarkStep(r.Context(), who(r), n, store.StepChange{State: req.State, Session: req.Session, Note: req.Note})
	if err != nil {
		planErr(w, err)
		return
	}
	writeJSON(w, 200, st)
}

// deletePlan: DELETE /api/v1/plan leaves no plan.
func (s *Server) deletePlan(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	if err := s.Orch.ClearPlan(r.Context(), who(r)); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// getDigest: GET /api/v1/agent/digest → "While you were away".
func (s *Server) getDigest(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	d, err := s.Orch.Digest(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	// A view-only device sees what happened, not the Undo it cannot use.
	if IdentityFrom(r.Context()).ReadOnly {
		for i := range d.Activity {
			d.Activity[i].Undo = false
		}
	}
	writeJSON(w, 200, d)
}

// undoAnswer: POST /api/v1/audit/{id}/undo restores a session's files to
// before an automatic answer.
func (s *Server) undoAnswer(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("bad entry id")))
		return
	}
	u, err := s.Orch.Undo(r.Context(), id, who(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, u)
}
