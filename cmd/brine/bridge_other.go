//go:build !linux

package main

import (
	"errors"
	"net"
)

// podmanGateway: rootful Podman with a host bridge is a Linux setup.
func podmanGateway() string { return "" }

func listenFreebind(string) (net.Listener, error) {
	return nil, errors.New("not supported on this system")
}
