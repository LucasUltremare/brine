package netx

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// CloudflareStatus describes the tunnel.
type CloudflareStatus struct {
	Enabled   bool   `json:"enabled"`
	Installed bool   `json:"installed"` // cloudflared found on this machine
	Version   string `json:"version,omitempty"`
	HasToken  bool   `json:"has_token"`
	Hostname  string `json:"hostname,omitempty"`
	State     string `json:"state"` // off, starting, connected, error, missing
	Error     string `json:"error,omitempty"`
}

// tunnel supervises `cloudflared tunnel run` for a remotely managed tunnel
// the user created in their Cloudflare dashboard. The token comes from the
// vault and reaches cloudflared only through its environment.
type tunnel struct {
	m      *Manager
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	state  string
	err    string
}

func cloudflaredPath() string {
	if p, err := exec.LookPath("cloudflared"); err == nil {
		return p
	}
	for _, p := range []string{"/opt/homebrew/bin/cloudflared", "/usr/local/bin/cloudflared", "/usr/bin/cloudflared"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func (c *tunnel) setState(state, errText string) {
	c.mu.Lock()
	changed := c.state != state || c.err != errText
	c.state, c.err = state, errText
	c.mu.Unlock()
	if changed {
		c.m.changed()
	}
}

func (c *tunnel) start(ctx context.Context) {
	c.mu.Lock()
	if c.cancel != nil {
		c.mu.Unlock()
		return
	}
	bin := cloudflaredPath()
	if bin == "" {
		c.state, c.err = "missing", "cloudflared is not installed"
		c.mu.Unlock()
		return
	}
	tok, err := c.m.cfg.Vault.Get(ctx, secretCFToken)
	if err != nil {
		c.state, c.err = "error", "no tunnel token saved"
		c.mu.Unlock()
		return
	}
	rctx, cancel := context.WithCancel(context.Background())
	c.cancel, c.done, c.state, c.err = cancel, make(chan struct{}), "starting", ""
	done := c.done
	c.mu.Unlock()
	go c.supervise(rctx, bin, string(tok), done)
}

func (c *tunnel) supervise(ctx context.Context, bin, token string, done chan struct{}) {
	defer close(done)
	backoff := 2 * time.Second
	for {
		started := time.Now()
		c.runOnce(ctx, bin, token)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > time.Minute {
			backoff = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < time.Minute {
			backoff *= 2
		}
	}
}

func (c *tunnel) runOnce(ctx context.Context, bin, token string) {
	cmd := exec.CommandContext(ctx, bin, "tunnel", "--no-autoupdate", "run")
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "TUNNEL_TOKEN=" + token}
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	stderr, err := cmd.StderrPipe()
	if err != nil {
		c.setState("error", err.Error())
		return
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		c.setState("error", err.Error())
		return
	}
	c.setState("starting", "")
	lastErr := ""
	sc := bufio.NewScanner(stderr)
	for sc.Scan() {
		line := strings.ReplaceAll(sc.Text(), token, "[token]")
		switch {
		case strings.Contains(line, "Registered tunnel connection"):
			c.setState("connected", "")
		case strings.Contains(line, " ERR "):
			lastErr = cleanCFLine(line)
		}
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return
	}
	if lastErr == "" && err != nil {
		lastErr = "cloudflared stopped: " + err.Error()
	}
	c.setState("error", lastErr)
}

// cleanCFLine keeps the message of a cloudflared log line.
func cleanCFLine(line string) string {
	if i := strings.Index(line, " ERR "); i >= 0 {
		line = strings.TrimSpace(line[i+5:])
	}
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

func (c *tunnel) stop() {
	c.mu.Lock()
	cancel, done := c.cancel, c.done
	c.cancel, c.done, c.state, c.err = nil, nil, "off", ""
	c.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (c *tunnel) status() CloudflareStatus {
	c.mu.Lock()
	state, errText := c.state, c.err
	c.mu.Unlock()
	if state == "" {
		state = "off"
	}
	s := CloudflareStatus{
		Enabled: c.m.on(keyCloudflare), Hostname: c.m.setting(keyCFHostname),
		HasToken: c.m.cfg.Vault.Has(context.Background(), secretCFToken),
		State:    state, Error: errText,
	}
	if bin := cloudflaredPath(); bin != "" {
		s.Installed = true
		s.Version = cloudflaredVersion(bin)
	}
	return s
}

var (
	cfVerMu    sync.Mutex
	cfVerCache = map[string]string{}
)

func cloudflaredVersion(bin string) string {
	cfVerMu.Lock()
	defer cfVerMu.Unlock()
	if v, ok := cfVerCache[bin]; ok {
		return v
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	v := ""
	if err == nil {
		f := strings.Fields(string(out))
		for i, w := range f {
			if w == "version" && i+1 < len(f) {
				v = f[i+1]
			}
		}
	}
	cfVerCache[bin] = v
	return v
}

func (c *tunnel) address() (Address, bool) {
	host := c.m.setting(keyCFHostname)
	if !c.m.on(keyCloudflare) || host == "" {
		return Address{}, false
	}
	return Address{Kind: "tunnel", URL: "https://" + host, Secure: true}, true
}

// ProbeResult is what "Test connection" found.
type ProbeResult struct {
	OK        bool   `json:"ok"`
	Protected bool   `json:"protected"` // Cloudflare Access answered first
	Detail    string `json:"detail"`
}

// TestCloudflare fetches https://<hostname>/api/v1/ping from the internet
// side and checks that this daemon answered (or that Cloudflare Access did).
func (m *Manager) TestCloudflare(ctx context.Context, instance string) (ProbeResult, error) {
	host := m.setting(keyCFHostname)
	if host == "" {
		return ProbeResult{}, errors.Join(ErrInput, errors.New("set your hostname first"))
	}
	client := &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://"+host+"/api/v1/ping", nil)
	resp, err := client.Do(req)
	if err != nil {
		return ProbeResult{Detail: "could not reach " + host + ": " + err.Error()}, nil
	}
	defer resp.Body.Close()
	loc := resp.Header.Get("Location")
	if strings.Contains(loc, "cloudflareaccess.com") || resp.Header.Get("Cf-Access-Domain") != "" ||
		(resp.StatusCode == 302 && strings.Contains(loc, "/cdn-cgi/access/")) {
		return ProbeResult{OK: true, Protected: true, Detail: "Reachable, and Cloudflare Access asks for sign-in first."}, nil
	}
	var body struct {
		Brine    bool   `json:"brine"`
		Instance string `json:"instance"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
	if resp.StatusCode == 200 && body.Brine && body.Instance == instance {
		return ProbeResult{OK: true, Detail: "Reachable. Tip: put Cloudflare Access in front of this hostname."}, nil
	}
	if resp.StatusCode == 200 && body.Brine {
		return ProbeResult{Detail: host + " reaches a different Brine."}, nil
	}
	return ProbeResult{Detail: host + " answered " + resp.Status + "; check the tunnel's public hostname points at http://localhost:7433."}, nil
}
