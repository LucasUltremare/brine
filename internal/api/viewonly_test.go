package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/notify"
)

// pairAs makes a code with role and redeems it, returning the device cookie.
func (e *pairEnv) pairAs(role, name string) string {
	e.t.Helper()
	w := e.do("POST", "127.0.0.1:7433", "/api/v1/pair/code", e.owner, `{"role":"`+role+`"}`)
	if w.Code != 201 {
		e.t.Fatalf("code: %d %s", w.Code, w.Body)
	}
	var pc struct{ Code string }
	_ = json.Unmarshal(w.Body.Bytes(), &pc)
	w = e.do("POST", "192.168.1.20:7433", "/api/v1/pair", "", `{"code":"`+pc.Code+`","name":"`+name+`"}`)
	if w.Code != 201 {
		e.t.Fatalf("redeem: %d %s", w.Code, w.Body)
	}
	return cookieFrom(w)
}

func TestViewOnlyDevice(t *testing.T) {
	e := newPairEnv(t)
	const lan = "192.168.1.20:7433"
	if w := e.do("POST", "127.0.0.1:7433", "/api/v1/pair/code", e.owner, `{"role":"admin"}`); w.Code != 400 {
		t.Fatalf("unknown role: %d", w.Code)
	}
	dev := e.pairAs("view", "TV")

	w := e.do("GET", lan, "/api/v1/auth/check", dev, "")
	var id Identity
	_ = json.Unmarshal(w.Body.Bytes(), &id)
	if w.Code != 200 || !id.ReadOnly {
		t.Fatalf("whoami: %d %+v", w.Code, id)
	}
	// The repository list runs gh with the GitHub sign-in: not for viewers.
	if w := e.do("GET", lan, "/api/v1/github/repos", dev, ""); w.Code != 403 {
		t.Errorf("viewer listed GitHub repositories: %d", w.Code)
	}
	ds, _ := e.auth.Store.Devices(context.Background())
	if len(ds) != 1 || ds[0].Role != "view" {
		t.Fatalf("devices: %+v", ds)
	}
	// Reading is fine; anything that changes state is refused.
	if w := e.do("GET", lan, "/api/v1/devices", dev, ""); w.Code != 200 {
		t.Fatalf("view list: %d", w.Code)
	}
	for _, c := range []struct{ m, p string }{
		{"POST", "/api/v1/sessions"},
		{"POST", "/api/v1/sessions/one/shells"},
		{"DELETE", "/api/v1/sessions/one/shells/sh-1"},
		{"POST", "/api/v1/pair/code"},
		{"DELETE", "/api/v1/devices/d-x"},
		{"PATCH", "/api/v1/settings"},
		{"POST", "/api/v1/approvals/a-1"},
		{"GET", "/api/v1/accounts/claude/sign-in"},
		{"GET", "/api/v1/mcp/token"},
	} {
		if w := e.do(c.m, lan, c.p, dev, `{}`); w.Code != 403 {
			t.Errorf("%s %s by a viewer: %d", c.m, c.p, w.Code)
		}
	}
	// It may still sign itself out.
	if w := e.do("POST", lan, "/api/v1/auth/logout", dev, ""); w.Code != 204 {
		t.Fatalf("viewer logout: %d", w.Code)
	}

	// A full device is not read-only.
	full := e.pairAs("", "Laptop")
	w = e.do("GET", lan, "/api/v1/auth/check", full, "")
	id = Identity{}
	_ = json.Unmarshal(w.Body.Bytes(), &id)
	if id.ReadOnly {
		t.Fatal("full device is read-only")
	}
}

func TestPushRoutes(t *testing.T) {
	e := newPairEnv(t)
	const lan = "192.168.1.20:7433"
	var sent []string
	srv := e.srv
	srv.Push = &notify.Service{St: e.auth.Store, Send: func(_ context.Context, s notify.Subscription, m notify.Message, _ time.Duration) error {
		sent = append(sent, s.Endpoint+" "+m.Title)
		return nil
	}}
	phone := e.pairAs("view", "Phone")
	other := e.pairAs("full", "Laptop")

	// A real-looking subscription (keys from RFC 8291's example).
	const ep = "https://fcm.googleapis.com/fcm/send/abc"
	body := `{"endpoint":"` + ep + `","p256dh":"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4","auth":"BTBZMqHH6r4Tts7J_aSIgg","mutes":["s-1"]}` // gitleaks:allow (RFC 8291 test vector)
	if w := e.do("POST", lan, "/api/v1/push/subscribe", phone, body); w.Code != 204 {
		t.Fatalf("subscribe: %d %s", w.Code, w.Body)
	}
	bad := strings.Replace(body, "fcm.googleapis.com", "169.254.169.254", 1)
	if w := e.do("POST", lan, "/api/v1/push/subscribe", phone, bad); w.Code != 400 {
		t.Fatalf("subscribe to a foreign host: %d", w.Code)
	}
	// Another device cannot change or drop this subscription.
	if w := e.do("PUT", lan, "/api/v1/push/mutes", other, `{"endpoint":"`+ep+`","mutes":[]}`); w.Code != 404 {
		t.Fatalf("foreign mutes: %d", w.Code)
	}
	if w := e.do("PUT", lan, "/api/v1/push/mutes", phone, `{"endpoint":"`+ep+`","mutes":["s-2"]}`); w.Code != 204 {
		t.Fatalf("mutes: %d %s", w.Code, w.Body)
	}
	if w := e.do("POST", lan, "/api/v1/push/test", phone, `{"endpoint":"`+ep+`"}`); w.Code != 204 || len(sent) != 1 {
		t.Fatalf("test push: %d %v", w.Code, sent)
	}
	// Muted sessions stay quiet; others are pushed.
	srv.Push.Notify(context.Background(), notify.Message{Title: "api-2 needs you", Tag: "s:s-2"}, "s-2")
	srv.Push.Notify(context.Background(), notify.Message{Title: "api-1 needs you", Tag: "s:s-1"}, "s-1")
	if len(sent) != 2 || !strings.HasSuffix(sent[1], "api-1 needs you") {
		t.Fatalf("sent: %v", sent)
	}
	// Revoking the device drops its subscriptions.
	ds, _ := e.auth.Store.Devices(context.Background())
	for _, d := range ds {
		if d.Name == "Phone" {
			if w := e.do("DELETE", "127.0.0.1:7433", "/api/v1/devices/"+d.ID, e.owner, ""); w.Code != 204 {
				t.Fatalf("revoke: %d", w.Code)
			}
		}
	}
	if subs, _ := e.auth.Store.PushSubs(context.Background()); len(subs) != 0 {
		t.Fatalf("subscriptions left: %+v", subs)
	}
}
