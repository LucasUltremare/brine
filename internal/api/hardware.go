package api

import (
	"errors"
	"net/http"

	"github.com/LucasUltremare/brine/internal/session"
)

// hardwareRoutes serve the hardware report for local AI (beta). It only
// reads, so view-only devices may call it.
func (s *Server) hardwareRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/local-ai/hardware", s.getHardware)
}

var errHardwareMissing = errors.Join(session.ErrConflict, errors.New("hardware detection is not available"))

// getHardware returns the cached report; ?refresh=1 detects again.
func (s *Server) getHardware(w http.ResponseWriter, r *http.Request) {
	if s.Hardware == nil {
		writeErr(w, errHardwareMissing)
		return
	}
	writeJSON(w, 200, s.Hardware.Get(r.Context(), r.URL.Query().Get("refresh") == "1"))
}
