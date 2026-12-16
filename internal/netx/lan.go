package netx

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

// LANStatus describes the local-network listener.
type LANStatus struct {
	Enabled   bool     `json:"enabled"`
	Addresses []string `json:"addresses"`
	Error     string   `json:"error,omitempty"`
}

// lan listens on each private IPv4 address of this machine (not 0.0.0.0, so
// the loopback listener keeps its port and public interfaces stay closed).
// Addresses are rechecked every 30 s, because Wi-Fi changes them.
type lan struct {
	m       *Manager
	mu      sync.Mutex
	on      bool
	servers map[string]*http.Server
	preview map[string][]*http.Server // ip -> preview port servers
	err     string
	quit    chan struct{}
}

func (l *lan) start() error {
	l.mu.Lock()
	if l.on {
		l.mu.Unlock()
		return nil
	}
	l.on, l.servers, l.quit = true, map[string]*http.Server{}, make(chan struct{})
	l.preview = map[string][]*http.Server{}
	quit := l.quit
	l.mu.Unlock()
	if !l.refresh() && len(l.addresses()) == 0 {
		l.stop()
		return errors.Join(ErrInput, errors.New("this computer has no local network address right now"))
	}
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-quit:
				return
			case <-t.C:
				if l.refresh() {
					l.m.changed()
				}
			}
		}
	}()
	return nil
}

// refresh opens listeners for new addresses and closes vanished ones.
// It reports whether anything changed.
func (l *lan) refresh() bool {
	ips := privateIPv4s()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.on {
		return false
	}
	changed := false
	want := map[string]bool{}
	for _, ip := range ips {
		want[ip] = true
		if _, ok := l.servers[ip]; ok {
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(ip, strconv.Itoa(l.m.cfg.Port)))
		if err != nil {
			l.err = err.Error()
			continue
		}
		srv := newServer(l.m.cfg.Handler)
		go func() { _ = srv.Serve(ln) }()
		l.servers[ip] = srv
		l.preview[ip] = l.m.listenPreviews(func(port int) (net.Listener, error) {
			return net.Listen("tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
		})
		l.err = ""
		changed = true
	}
	for ip, srv := range l.servers {
		if !want[ip] {
			_ = srv.Close()
			closeAll(l.preview[ip])
			delete(l.preview, ip)
			delete(l.servers, ip)
			changed = true
		}
	}
	return changed
}

func (l *lan) stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.on {
		return
	}
	close(l.quit)
	for ip, srv := range l.servers {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
		_ = srv.Close() // hijacked WebSockets are not closed by Shutdown
		closeAll(l.preview[ip])
		delete(l.preview, ip)
		delete(l.servers, ip)
	}
	l.on, l.err = false, ""
}

func (l *lan) ips() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, 0, len(l.servers))
	for ip := range l.servers {
		out = append(out, ip)
	}
	sort.Strings(out)
	return out
}

func (l *lan) addresses() []Address {
	var out []Address
	for _, ip := range l.ips() {
		out = append(out, Address{Kind: "lan", URL: "http://" + net.JoinHostPort(ip, strconv.Itoa(l.m.cfg.Port))})
	}
	return out
}

func (l *lan) status() LANStatus {
	ips := l.ips()
	l.mu.Lock()
	defer l.mu.Unlock()
	if ips == nil {
		ips = []string{}
	}
	return LANStatus{Enabled: l.on, Addresses: ips, Error: l.err}
}

// privateIPv4s lists this machine's RFC 1918 addresses on interfaces that are up.
func privateIPv4s() []string {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 != nil && ip4.IsPrivate() {
				out = append(out, ip4.String())
			}
		}
	}
	sort.Strings(out)
	return out
}
