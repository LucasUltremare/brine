package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/accounts"
	"github.com/LucasUltremare/brine/internal/events"
	"github.com/LucasUltremare/brine/internal/netx"
	"github.com/LucasUltremare/brine/internal/store"
	"github.com/LucasUltremare/brine/internal/vault"
)

func TestAccountsAPI(t *testing.T) {
	const canary = "sk-ant-oat01-BRINECANARY0123456789abcdefghijklmnop"
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v, err := vault.Open(ctx, st, vault.KeySource{Mode: "file", File: filepath.Join(dir, "vault.key")})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SetSetting(ctx, "net.cloudflare.hostname", "brine.example.com")
	var logs bytes.Buffer
	hub := events.New(100)
	owner := strings.Repeat("b", 64)
	a := &Auth{Token: owner, Port: "7433", Store: st, PairingKey: []byte("0123456789abcdef0123456789abcdef")}
	a.SetHosts([]string{"brine.example.com"})
	srv := &Server{
		Auth: a, Hub: hub, Log: slog.New(slog.NewTextHandler(&logs, nil)),
		Net:      netx.New(netx.Config{Store: st, Vault: v, Port: 7433, DataDir: dir}),
		Accounts: accounts.New(accounts.Config{Store: st, Vault: v, DataDir: dir, Image: "img", Instance: "i-test"}),
	}
	_, _, sub, cancel := hub.Subscribe(0)
	defer cancel()
	web := a.Wrap(srv.Handler(), http.NotFoundHandler())
	e := &pairEnv{t: t, auth: a, h: web, owner: owner}

	// A device token, as a phone would have.
	code, err := a.NewCode(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	w := e.do("POST", "brine.example.com", "/api/v1/pair", "", `{"code":"`+strings.ReplaceAll(code.Code, "-", "")+`","name":"Phone"}`)
	phone := cookieFrom(w)
	if phone == "" {
		t.Fatalf("pairing failed: %d %s", w.Code, w.Body)
	}

	body := `{"method":"token","secret":"` + canary + `"}`
	// Through the Cloudflare hostname: refused, nothing stored.
	w = e.do("PUT", "brine.example.com", "/api/v1/accounts/claude", phone, body)
	if w.Code != http.StatusForbidden {
		t.Fatalf("cloudflare put: %d %s", w.Code, w.Body)
	}
	if v.Has(ctx, "account.claude.token") {
		t.Fatal("stored through the tunnel")
	}
	// Malformed JSON: generic error, no echo.
	w = e.do("PUT", "127.0.0.1:7433", "/api/v1/accounts/claude", owner, `{"method":"token","secret":"`+canary)
	if w.Code != 400 || strings.Contains(w.Body.String(), "BRINECANARY") {
		t.Fatalf("bad json: %d %s", w.Code, w.Body)
	}
	// On this computer: stored; the response has no token.
	w = e.do("PUT", "127.0.0.1:7433", "/api/v1/accounts/claude", owner, body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"connected":true`) {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	w2 := e.do("GET", "brine.example.com", "/api/v1/accounts", phone, "")
	for _, out := range []string{w.Body.String(), w2.Body.String(), logs.String()} {
		if strings.Contains(out, "BRINECANARY") {
			t.Fatalf("token leaked: %s", out)
		}
	}
	select {
	case ev := <-sub:
		if ev.Type != accounts.EventChanged {
			t.Fatalf("event %q", ev.Type)
		}
		b, _ := json.Marshal(ev)
		if strings.Contains(string(b), "BRINECANARY") {
			t.Fatal("token in the event")
		}
	default:
		t.Fatal("no accounts.changed event")
	}

	// The sign-in command is for the brine CLI on the Unix socket only.
	w = e.do("POST", "127.0.0.1:7433", "/api/v1/accounts/codex/sign-in/command", owner, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("sign-in command over the web: %d", w.Code)
	}

	// Disconnect from the phone works (no secret involved).
	w = e.do("DELETE", "brine.example.com", "/api/v1/accounts/claude", phone, "")
	if w.Code != 204 || v.Has(ctx, "account.claude.token") {
		t.Fatalf("delete: %d", w.Code)
	}
	if w = e.do("PUT", "127.0.0.1:7433", "/api/v1/accounts/nope", owner, body); w.Code != 404 {
		t.Fatalf("unknown account: %d", w.Code)
	}
}
