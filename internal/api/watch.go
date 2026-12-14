package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
	"github.com/LucasUltremare/brine/internal/watch"
)

// The repository watcher (internal/watch): what it saw, and "check now".
// Its switch, interval and branch patterns live in /settings {"watch": ...}.
func (s *Server) watchRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/watch", s.getWatch)
	mux.HandleFunc("POST /api/v1/watch/check", s.checkWatch)
}

var errWatchMissing = errors.Join(session.ErrConflict, errors.New("the repository watcher is not available"))

func (s *Server) getWatch(w http.ResponseWriter, r *http.Request) {
	if s.Watch == nil {
		writeErr(w, errWatchMissing)
		return
	}
	writeJSON(w, 200, s.Watch.Status(r.Context()))
}

func (s *Server) checkWatch(w http.ResponseWriter, r *http.Request) {
	if s.Watch == nil {
		writeErr(w, errWatchMissing)
		return
	}
	ctx := r.Context()
	if !s.Watch.Config(ctx).Enabled {
		writeErr(w, errors.Join(session.ErrConflict, errors.New("the repository watcher is off: turn it on in Settings")))
		return
	}
	news, err := s.Watch.Check(ctx)
	if errors.Is(err, watch.ErrBusy) {
		err = errors.Join(session.ErrConflict, err)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	if news == nil {
		news = []watch.Update{}
	}
	writeJSON(w, 200, map[string]any{"updates": news, "status": s.Watch.Status(ctx)})
}

// watchSettings is what GET /settings shows ("watch": null when the
// watcher is not available).
func (s *Server) watchSettings(ctx context.Context) *watch.Config {
	if s.Watch == nil {
		return nil
	}
	c := s.Watch.Config(ctx)
	return &c
}

// setWatchSettings applies PATCH /settings {"watch": ...}.
func (s *Server) setWatchSettings(ctx context.Context, by string, p *watch.Patch) error {
	if s.Watch == nil {
		return errWatchMissing
	}
	c, err := s.Watch.SetConfig(ctx, *p)
	if errors.Is(err, watch.ErrInput) {
		err = errors.Join(session.ErrBadRequest, err)
	}
	if err != nil {
		return err
	}
	if s.Orch != nil {
		detail := "enabled=" + strconv.FormatBool(c.Enabled) + " interval=" + strconv.Itoa(c.Interval) + " branches=" + strings.Join(c.Branches, ",")
		s.Orch.Gate.Audit(ctx, store.AuditEntry{Actor: by, Action: "set_watch", Detail: detail, Outcome: "ok"})
	}
	return nil
}
