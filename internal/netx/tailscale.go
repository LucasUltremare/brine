package netx

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"tailscale.com/tsnet"
)

// TailscaleStatus describes the embedded tailnet node.
type TailscaleStatus struct {
	Enabled  bool   `json:"enabled"`
	State    string `json:"state"` // off, starting, needs-login, needs-approval, running, error
	AuthURL  string `json:"auth_url,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	DNSName  string `json:"dns_name,omitempty"`
	URL      string `json:"url,omitempty"`
	HTTPS    bool   `json:"https"`     // the tailnet issues certificates
	MagicDNS bool   `json:"magic_dns"` // the tailnet has MagicDNS on
	Error    string `json:"error,omitempty"`
}

// tailnet is a tsnet node named brine-<random>. Certificate names are
// public (Certificate Transparency), so the node never carries the
// machine's own name.
type tailnet struct {
	m  *Manager
	mu sync.Mutex

	srv    *tsnet.Server
	cancel context.CancelFunc
	done   chan struct{}
	st     TailscaleStatus

	httpSrv *http.Server
	preview []*http.Server
	tlsMode bool
}

func (t *tailnet) dir() string { return filepath.Join(t.m.cfg.DataDir, "tailscale") }

func (t *tailnet) hostname() string {
	h := t.m.setting(keyTSHostname)
	if h == "" {
		h = "brine-" + randomSuffix(4)
		_ = t.m.cfg.Store.SetSetting(context.Background(), keyTSHostname, h)
	}
	return h
}

func (t *tailnet) start() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.srv != nil {
		return
	}
	// No log upload to Tailscale's servers: Brine keeps its data local.
	_ = os.Setenv("TS_NO_LOGS_NO_SUPPORT", "true")
	_ = os.MkdirAll(t.dir(), 0o700)
	t.srv = &tsnet.Server{
		Dir:      t.dir(),
		Hostname: t.hostname(),
		Logf:     func(string, ...any) {},
		UserLogf: func(string, ...any) {},
	}
	t.st = TailscaleStatus{Enabled: true, State: "starting", Hostname: t.srv.Hostname}
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel, t.done = cancel, make(chan struct{})
	go t.run(ctx, t.srv, t.done)
}

func (t *tailnet) set(f func(*TailscaleStatus)) {
	t.mu.Lock()
	before := t.st
	f(&t.st)
	after := t.st
	t.mu.Unlock()
	if before != after {
		t.m.changed()
	}
}

func (t *tailnet) run(ctx context.Context, srv *tsnet.Server, done chan struct{}) {
	defer close(done)
	if err := srv.Start(); err != nil {
		t.set(func(s *TailscaleStatus) { s.State, s.Error = "error", err.Error() })
		return
	}
	lc, err := srv.LocalClient()
	if err != nil {
		t.set(func(s *TailscaleStatus) { s.State, s.Error = "error", err.Error() })
		return
	}
	for {
		sctx, c := context.WithTimeout(ctx, 5*time.Second)
		st, err := lc.StatusWithoutPeers(sctx)
		c()
		wait := 2 * time.Second
		if err == nil {
			state := map[string]string{
				"NeedsLogin": "needs-login", "NeedsMachineAuth": "needs-approval",
				"Running": "running", "Starting": "starting", "NoState": "starting",
			}[st.BackendState]
			if state == "" {
				state = strings.ToLower(st.BackendState)
			}
			dns := ""
			if st.Self != nil {
				dns = strings.TrimSuffix(st.Self.DNSName, ".")
			}
			https := len(st.CertDomains) > 0
			magic := st.CurrentTailnet != nil && st.CurrentTailnet.MagicDNSEnabled
			if state == "running" && dns != "" {
				if err := t.listen(srv, https); err != nil {
					t.set(func(s *TailscaleStatus) { s.Error = err.Error() })
				}
				wait = 15 * time.Second
			}
			url := ""
			if state == "running" && dns != "" {
				url = "http://" + dns
				if https {
					url = "https://" + dns
				}
			}
			authURL := ""
			if state == "needs-login" {
				authURL = st.AuthURL
			}
			t.set(func(s *TailscaleStatus) {
				s.State, s.AuthURL, s.DNSName, s.HTTPS, s.MagicDNS, s.URL = state, authURL, dns, https, magic, url
				if state != "error" {
					s.Error = ""
				}
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// listen serves the app on the tailnet: HTTPS on :443 when the tailnet
// issues certificates, plain HTTP on :80 otherwise (still encrypted by
// WireGuard, but browsers do not treat it as a secure context).
func (t *tailnet) listen(srv *tsnet.Server, https bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.httpSrv != nil && t.tlsMode == https {
		return nil
	}
	if t.httpSrv != nil {
		_ = t.httpSrv.Close()
		t.httpSrv = nil
	}
	closeAll(t.preview)
	t.preview = nil
	var ln net.Listener
	var err error
	if https {
		ln, err = srv.ListenTLS("tcp", ":443")
	} else {
		ln, err = srv.Listen("tcp", ":80")
	}
	if err != nil {
		return err
	}
	hs := newServer(t.m.cfg.Handler)
	go func() { _ = hs.Serve(ln) }()
	t.httpSrv, t.tlsMode = hs, https
	// Previews on their own ports, with HTTPS too when the tailnet has it.
	t.preview = t.m.listenPreviews(func(port int) (net.Listener, error) {
		if https {
			return srv.ListenTLS("tcp", ":"+strconv.Itoa(port))
		}
		return srv.Listen("tcp", ":"+strconv.Itoa(port))
	})
	return nil
}

// stop shuts the node down. logout also signs it out of the tailnet and
// deletes its state, so the next start asks for a new login.
func (t *tailnet) stop(logout bool) {
	t.mu.Lock()
	srv, cancel, done, hs, pv := t.srv, t.cancel, t.done, t.httpSrv, t.preview
	t.srv, t.cancel, t.httpSrv, t.preview = nil, nil, nil, nil
	t.st = TailscaleStatus{State: "off"}
	t.mu.Unlock()
	if srv == nil {
		if logout {
			_ = os.RemoveAll(t.dir())
		}
		return
	}
	cancel()
	<-done
	if logout {
		if lc, err := srv.LocalClient(); err == nil {
			ctx, c := context.WithTimeout(context.Background(), 10*time.Second)
			_ = lc.Logout(ctx)
			c()
		}
	}
	if hs != nil {
		_ = hs.Close()
	}
	closeAll(pv)
	_ = srv.Close()
	if logout {
		_ = os.RemoveAll(t.dir())
		_ = t.m.cfg.Store.SetSetting(context.Background(), keyTSHostname, "")
	}
}

func (t *tailnet) status() TailscaleStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.st.State == "" {
		return TailscaleStatus{State: "off"}
	}
	return t.st
}

func (t *tailnet) address() (Address, bool) {
	s := t.status()
	if s.URL == "" {
		return Address{}, false
	}
	return Address{Kind: "tailscale", URL: s.URL, Secure: s.HTTPS}, true
}

// extraHosts: over plain HTTP, MagicDNS also lets devices use the short name.
func (t *tailnet) extraHosts() []string {
	s := t.status()
	if s.URL == "" || s.HTTPS || s.Hostname == "" {
		return nil
	}
	return []string{s.Hostname}
}
