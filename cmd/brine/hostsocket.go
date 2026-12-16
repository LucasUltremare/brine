package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/LucasUltremare/brine/internal/env"
)

// maxSocketPath is what fits in a Unix socket address on Linux, with its
// final NUL.
const maxSocketPath = 107

// listenHostSocket opens the endpoint's Unix socket in <data>/run, the folder
// mounted into the containers that talk to Brine (env.Spec.HostSocket).
// It holds nothing else.
func listenHostSocket(data string) (net.Listener, string, error) {
	dir, err := filepath.Abs(filepath.Join(data, "run"))
	if err != nil {
		return nil, "", err
	}
	p := filepath.Join(dir, env.SocketName)
	if len(p) > maxSocketPath {
		return nil, "", fmt.Errorf("the data folder's path is too long for a socket (%d characters, at most %d)", len(p), maxSocketPath)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", err
	}
	// Left behind when the daemon was killed.
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}
	l, err := net.Listen("unix", p)
	if err != nil {
		return nil, "", err
	}
	if err := os.Chmod(p, 0o600); err != nil {
		l.Close()
		return nil, "", err
	}
	return l, dir, nil
}

// selinuxEnforcing: SELinux does not let a container connect to a socket of
// a program outside it, so the socket is of no use there.
func selinuxEnforcing() bool {
	b, err := os.ReadFile("/sys/fs/selinux/enforce")
	return err == nil && bytes.Equal(bytes.TrimSpace(b), []byte("1"))
}
