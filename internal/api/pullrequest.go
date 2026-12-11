package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// sessionPR: GET /api/v1/sessions/{id}/pr[?draft=1] is the pull request
// already opened from the session (if any); with draft=1 also a suggested
// title and body.
func (s *Server) sessionPR(w http.ResponseWriter, r *http.Request) {
	x, err := s.M.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := map[string]any{"url": s.M.PRURL(r.Context(), x.ID)}
	if r.URL.Query().Get("draft") == "1" {
		d, err := s.M.PRDraft(r.Context(), x.ID)
		if err != nil {
			writeErr(w, err)
			return
		}
		out["title"], out["body"] = d.Title, d.Body
	}
	writeJSON(w, 200, out)
}

// openPR: POST /api/v1/sessions/{id}/pr {"title","body","draft"} pushes the
// session's branch and opens a pull request for it.
func (s *Server) openPR(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) || s.Orch.Publisher == nil {
		if s.Orch != nil {
			writeErr(w, errors.Join(session.ErrConflict, errors.New("publishing is not available")))
		}
		return
	}
	var req struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Draft bool   `json:"draft"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" || len(req.Title) > 256 || strings.ContainsAny(req.Title, "\r\n\x00") {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("give the pull request a short one-line title")))
		return
	}
	ctx := r.Context()
	x, err := s.M.Get(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	pub := s.Orch.Publisher
	audit := func(detail, outcome string) {
		s.Orch.Gate.Audit(ctx, store.AuditEntry{Actor: who(r), Action: "open_pr", Target: x.Name, Detail: detail, Outcome: outcome})
	}
	plan, err := pub.Plan(ctx, x, "")
	if err != nil {
		audit(x.Branch, "failed: "+err.Error())
		writeErr(w, errors.Join(session.ErrBadRequest, err))
		return
	}
	detail := x.Branch + " on " + plan.Repo
	if _, err := pub.Push(ctx, x, plan); err != nil {
		audit(detail, "failed: "+err.Error())
		writeErr(w, errors.Join(session.ErrConflict, err))
		return
	}
	url, err := pub.OpenPR(ctx, x, plan, orch.PROptions{Title: req.Title, Body: req.Body, Draft: req.Draft})
	if err != nil {
		audit(detail, "failed: "+err.Error())
		writeErr(w, errors.Join(session.ErrConflict, err))
		return
	}
	_ = s.M.SetPRURL(ctx, x.ID, url)
	audit(detail+" → "+url, "ok")
	writeJSON(w, 200, map[string]string{"url": url})
}
