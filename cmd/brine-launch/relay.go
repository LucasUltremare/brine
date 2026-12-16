package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

// With rootless Podman a container can only reach Brine's endpoint over the
// network when the host's whole loopback is opened to it. Instead the daemon
// mounts a Unix socket, and the container's main process relays this
// container-only address to it, since the CLIs speak HTTP over TCP. The relay
// adds no access: the endpoint still asks every request for its token.
//
// Must match internal/env (SocketDir, SocketName, SocketURL).
const (
	relaySocket = "/run/brine/brine.sock"
	relayAddr   = "127.0.0.1:7434"
)

// startRelay starts the relay when the daemon asked for it.
func startRelay() error {
	if os.Getenv("BRINE_RELAY") == "" {
		return nil
	}
	l, err := net.Listen("tcp", relayAddr)
	if err != nil {
		return fmt.Errorf("relay to Brine: %w", err)
	}
	go relay(l, relaySocket)
	return nil
}

func relay(l net.Listener, socket string) {
	for {
		c, err := l.Accept()
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		go func() {
			defer c.Close()
			// Dialled per connection: a restarted daemon has a new socket.
			up, err := net.DialTimeout("unix", socket, 5*time.Second)
			if err != nil {
				return
			}
			defer up.Close()
			done := make(chan struct{}, 2)
			pipe := func(dst, src net.Conn) {
				_, _ = io.Copy(dst, src)
				if w, ok := dst.(interface{ CloseWrite() error }); ok {
					_ = w.CloseWrite()
				}
				done <- struct{}{}
			}
			go pipe(up, c)
			go pipe(c, up)
			<-done
			<-done
		}()
	}
}
