package netx

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/store"
	"github.com/LucasUltremare/brine/internal/vault"
)

type harness struct {
	m      *Manager
	mu     sync.Mutex
	hosts  []string
	events int
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v, err := vault.Open(context.Background(), st, vault.KeySource{Mode: "file", File: filepath.Join(dir, "vault.key")})
	if err != nil {
		t.Fatal(err)
	}
	// A free port for the LAN listeners.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	h := &harness{}
	h.m = New(Config{
		Store: st, Vault: v, DataDir: dir, Port: port,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "brine "+r.Host) }),
		SetHosts: func(hs []string) {
			h.mu.Lock()
			h.hosts = hs
			h.mu.Unlock()
		},
		Publish: func(string, any) {
			h.mu.Lock()
			h.events++
			h.mu.Unlock()
		},
	})
	t.Cleanup(h.m.Close)
	return h
}

func ptr[T any](v T) *T { return &v }

func TestLANListener(t *testing.T) {
	if len(privateIPv4s()) == 0 {
		t.Skip("no private IPv4 address on this machine")
	}
	ctx := context.Background()
	h := newHarness(t)
	if err := h.m.Apply(ctx, Change{LAN: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	st := h.m.Status()
	if !st.LAN.Enabled || len(st.LAN.Addresses) == 0 {
		t.Fatalf("lan status %+v", st.LAN)
	}
	ip := st.LAN.Addresses[0]
	addr := net.JoinHostPort(ip, strconv.Itoa(h.m.cfg.Port))
	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.HasPrefix(string(b), "brine ") {
		t.Fatalf("body %q", b)
	}
	h.mu.Lock()
	hosts := strings.Join(h.hosts, ",")
	h.mu.Unlock()
	if !strings.Contains(hosts, addr) {
		t.Fatalf("host allowlist %q lacks %s", hosts, addr)
	}
	// Never on all interfaces: the loopback port stays free for the main listener.
	if l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(h.m.cfg.Port)); err != nil {
		t.Fatalf("LAN mode took the loopback port: %v", err)
	} else {
		l.Close()
	}
	if h.m.Addresses()[len(h.m.Addresses())-1].Kind != "local" {
		t.Fatal("loopback must be listed last")
	}

	if err := h.m.Apply(ctx, Change{LAN: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err == nil {
		c.Close()
		t.Fatal("LAN listener still open after turning it off")
	}
	if v, _, _ := h.m.cfg.Store.Setting(ctx, keyLAN); v != "false" {
		t.Fatalf("setting %q", v)
	}
}

func TestCloudflareValidation(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	type cf = struct {
		Enabled  bool    `json:"enabled"`
		Hostname string  `json:"hostname"`
		Token    *string `json:"token,omitempty"`
	}
	bad := []cf{
		{Enabled: true, Hostname: "brine.example.com"},                   // no token
		{Enabled: false, Hostname: "not a host"},                         // bad hostname
		{Enabled: false, Hostname: "x.example.com", Token: ptr("short")}, // bad token
	}
	for i, c := range bad {
		c := c
		if err := h.m.Apply(ctx, Change{Cloudflare: &c}); !errors.Is(err, ErrInput) {
			t.Errorf("case %d accepted: %v", i, err)
		}
	}
	// The dashboard's "cloudflared service install <token>" paste is accepted.
	tok := strings.Repeat("eyJhIjoi", 10)
	ok := cf{Enabled: false, Hostname: "https://Brine.Example.com/", Token: ptr("sudo cloudflared service install " + tok)}
	if err := h.m.Apply(ctx, Change{Cloudflare: &ok}); err != nil {
		t.Fatal(err)
	}
	got, err := h.m.cfg.Vault.Get(ctx, secretCFToken)
	if err != nil || string(got) != tok {
		t.Fatalf("stored token %q %v", got, err)
	}
	st := h.m.Status().Cloudflare
	if st.Hostname != "brine.example.com" || !st.HasToken || st.Enabled {
		t.Fatalf("status %+v", st)
	}
	// The status never carries the token.
	if strings.Contains(strings.ToLower(st.Error+st.Hostname), "eyj") {
		t.Fatal("token leaked into status")
	}
	// Forgetting the token.
	ok.Token = ptr("")
	_ = h.m.Apply(ctx, Change{Cloudflare: &ok})
	if h.m.Status().Cloudflare.HasToken {
		t.Fatal("token not forgotten")
	}
}

func TestValidHostname(t *testing.T) {
	for h, want := range map[string]bool{
		"brine.example.com": true, "a-b.c.io": true, "localhost": false, "-a.com": false,
		"a..com": false, "UPPER.com": false, "brine.example.com:443": false,
	} {
		if validHostname(h) != want {
			t.Errorf("%s: want %v", h, want)
		}
	}
}

func TestListenPreviews(t *testing.T) {
	m := New(Config{PreviewPorts: []int{1, 2, 3}, Preview: http.NotFoundHandler()})
	var asked []int
	srvs := m.listenPreviews(func(port int) (net.Listener, error) {
		asked = append(asked, port)
		if port == 2 {
			return nil, errors.New("in use")
		}
		return net.Listen("tcp", "127.0.0.1:0")
	})
	defer closeAll(srvs)
	if len(asked) != 3 || len(srvs) != 2 {
		t.Fatalf("asked %v, serving %d", asked, len(srvs))
	}
	if New(Config{PreviewPorts: []int{1}}).listenPreviews(nil) != nil {
		t.Fatal("listened without a preview handler")
	}
}
