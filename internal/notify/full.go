package notify

import (
	"context"
	"errors"
	"time"

	"github.com/LucasUltremare/brine/internal/store"
)

// LocalDevice is the device id of subscriptions made by the computer's own
// browser (signed in with the owner token).
const LocalDevice = "local"

// NotifyFull pushes m only to the devices that can act on it: the owner's
// browser and paired devices with full access. View-only devices get
// nothing. It is not rate limited: each call is one event.
func (s *Service) NotifyFull(ctx context.Context, m Message) {
	if s == nil || s.St == nil {
		return
	}
	subs, err := s.St.PushSubs(ctx)
	if err != nil {
		s.warn("push: listing subscriptions", "err", err)
		return
	}
	send := s.Send
	if send == nil {
		if s.VAPID == nil {
			return
		}
		snd := &Sender{VAPID: s.VAPID}
		send = snd.Send
	}
	for _, p := range subs {
		if p.DeviceID != LocalDevice {
			if role, err := s.St.DeviceRole(ctx, p.DeviceID); err != nil || role != store.RoleFull {
				continue
			}
		}
		sub := Subscription{Endpoint: p.Endpoint, P256dh: p.P256dh, Auth: p.Auth}
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := send(c, sub, m, 5*time.Minute)
		cancel()
		switch {
		case errors.Is(err, ErrGone):
			_ = s.St.DeletePushSub(ctx, p.Endpoint)
		case err != nil:
			s.warn("push failed", "device", p.DeviceID, "err", err)
		}
	}
}

// MCPRequestMessage is the push for a CLI on another computer asking to
// drive Brine. name is the client's own (cleaned) name; the number is never
// in it.
func MCPRequestMessage(id, name string) Message {
	return Message{Title: name + " wants to control Brine", Body: "Choose the number shown on that computer to let it in.",
		URL: "/", Tag: "m:" + id}
}
