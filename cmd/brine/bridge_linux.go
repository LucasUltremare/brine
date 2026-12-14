package main

import (
	"context"
	"net"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// podmanGateway is the gateway of rootful Podman's default network
// ("podman", usually 10.88.0.1). From a container on that network this
// address is the host, so the MCP endpoint listens there too for the Brine
// agent's container. It is not reachable from other computers.
func podmanGateway() string {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "podman", "network", "inspect", "podman",
		"--format", `{{range .Subnets}}{{.Gateway}}{{"\n"}}{{end}}`).Output()
	if err != nil {
		return ""
	}
	return pickGateway(string(out))
}

// pickGateway returns the first private IPv4 address in podman's output.
func pickGateway(out string) string {
	for _, l := range strings.Fields(out) {
		if ip := net.ParseIP(l); ip != nil && ip.To4() != nil && ip.IsPrivate() {
			return ip.String()
		}
	}
	return ""
}

// listenFreebind listens on addr even when its address is not on an
// interface yet: Podman creates its bridge with the first container, which
// may come after Brine starts (IP_FREEBIND).
func listenFreebind(addr string) (net.Listener, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		if err := c.Control(func(fd uintptr) {
			serr = syscall.SetsockoptInt(int(fd), syscall.SOL_IP, syscall.IP_FREEBIND, 1)
		}); err != nil {
			return err
		}
		return serr
	}}
	return lc.Listen(context.Background(), "tcp", addr)
}
