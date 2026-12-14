package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"

	"github.com/LucasUltremare/brine/internal/saltbe"
	"github.com/LucasUltremare/brine/internal/session"
)

// CloudAccount is an optional hosted account: Brine signs in to it over
// HTTP (OAuth) and asks it for the plan. Brine never needs it; the one
// implementation is saltbe.Account, a plain HTTP client.
type CloudAccount interface {
	Enabled() bool
	Begin(redirect string) (link string, err error)
	Finish(ctx context.Context, state, code string) (saltbe.Profile, error)
	Profile(ctx context.Context) (saltbe.Profile, bool)
	SignOut(ctx context.Context) error
}

var _ CloudAccount = (*saltbe.Account)(nil)

// cloud is the account, or a disabled one when there is none.
func (s *Server) cloud() CloudAccount {
	if s.Saltbe == nil {
		return (*saltbe.Account)(nil)
	}
	return s.Saltbe
}

func (s *Server) getSaltbe(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"available": s.cloud().Enabled(), "signed_in": false}
	if p, ok := s.cloud().Profile(r.Context()); ok {
		out["signed_in"], out["profile"] = true, p
	}
	writeJSON(w, 200, out)
}

// loopbackHost is the request's host when it is this computer's loopback.
func loopbackHost(r *http.Request) (string, bool) {
	h, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		h = r.Host
	}
	ip := net.ParseIP(h)
	return r.Host, ip != nil && ip.IsLoopback()
}

func (s *Server) saltbeSignIn(w http.ResponseWriter, r *http.Request) {
	if !IdentityFrom(r.Context()).Owner {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "sign in to Saltbe from the computer running Brine"})
		return
	}
	host, ok := loopbackHost(r)
	if !ok {
		host = s.Listen // the Unix socket (brine CLI): use the web address
	}
	link, err := s.cloud().Begin("http://" + host + "/api/v1/saltbe/callback")
	if err != nil {
		writeErr(w, errors.Join(session.ErrBadRequest, err))
		return
	}
	writeJSON(w, 200, map[string]string{"url": link})
}

func (s *Server) saltbeCallback(w http.ResponseWriter, r *http.Request) {
	if _, ok := loopbackHost(r); !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	back := "/settings/account"
	if e := q.Get("error"); e != "" {
		http.Redirect(w, r, back+"?saltbe="+url.QueryEscape("cancelled"), http.StatusSeeOther)
		return
	}
	p, err := s.cloud().Finish(r.Context(), q.Get("state"), q.Get("code"))
	if err != nil {
		s.log("saltbe sign-in failed", "err", err)
		http.Redirect(w, r, back+"?saltbe=failed", http.StatusSeeOther)
		return
	}
	s.log("signed in to Saltbe", "plan", p.Plan)
	if s.Hub != nil {
		s.Hub.Publish("saltbe.changed", map[string]any{"signed_in": true})
	}
	http.Redirect(w, r, back+"?saltbe=ok", http.StatusSeeOther)
}

func (s *Server) saltbeSignOut(w http.ResponseWriter, r *http.Request) {
	if !IdentityFrom(r.Context()).Owner {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the computer running Brine can sign out of Saltbe"})
		return
	}
	if err := s.cloud().SignOut(r.Context()); err != nil {
		writeErr(w, err)
		return
	}
	if s.Hub != nil {
		s.Hub.Publish("saltbe.changed", map[string]any{"signed_in": false})
	}
	w.WriteHeader(http.StatusNoContent)
}
