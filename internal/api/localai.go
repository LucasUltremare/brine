package api

import (
	"errors"
	"net/http"

	"github.com/LucasUltremare/brine/internal/localai"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// Local AI (beta): models run by Ollama on this computer (internal/localai).
// Reading is open to view-only devices; every change is audited.
func (s *Server) localAIRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/local-ai", s.getLocalAI)
	mux.HandleFunc("POST /api/v1/local-ai/models", s.pullLocalModel)
	mux.HandleFunc("DELETE /api/v1/local-ai/models/{name...}",
		s.auditedFunc("remove_local_model", modelTarget, s.deleteLocalModel))
	mux.HandleFunc("GET /api/v1/local-ai/pulls", s.listLocalPulls)
	mux.HandleFunc("DELETE /api/v1/local-ai/pulls/{name...}",
		s.auditedFunc("cancel_local_model_pull", modelTarget, s.cancelLocalPull))
	mux.HandleFunc("PATCH /api/v1/local-ai/settings", s.patchLocalAI)
	mux.HandleFunc("GET /api/v1/local-ai/catalog", s.localCatalog)
	// An estimate changes nothing, so view-only devices may ask too.
	mux.HandleFunc("POST /api/v1/local-ai/fit", s.localFit)
	// The models a local session can run (new-session dialog, chat).
	mux.HandleFunc("GET /api/v1/local-ai/session-models", s.localSessionModels)
	// Other runtimes (beta): an OpenAI-compatible server, listed only.
	mux.HandleFunc("GET /api/v1/local-ai/other", s.getLocalOther)
	mux.HandleFunc("PATCH /api/v1/local-ai/other", s.patchLocalOther)
}

func (s *Server) getLocalOther(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	writeJSON(w, 200, s.LocalAI.OtherRuntime(r.Context()))
}

// patchLocalOther: PATCH {"url": "..."} sets the OpenAI-compatible server
// ("" removes it).
func (s *Server) patchLocalOther(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	got, err := s.LocalAI.SetOpenAIURL(r.Context(), req.URL)
	outcome, url := "ok", got
	if err != nil {
		outcome, url = "failed: "+err.Error(), req.URL
	}
	s.auditUser(r.Context(), who(r), "set_local_ai_other", "", "url="+url, outcome)
	if err != nil {
		localAIErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"url": got})
}

// localSessionModels lists the installed models with whether they can call
// tools, and whether local sessions can start at all.
func (s *Server) localSessionModels(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	out := map[string]any{"enabled": s.M.LocalEnabled(), "context": localai.SessionContext, "models": []localai.SessionModel{}}
	if errors.Is(s.M.LocalReady(), session.ErrLocalLoopback) {
		out["blocked"] = "loopback"
	}
	ms, err := s.LocalAI.SessionModels(r.Context())
	if err != nil {
		out["error"] = err.Error()
	} else {
		out["models"] = ms
	}
	writeJSON(w, 200, out)
}

func modelTarget(r *http.Request) string { return r.PathValue("name") }

var errLocalAIMissing = errors.Join(session.ErrConflict, errors.New("local AI is not available"))

func (s *Server) localAIReady(w http.ResponseWriter) bool {
	if s.LocalAI == nil {
		writeErr(w, errLocalAIMissing)
		return false
	}
	return true
}

// localAIErr gives the package's errors their HTTP status.
func localAIErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, localai.ErrInput):
		err = errors.Join(session.ErrBadRequest, err)
	case errors.Is(err, localai.ErrNotFound):
		err = errors.Join(store.ErrNotFound, err)
	case errors.Is(err, localai.ErrUnavailable):
		err = errors.Join(session.ErrConflict, err)
	case errors.Is(err, localai.ErrFull):
		err = errors.Join(session.ErrLimit, err)
	}
	writeErr(w, err)
}

func (s *Server) getLocalAI(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	writeJSON(w, 200, s.LocalAI.Status(r.Context()))
}

func (s *Server) listLocalPulls(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	writeJSON(w, 200, s.LocalAI.Pulls())
}

// pullLocalModel: POST {"name": "qwen3:14b"} queues a download (202).
func (s *Server) pullLocalModel(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	p, err := s.LocalAI.StartPull(r.Context(), req.Name)
	outcome := "ok"
	if err != nil {
		outcome = "failed: " + err.Error()
	}
	target := p.Name
	if target == "" {
		target = req.Name
	}
	s.auditUser(r.Context(), who(r), "pull_local_model", target, "", outcome)
	if err != nil {
		localAIErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, p)
}

func (s *Server) deleteLocalModel(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	if err := s.LocalAI.Delete(r.Context(), r.PathValue("name")); err != nil {
		localAIErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cancelLocalPull stops a waiting or running download, or clears a finished one.
func (s *Server) cancelLocalPull(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	p, err := s.LocalAI.CancelPull(r.PathValue("name"))
	if err != nil {
		localAIErr(w, err)
		return
	}
	writeJSON(w, 200, p)
}

func (s *Server) patchLocalAI(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	var req localai.Settings
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	got, err := s.LocalAI.SetSettings(r.Context(), req)
	outcome, url := "ok", got.URL
	if err != nil {
		outcome, url = "failed: "+err.Error(), req.URL
	}
	s.auditUser(r.Context(), who(r), "set_local_ai", "", "url="+url, outcome)
	if err != nil {
		localAIErr(w, err)
		return
	}
	writeJSON(w, 200, got)
}

func (s *Server) localCatalog(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	v, err := s.LocalAI.Catalog(r.Context())
	if err != nil {
		localAIErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

// localFit: POST {"name": "..."} estimates how that model would run here.
func (s *Server) localFit(w http.ResponseWriter, r *http.Request) {
	if !s.localAIReady(w) {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	v, err := s.LocalAI.FitFor(r.Context(), req.Name)
	if err != nil {
		localAIErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}
