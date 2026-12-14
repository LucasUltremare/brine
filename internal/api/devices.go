package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/LucasUltremare/brine/internal/netx"
	"github.com/LucasUltremare/brine/internal/qrcode"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// Address is a base URL another device can open to reach Brine.
type Address = netx.Address

func (s *Server) addresses() []Address {
	if s.Addresses == nil {
		return nil
	}
	return s.Addresses()
}

func (s *Server) whoami(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, IdentityFrom(r.Context()))
}

func (s *Server) pairCode(w http.ResponseWriter, r *http.Request) {
	if s.Auth == nil {
		writeErr(w, errors.Join(session.ErrConflict, errors.New("pairing is not available")))
		return
	}
	var req struct {
		Base string `json:"base"`
		Role string `json:"role"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &req); err != nil {
			writeErr(w, err)
			return
		}
	}
	addrs := s.addresses()
	base := ""
	if req.Base != "" {
		for _, a := range addrs {
			if a.URL == req.Base {
				base = a.URL
			}
		}
		if base == "" {
			writeErr(w, errors.Join(session.ErrBadRequest, errors.New("base is not one of Brine's addresses")))
			return
		}
	} else if len(addrs) > 0 {
		base = addrs[0].URL // best first
	}
	if req.Role != "" && req.Role != store.RoleView && req.Role != store.RoleFull {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("role must be full or view")))
		return
	}
	pc, err := s.Auth.NewCode(r.Context(), base, req.Role)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := map[string]any{"code": pc.Code, "expires_at": pc.ExpiresAt, "url": pc.URL, "addresses": addrs}
	if pc.URL != "" {
		if svg, err := qrcode.SVG(pc.URL); err == nil {
			out["qr_svg"] = svg
		}
		if r.URL.Query().Get("text") == "1" {
			if txt, err := qrcode.Text(pc.URL); err == nil {
				out["qr_text"] = txt
			}
		}
	}
	s.log("pairing code issued", "by", IdentityFrom(r.Context()).Name, "base", base)
	writeJSON(w, 201, out)
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	if s.Auth == nil || s.Auth.Store == nil {
		writeJSON(w, 200, map[string]any{"devices": []store.Device{}})
		return
	}
	ds, err := s.Auth.Store.Devices(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"devices": ds, "current": IdentityFrom(r.Context()).DeviceID})
}

func (s *Server) revokeDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !strings.HasPrefix(id, "d-") || s.Auth == nil {
		writeErr(w, store.ErrNotFound)
		return
	}
	if err := s.Auth.Revoke(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	s.Push.ForgetDevice(r.Context(), id)
	s.log("device revoked", "device", id, "by", IdentityFrom(r.Context()).Name)
	if s.Hub != nil {
		s.Hub.Publish("device.revoked", map[string]string{"id": id})
	}
	w.WriteHeader(http.StatusNoContent)
}

// setDeviceRole switches a paired device between full access and view only.
// A device cannot demote itself when it is the last one with full access.
func (s *Server) setDeviceRole(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !strings.HasPrefix(id, "d-") || s.Auth == nil || s.Auth.Store == nil {
		writeErr(w, store.ErrNotFound)
		return
	}
	var req struct {
		Role string `json:"role"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.Role != store.RoleView && req.Role != store.RoleFull {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("role must be full or view")))
		return
	}
	me := IdentityFrom(r.Context())
	prev, err := s.Auth.Store.SetDeviceRole(r.Context(), id, req.Role, me.DeviceID == id)
	if errors.Is(err, store.ErrLastFull) {
		err = errors.Join(session.ErrConflict, errors.New("this is the last device with full access, so it can't switch itself to view only"))
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	if prev != req.Role && s.Orch != nil && s.Orch.Gate != nil {
		s.Orch.Gate.Audit(r.Context(), store.AuditEntry{Actor: who(r), Action: "set_device_role", Target: id, Detail: prev + " → " + req.Role, Outcome: "ok"})
	}
	s.log("device role changed", "device", id, "role", req.Role, "by", me.Name)
	if s.Hub != nil {
		s.Hub.Publish("device.changed", map[string]string{"id": id, "role": req.Role})
	}
	w.WriteHeader(http.StatusNoContent)
}

// signOut forgets this browser. A paired device is revoked, so its token can
// never be reused.
func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	id := IdentityFrom(r.Context())
	if id.DeviceID != "" && s.Auth != nil {
		_ = s.Auth.Revoke(r.Context(), id.DeviceID)
		s.Push.ForgetDevice(r.Context(), id.DeviceID)
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: secure(r)})
	w.WriteHeader(http.StatusNoContent)
}
