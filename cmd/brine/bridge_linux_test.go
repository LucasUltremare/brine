package main

import (
	"net"
	"testing"
)

func TestPickGateway(t *testing.T) {
	for in, want := range map[string]string{
		"10.88.0.1\n":            "10.88.0.1",
		"fd00::1\n10.88.0.1\n":   "10.88.0.1",
		"":                       "",
		"8.8.8.8\n":              "",
		"<no value>\n172.17.0.1": "172.17.0.1",
	} {
		if got := pickGateway(in); got != want {
			t.Errorf("pickGateway(%q) = %q, want %q", in, got, want)
		}
	}
}

// An address on no interface of this machine (TEST-NET-1 is never local)
// can still be listened on with IP_FREEBIND.
func TestListenFreebind(t *testing.T) {
	l, err := listenFreebind("192.0.2.123:0")
	if err != nil {
		t.Skipf("IP_FREEBIND unavailable here: %v", err)
	}
	defer l.Close()
	if _, err := net.Listen("tcp", "192.0.2.123:0"); err == nil {
		t.Log("plain listen also worked (ip_nonlocal_bind is on)")
	}
}
