package main

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRelay(t *testing.T) {
	dir, err := os.MkdirTemp("", "brine-relay") // t.TempDir can be too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "brine.sock")
	serve := func(answer string) *http.Server {
		l, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			_, _ = io.WriteString(w, answer+" "+r.URL.Path+" "+string(b))
		})}
		go func() { _ = s.Serve(l) }()
		return s
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go relay(l, socket)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	post := func() (string, error) {
		r, err := client.Post("http://"+l.Addr().String()+"/llm", "text/plain", strings.NewReader("hi"))
		if err != nil {
			return "", err
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		return string(b), err
	}

	if _, err := post(); err == nil {
		t.Fatal("answered without a daemon")
	}
	// The daemon restarts: the same relay reaches the new socket.
	for _, name := range []string{"first", "second"} {
		s := serve(name)
		if got, err := post(); err != nil || got != name+" /llm hi" {
			t.Fatalf("%s: %q %v", name, got, err)
		}
		_ = s.Close()
	}
}
