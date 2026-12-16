package main

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestListenHostSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("only used on Linux")
	}
	data, err := os.MkdirTemp("", "brine-sock")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(data)
	l, dir, err := listenHostSocket(data)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 || dir != filepath.Join(data, "run") {
		t.Fatalf("folder %s: %v %v", dir, fi, err)
	}
	// A daemon that was killed leaves its socket file: the next one takes over.
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	l, _, err = listenHostSocket(data)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if _, _, err := listenHostSocket(filepath.Join(data, strings.Repeat("x", 120))); err == nil {
		t.Fatal("a path that does not fit in a socket address")
	}
}
