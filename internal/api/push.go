package api

import (
	"errors"
	"net/http"

	"github.com/LucasUltremare/brine/internal/notify"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// pushDevice names the device a subscription belongs to; the computer's own
// browser has no device id.
func pushDevice(r *http.Request) string {
	if id := IdentityFrom(r.Context()).DeviceID; id != "" {
		return id
	}
	return "local"
}

func (s *Server) pushKey(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"key": s.Push.PublicKey(), "available": s.Push != nil})
}

type pushBody struct {
	Endpoint string   `json:"endpoint"`
	P256dh   string   `json:"p256dh"`
	Auth     string   `json:"auth"`
	Mutes    []string `json:"mutes"`
}

func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	var b pushBody
	if err := decode(r, &b); err != nil {
		writeErr(w, err)
		return
	}
	if s.Push == nil {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("push is not available")))
		return
	}
	sub := notify.Subscription{Endpoint: b.Endpoint, P256dh: b.P256dh, Auth: b.Auth}
	if err := s.Push.Subscribe(r.Context(), pushDevice(r), sub, b.Mutes); err != nil {
		writeErr(w, errors.Join(session.ErrBadRequest, err))
		return
	}
	s.log("push subscription added", "device", pushDevice(r))
	w.WriteHeader(http.StatusNoContent)
}

// ownSub checks that endpoint belongs to the calling device.
func (s *Server) ownSub(r *http.Request, endpoint string) error {
	if s.Push == nil || s.Push.St == nil {
		return store.ErrNotFound
	}
	subs, err := s.Push.St.PushSubs(r.Context())
	if err != nil {
		return err
	}
	for _, p := range subs {
		if p.Endpoint == endpoint && p.DeviceID == pushDevice(r) {
			return nil
		}
	}
	return store.ErrNotFound
}

func (s *Server) pushMutes(w http.ResponseWriter, r *http.Request) {
	var b pushBody
	if err := decode(r, &b); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.ownSub(r, b.Endpoint); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Push.SetMutes(r.Context(), b.Endpoint, b.Mutes); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) pushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	var b pushBody
	if err := decode(r, &b); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.ownSub(r, b.Endpoint); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Push.Unsubscribe(r.Context(), b.Endpoint); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pushTest sends a test notification to the calling device's subscriptions.
func (s *Server) pushTest(w http.ResponseWriter, r *http.Request) {
	var b pushBody
	if err := decode(r, &b); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.ownSub(r, b.Endpoint); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Push.Test(r.Context(), b.Endpoint); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
