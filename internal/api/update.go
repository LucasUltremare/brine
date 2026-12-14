package api

import (
	"net/http"

	"github.com/LucasUltremare/brine/internal/update"
)

// Settings → Updates. Checking and updating are owner actions on this
// computer: view-only devices are refused by the auth layer, like any write.

func (s *Server) getUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		writeJSON(w, 200, update.State{Version: s.Version, Why: "Updates are off in this build."})
		return
	}
	writeJSON(w, 200, s.Update.State())
}

func (s *Server) checkUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "updates are off in this build"})
		return
	}
	// A failed check is part of the state (check_error), not a failed request.
	st, _ := s.Update.Check(r.Context())
	writeJSON(w, 200, st)
}

func (s *Server) applyUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "updates are off in this build"})
		return
	}
	if err := s.Update.Apply(r.Context()); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, s.Update.State())
}
