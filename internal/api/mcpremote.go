package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/LucasUltremare/brine/internal/mcpauth"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// CLIs on other computers, connected over OAuth (internal/mcpauth): the
// sign-ins waiting for an answer, and the computers let in. Only the owner
// and devices with full access see or answer them; Wrap already refuses
// view-only devices under /api/v1/mcp/, and these check again.

func (s *Server) remoteRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/mcp/requests", s.listMCPRequests)
	mux.HandleFunc("POST /api/v1/mcp/requests/{id}", s.answerMCPRequest)
	mux.HandleFunc("GET /api/v1/mcp/connections", s.listMCPConnections)
	mux.HandleFunc("DELETE /api/v1/mcp/connections/{id}", s.removeMCPConnection)
}

// mayApprove: the owner (this computer's browser or CLI) or a full device.
func mayApprove(w http.ResponseWriter, r *http.Request) bool {
	if IdentityFrom(r.Context()).ReadOnly {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this device can only watch"})
		return false
	}
	return true
}

func (s *Server) listMCPRequests(w http.ResponseWriter, r *http.Request) {
	if !mayApprove(w, r) {
		return
	}
	out := []mcpauth.Pending{}
	if s.Remote != nil {
		out = s.Remote.Pending()
	}
	writeJSON(w, 200, map[string]any{"requests": out})
}

func (s *Server) answerMCPRequest(w http.ResponseWriter, r *http.Request) {
	if !mayApprove(w, r) {
		return
	}
	if s.Remote == nil {
		writeErr(w, store.ErrNotFound)
		return
	}
	var req struct {
		// Number is the one the person picked; 0 denies.
		Number int `json:"number"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.Number < 0 || req.Number > 99 {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("number must be 10 to 99, or 0 to deny")))
		return
	}
	ok, err := s.Remote.Decide(r.Context(), r.PathValue("id"), req.Number, who(r))
	if errors.Is(err, mcpauth.ErrGone) {
		err = errors.Join(store.ErrNotFound, err)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"approved": ok})
}

func (s *Server) listMCPConnections(w http.ResponseWriter, r *http.Request) {
	if !mayApprove(w, r) {
		return
	}
	if s.Remote == nil {
		writeJSON(w, 200, map[string]any{"enabled": false, "connections": []store.MCPGrant{}})
		return
	}
	cs, err := s.Remote.Connections(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"enabled": true, "connections": cs})
}

func (s *Server) removeMCPConnection(w http.ResponseWriter, r *http.Request) {
	if !mayApprove(w, r) {
		return
	}
	id := r.PathValue("id")
	if s.Remote == nil || !strings.HasPrefix(id, "m-") {
		writeErr(w, store.ErrNotFound)
		return
	}
	if err := s.Remote.Revoke(r.Context(), id, who(r)); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
