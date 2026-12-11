package main

import (
	"errors"
	"net"
	"testing"
)

func TestWSL(t *testing.T) {
	if !wslFrom("linux", "Ubuntu", "") || !wslFrom("linux", "", "5.15.167.4-microsoft-standard-WSL2") {
		t.Fatal("WSL not detected")
	}
	if wslFrom("linux", "", "6.8.0-45-generic") || wslFrom("darwin", "Ubuntu", "microsoft") {
		t.Fatal("WSL detected where there is none")
	}
}

func TestBridgeIP(t *testing.T) {
	_, n, _ := net.ParseCIDR("172.17.0.1/16")
	n.IP = net.ParseIP("172.17.0.1").To4()
	_, v6, _ := net.ParseCIDR("fe80::1/64")
	got := bridgeIP(func(string) ([]net.Addr, error) { return []net.Addr{v6, n}, nil })
	if got != "172.17.0.1" {
		t.Fatalf("bridge: %q", got)
	}
	if bridgeIP(func(string) ([]net.Addr, error) { return nil, errors.New("no docker0") }) != "" {
		t.Fatal("no bridge should give no address")
	}
	_, pub, _ := net.ParseCIDR("8.8.8.8/32")
	if bridgeIP(func(string) ([]net.Addr, error) { return []net.Addr{pub}, nil }) != "" {
		t.Fatal("a public address must never be used")
	}
}
