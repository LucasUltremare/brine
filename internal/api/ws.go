package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/LucasUltremare/brine/internal/events"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
	"github.com/LucasUltremare/brine/internal/term"
)

// Attach limits: a handful of viewers per session, and a global cap.
const (
	maxViewersPerSession = 6
	maxViewersTotal      = 48
	historyLines         = 2000
)

type viewers struct {
	mu    sync.Mutex
	per   map[string]int
	total int
}

func (v *viewers) acquire(id string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.per == nil {
		v.per = map[string]int{}
	}
	if v.total >= maxViewersTotal || v.per[id] >= maxViewersPerSession {
		return false
	}
	v.per[id]++
	v.total++
	return true
}

func (v *viewers) release(id string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.per[id]--
	v.total--
	if v.per[id] <= 0 {
		delete(v.per, id)
	}
}

func intParam(r *http.Request, k string, d int) int {
	if n, err := strconv.Atoi(r.URL.Query().Get(k)); err == nil {
		return n
	}
	return d
}

// terminal attaches the caller to a session's tmux over WebSocket.
func (s *Server) terminal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	shell := r.URL.Query().Get("shell")
	var (
		x         store.Session
		bin       string
		args, env []string
		err       error
	)
	if shell != "" {
		x, bin, args, env, err = s.M.ShellAttachCommand(ctx, r.PathValue("id"), shell)
	} else {
		x, bin, args, env, err = s.M.AttachCommand(ctx, r.PathValue("id"))
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	if !s.viewers.acquire(x.ID) {
		writeErr(w, errors.Join(session.ErrLimit, errors.New("too many open terminals")))
		return
	}
	defer s.viewers.release(x.ID)

	cols, rows := term.ClampSize(intParam(r, "cols", 80), intParam(r, "rows", 24))
	var preamble []byte
	// An extra shell has no CLI history to replay: tmux redraws its screen.
	if shell == "" {
		if hist, err := s.M.History(ctx, x, historyLines); err == nil {
			preamble = term.HistoryPreamble(hist, rows)
		}
	}
	p, err := term.Start(bin, args, env, cols, rows)
	if err != nil {
		writeErr(w, err)
		return
	}
	// Origin must match Host (the library's default check).
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		p.Close()
		return
	}
	s.log("terminal attached", "session", x.Name)
	bctx, cancel := LongLived(r)
	defer cancel()
	onEnter := func() { s.M.MarkInput(context.WithoutCancel(ctx), x) }
	if shell != "" { // typing in a shell says nothing about the CLI's state
		onEnter = func() {}
	}
	in := &inputWatch{Terminal: p, onEnter: onEnter, readOnly: s.readOnlyCheck(ctx)}
	_ = term.Bridge(bctx, conn, in, preamble)
	s.log("terminal detached", "session", x.Name)
}

// roleRecheck is how long an open terminal trusts the role it last read.
var roleRecheck = time.Second

// readOnlyCheck tells whether the caller is view-only, asked again while the
// terminal is open (cached for a second) so a role change applies at once.
func (s *Server) readOnlyCheck(ctx context.Context) func() bool {
	id := IdentityFrom(ctx)
	if id.DeviceID == "" || s.Auth == nil || s.Auth.Store == nil {
		return func() bool { return id.ReadOnly }
	}
	var mu sync.Mutex
	var at time.Time
	ro := id.ReadOnly
	return func() bool {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(at) > roleRecheck {
			at = time.Now()
			if role, err := s.Auth.Store.DeviceRole(context.WithoutCancel(ctx), id.DeviceID); err == nil {
				ro = role == store.RoleView
			} else {
				ro = true // revoked or unreadable: never let input through
			}
		}
		return ro
	}
}

// inputWatch reports submitted input (Enter) so a session that was done or
// waiting shows as working again.
type inputWatch struct {
	term.Terminal
	onEnter  func()
	last     time.Time
	readOnly func() bool // a view-only device: keys and resizes are dropped
}

func (w *inputWatch) Resize(cols, rows int) error {
	if w.readOnly != nil && w.readOnly() {
		return nil
	}
	return w.Terminal.Resize(cols, rows)
}

func (w *inputWatch) Write(b []byte) (int, error) {
	if w.readOnly != nil && w.readOnly() {
		return len(b), nil
	}
	if bytes.IndexByte(b, '\r') >= 0 && time.Since(w.last) > time.Second {
		w.last = time.Now()
		go w.onEnter()
	}
	return w.Terminal.Write(b)
}

// eventsWS streams the event feed. ?since=N resumes; a "resync" event tells
// the client to refetch the snapshot.
func (s *Server) eventsWS(w http.ResponseWriter, r *http.Request) {
	if s.Hub == nil {
		writeErr(w, errors.New("events unavailable"))
		return
	}
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	backlog, ok, ch, cancel := s.Hub.Subscribe(since)
	defer cancel()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	lctx, cancel := LongLived(r)
	defer cancel()
	ctx := conn.CloseRead(lctx)

	send := func(e events.Event) error {
		b, _ := json.Marshal(e)
		wctx, c := context.WithTimeout(ctx, 10*time.Second)
		defer c()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	if !ok {
		if send(events.Event{Seq: s.Hub.Seq(), Type: "resync", Time: time.Now().UTC()}) != nil {
			return
		}
	} else {
		hello := events.Event{Seq: s.Hub.Seq(), Type: "hello", Time: time.Now().UTC()}
		if len(backlog) > 0 {
			hello.Seq = since
		}
		if send(hello) != nil {
			return
		}
	}
	for _, e := range backlog {
		if send(e) != nil {
			return
		}
	}
	tk := time.NewTicker(25 * time.Second)
	defer tk.Stop()
	for {
		select {
		case e, open := <-ch:
			if !open {
				conn.Close(websocket.StatusTryAgainLater, "lagging, resync")
				return
			}
			if send(e) != nil {
				return
			}
		case <-tk.C:
			pctx, c := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pctx)
			c()
			if err != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// listShells: GET /api/v1/sessions/{id}/shells
func (s *Server) listShells(w http.ResponseWriter, r *http.Request) {
	_, ids, err := s.M.Shells(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if ids == nil {
		ids = []string{}
	}
	writeJSON(w, 200, map[string]any{"shells": ids, "max": session.MaxShells})
}

// openShell: POST /api/v1/sessions/{id}/shells
func (s *Server) openShell(w http.ResponseWriter, r *http.Request) {
	x, id, err := s.M.OpenShell(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if s.Orch != nil {
		s.Orch.Gate.Audit(r.Context(), store.AuditEntry{Actor: who(r), Action: "open_shell", Target: x.Name, Detail: id, Outcome: "ok"})
	}
	writeJSON(w, 201, map[string]string{"id": id})
}

// closeShell: DELETE /api/v1/sessions/{id}/shells/{shell}
func (s *Server) closeShell(w http.ResponseWriter, r *http.Request) {
	x, err := s.M.CloseShell(r.Context(), r.PathValue("id"), r.PathValue("shell"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if s.Orch != nil {
		s.Orch.Gate.Audit(r.Context(), store.AuditEntry{Actor: who(r), Action: "close_shell", Target: x.Name, Detail: r.PathValue("shell"), Outcome: "ok"})
	}
	w.WriteHeader(http.StatusNoContent)
}
