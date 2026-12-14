package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/LucasUltremare/brine/internal/store"
)

// auditUser records an action a person took (in the web UI, the desktop
// app or the CLI), with the device it came from, like the agent's actions.
// It never records request bodies: some carry secrets.
func (s *Server) auditUser(ctx context.Context, by, action, target, detail, outcome string) {
	e := store.AuditEntry{Actor: by, Action: action, Target: target, Detail: detail, Outcome: outcome}
	if s.Orch != nil {
		s.Orch.Gate.Audit(ctx, e)
		return
	}
	if s.M != nil {
		_, _ = s.M.Store().AddAudit(context.WithoutCancel(ctx), e)
	}
}

// auditedFunc wraps a handler that changes state so every call ends in the
// audit log with its outcome. target names what it acted on, read before
// the handler runs (a purged session has no name afterwards); detail lists
// the query parameters that change what the call does.
func (s *Server) auditedFunc(action string, target func(*http.Request) string, h http.HandlerFunc, detail ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t := ""
		if target != nil {
			t = target(r)
		}
		var d []string
		for _, k := range detail {
			if v := r.URL.Query().Get(k); v != "" {
				d = append(d, k+"="+v)
			}
		}
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		h(rec, r)
		outcome := "ok"
		if rec.code >= 400 {
			outcome = "failed (HTTP " + strconv.Itoa(rec.code) + ")"
		}
		s.auditUser(r.Context(), who(r), action, t, strings.Join(d, " "), outcome)
	}
}

// sessionTarget names the session in the path: its name, or the raw value
// when it does not resolve.
func (s *Server) sessionTarget(r *http.Request) string {
	v := r.PathValue("id")
	if x, err := s.M.Get(r.Context(), v); err == nil {
		return x.Name
	}
	return v
}

func pathID(r *http.Request) string { return r.PathValue("id") }

type statusRecorder struct {
	http.ResponseWriter
	code    int
	written bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.written {
		r.code, r.written = code, true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	r.written = true
	return r.ResponseWriter.Write(b)
}
