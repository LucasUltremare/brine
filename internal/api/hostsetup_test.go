package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/LucasUltremare/brine/internal/store"
)

// "Bring my CLI setup into sessions" is off by default, changing it is
// audited, and a view-only device cannot change it.
func TestHostSetupSetting(t *testing.T) {
	e, _ := rulesEnv(t)
	ctx := context.Background()
	const lan = "192.168.1.20:7433"
	full := e.pairAs("full", "Laptop")
	tv := e.pairAs("view", "TV")
	get := func(cookie string) bool {
		t.Helper()
		w := e.do("GET", lan, "/api/v1/settings", cookie, "")
		if w.Code != 200 {
			t.Fatalf("get settings: %d %s", w.Code, w.Body)
		}
		var s struct {
			HostSetup *bool `json:"host_setup"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &s)
		if s.HostSetup == nil {
			t.Fatalf("host_setup missing: %s", w.Body)
		}
		return *s.HostSetup
	}
	audit := func() []store.AuditEntry {
		l, _ := e.auth.Store.Audit(ctx, 0, 50)
		return l
	}
	if get(full) {
		t.Fatal("on by default")
	}

	if w := e.do("PATCH", lan, "/api/v1/settings", tv, `{"host_setup":true}`); w.Code != 403 {
		t.Fatalf("viewer changed it: %d %s", w.Code, w.Body)
	}
	if get(tv) || len(audit()) != 0 {
		t.Fatalf("viewer attempt applied or audited: %+v", audit())
	}

	if w := e.do("PATCH", lan, "/api/v1/settings", full, `{"host_setup":true}`); w.Code != 200 {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	if !get(full) || !e.srv.M.HostSetup(ctx) {
		t.Fatal("not turned on")
	}
	l := audit()
	if len(l) != 1 || l[0].Action != "set_host_setup" || l[0].Detail != "true" || l[0].Actor != "user (Laptop)" {
		t.Fatalf("audit: %+v", l)
	}

	// Other changes leave it alone.
	if w := e.do("PATCH", lan, "/api/v1/settings", full, `{"full_access":false}`); w.Code != 200 || !get(full) {
		t.Fatalf("full_access change touched it: %d", w.Code)
	}
	if w := e.do("PATCH", lan, "/api/v1/settings", full, `{"host_setup":false}`); w.Code != 200 || get(full) {
		t.Fatalf("turn off: %d %s", w.Code, w.Body)
	}
	if l := audit(); len(l) != 3 || l[0].Action != "set_host_setup" || l[0].Detail != "false" {
		t.Fatalf("audit after off: %+v", l)
	}
}
