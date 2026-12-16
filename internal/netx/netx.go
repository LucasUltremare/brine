// Package netx runs Brine's optional ways in from other devices: the local
// network, Tailscale (embedded with tsnet, so the host needs no Tailscale
// install) and a Cloudflare Tunnel the user set up for their own domain.
// Everything is off by default; the loopback listener always exists.
//
// Every listener serves the same handler, which applies the Host allowlist,
// CSRF checks and device auth. This package only tells that handler which
// host names are now valid.
package netx

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LucasUltremare/brine/internal/store"
	"github.com/LucasUltremare/brine/internal/vault"
)

// Address is a base URL another device can open to reach Brine.
type Address struct {
	Kind   string `json:"kind"` // local, lan, tailscale, tunnel
	URL    string `json:"url"`
	Secure bool   `json:"secure"` // HTTPS: install and push work
}

// Setting keys.
const (
	keyLAN        = "net.lan"
	keyTailscale  = "net.tailscale"
	keyTSHostname = "net.tailscale.hostname"
	keyCloudflare = "net.cloudflare"
	keyCFHostname = "net.cloudflare.hostname"
	secretCFToken = "cloudflare.tunnel_token"
)

// EventChanged is published with the new Status whenever it changes.
const EventChanged = "network.changed"

// Config wires the manager.
type Config struct {
	Store   *store.Store
	Vault   *vault.Vault
	Handler http.Handler // the Auth-wrapped app
	Port    int          // loopback (and LAN) port
	DataDir string
	Log     *slog.Logger
	// SetHosts updates the Host allowlist (Auth.SetHosts).
	SetHosts func([]string)
	// Publish announces status changes (may be nil).
	Publish func(typ string, data any)
	// PreviewPorts are served by Preview on the LAN and Tailscale as well
	// (sessions' web servers, internal/preview). Never through the tunnel.
	PreviewPorts []int
	Preview      http.Handler
}

// listenPreviews opens the preview ports on host (an address, or "" for a
// tsnet listener made by listen). Ports that fail are skipped and logged.
func (m *Manager) listenPreviews(listen func(port int) (net.Listener, error)) []*http.Server {
	if m.cfg.Preview == nil {
		return nil
	}
	var out []*http.Server
	for _, p := range m.cfg.PreviewPorts {
		ln, err := listen(p)
		if err != nil {
			m.cfg.Log.Warn("preview port", "port", p, "err", err)
			continue
		}
		srv := newServer(m.cfg.Preview)
		go func() { _ = srv.Serve(ln) }()
		out = append(out, srv)
	}
	return out
}

// PreviewHosts are the host names, besides loopback, on which the preview
// ports are served: the LAN addresses and the tailnet names. Not the tunnel.
func (m *Manager) PreviewHosts() []string {
	hosts := m.ln.ips()
	if s := m.ts.status(); s.URL != "" {
		hosts = append(hosts, s.DNSName)
		if !s.HTTPS && s.Hostname != "" {
			hosts = append(hosts, s.Hostname)
		}
	}
	return hosts
}

func closeAll(srvs []*http.Server) {
	for _, s := range srvs {
		_ = s.Close()
	}
}

// Manager owns the optional listeners.
type Manager struct {
	cfg Config

	mu sync.Mutex
	ln *lan
	ts *tailnet
	cf *tunnel
}

// New returns a manager; call Start to apply saved settings.
func New(cfg Config) *Manager {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	m := &Manager{cfg: cfg}
	m.ln = &lan{m: m}
	m.ts = &tailnet{m: m}
	m.cf = &tunnel{m: m}
	return m
}

func (m *Manager) setting(key string) string {
	v, _, _ := m.cfg.Store.Setting(context.Background(), key)
	return v
}

func (m *Manager) on(key string) bool { return m.setting(key) == "true" }

// Start brings up whatever was enabled before the daemon restarted.
func (m *Manager) Start(ctx context.Context) {
	if m.on(keyLAN) {
		if err := m.ln.start(); err != nil {
			m.cfg.Log.Warn("local network", "err", err)
		}
	}
	if m.on(keyTailscale) {
		m.ts.start()
	}
	if m.on(keyCloudflare) {
		m.cf.start(ctx)
	}
	m.changed()
}

// Close stops every optional listener.
func (m *Manager) Close() {
	m.ln.stop()
	m.ts.stop(false)
	m.cf.stop()
}

// changed recomputes the Host allowlist and tells clients.
func (m *Manager) changed() {
	var hosts []string
	for _, a := range m.Addresses() {
		if a.Kind == "local" {
			continue
		}
		u := strings.TrimPrefix(strings.TrimPrefix(a.URL, "https://"), "http://")
		hosts = append(hosts, u)
	}
	hosts = append(hosts, m.ts.extraHosts()...)
	if m.cfg.SetHosts != nil {
		m.cfg.SetHosts(hosts)
	}
	if m.cfg.Publish != nil {
		m.cfg.Publish(EventChanged, m.Status())
	}
}

// Addresses lists where other devices can reach Brine, best first: HTTPS
// options before plain HTTP, loopback last.
func (m *Manager) Addresses() []Address {
	var secure, plain []Address
	add := func(a Address) {
		if a.Secure {
			secure = append(secure, a)
		} else {
			plain = append(plain, a)
		}
	}
	if a, ok := m.ts.address(); ok {
		add(a)
	}
	if a, ok := m.cf.address(); ok {
		add(a)
	}
	for _, a := range m.ln.addresses() {
		add(a)
	}
	out := append(secure, plain...)
	return append(out, Address{Kind: "local", URL: "http://127.0.0.1:" + strconv.Itoa(m.cfg.Port)})
}

// Status is what Settings → Network shows.
type Status struct {
	LAN        LANStatus        `json:"lan"`
	Tailscale  TailscaleStatus  `json:"tailscale"`
	Cloudflare CloudflareStatus `json:"cloudflare"`
	Addresses  []Address        `json:"addresses"`
}

// Status reports every option.
func (m *Manager) Status() Status {
	return Status{LAN: m.ln.status(), Tailscale: m.ts.status(), Cloudflare: m.cf.status(), Addresses: m.Addresses()}
}

// Change is a request from Settings → Network. Nil fields stay as they are.
type Change struct {
	LAN        *bool `json:"lan,omitempty"`
	Tailscale  *bool `json:"tailscale,omitempty"`
	Cloudflare *struct {
		Enabled  bool    `json:"enabled"`
		Hostname string  `json:"hostname"`
		Token    *string `json:"token,omitempty"` // write-only; "" forgets it
	} `json:"cloudflare,omitempty"`
}

// ErrInput marks a bad request.
var ErrInput = errors.New("invalid input")

// Apply changes settings and (re)starts or stops listeners.
func (m *Manager) Apply(ctx context.Context, c Change) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.cfg.Store
	if c.LAN != nil {
		if *c.LAN {
			if err := m.ln.start(); err != nil {
				return err
			}
		} else {
			m.ln.stop()
		}
		_ = st.SetSetting(ctx, keyLAN, strconv.FormatBool(*c.LAN))
	}
	if c.Tailscale != nil {
		if *c.Tailscale {
			m.ts.start()
		} else {
			m.ts.stop(false)
		}
		_ = st.SetSetting(ctx, keyTailscale, strconv.FormatBool(*c.Tailscale))
	}
	if cf := c.Cloudflare; cf != nil {
		host := strings.ToLower(strings.TrimSpace(cf.Hostname))
		host = strings.TrimSuffix(strings.TrimPrefix(host, "https://"), "/")
		if host != "" && !validHostname(host) {
			return errors.Join(ErrInput, errors.New("hostname must look like brine.example.com"))
		}
		if cf.Token != nil {
			tok := strings.TrimSpace(*cf.Token)
			// `cloudflared service install <token>` is what the dashboard shows; accept a paste of it.
			if f := strings.Fields(tok); len(f) > 1 {
				tok = f[len(f)-1]
			}
			if tok == "" {
				_ = m.cfg.Vault.Delete(ctx, secretCFToken)
			} else {
				if len(tok) < 40 || strings.ContainsAny(tok, " \t\r\n") {
					return errors.Join(ErrInput, errors.New("that does not look like a tunnel token"))
				}
				if err := m.cfg.Vault.Put(ctx, secretCFToken, []byte(tok)); err != nil {
					return err
				}
			}
		}
		_ = st.SetSetting(ctx, keyCFHostname, host)
		m.cf.stop()
		if cf.Enabled {
			if host == "" || !m.cfg.Vault.Has(ctx, secretCFToken) {
				return errors.Join(ErrInput, errors.New("Cloudflare needs both the tunnel token and your hostname"))
			}
			m.cf.start(ctx)
		}
		_ = st.SetSetting(ctx, keyCloudflare, strconv.FormatBool(cf.Enabled))
	}
	m.changed()
	return nil
}

// TailscaleLogout signs Brine out of the tailnet and forgets its node.
func (m *Manager) TailscaleLogout(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ts.stop(true)
	_ = m.cfg.Store.SetSetting(ctx, keyTailscale, "false")
	m.changed()
	return nil
}

func validHostname(h string) bool {
	if len(h) > 253 || !strings.Contains(h, ".") {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

func randomSuffix(n int) string {
	const abc = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = abc[int(b[i])%len(abc)]
	}
	return string(b)
}

func newServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
}
