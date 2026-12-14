package env

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/LucasUltremare/brine/internal/execx"
)

// Order is the runtime preference for an OS: Podman rootless first on Linux,
// Docker-compatible first elsewhere (on macOS that is Docker Desktop,
// OrbStack or Colima).
func Order(goos string) []string {
	if goos == "linux" {
		return []string{"podman", "docker"}
	}
	return []string{"docker", "podman"}
}

// searchDirs are added to PATH lookups: a daemon started by launchd or
// systemd does not inherit the user's shell PATH.
func searchDirs() []string {
	home, _ := os.UserHomeDir()
	return []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin",
		filepath.Join(home, ".orbstack", "bin"), filepath.Join(home, ".rd", "bin")}
}

func find(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, d := range searchDirs() {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// Choose returns the first runtime that responds. preferred ("podman",
// "docker" or "") overrides the OS order; BRINE_RUNTIME does the same.
func Choose(ctx context.Context, preferred string) (Backend, Info, error) {
	order := Order(runtime.GOOS)
	if p := strings.TrimSpace(preferred); p != "" {
		order = []string{p}
	} else if p := strings.TrimSpace(os.Getenv("BRINE_RUNTIME")); p != "" {
		order = []string{p}
	}
	var reasons []string
	for _, name := range order {
		if name != "podman" && name != "docker" {
			return nil, Info{}, fmt.Errorf("unknown runtime %q (use podman or docker)", name)
		}
		bin := find(name)
		if bin == "" {
			reasons = append(reasons, name+": not installed")
			continue
		}
		b := NewOCI(bin, name == "podman", execx.OS{}, RuntimeEnv())
		info, err := b.Detect(ctx)
		if err != nil {
			reasons = append(reasons, name+": "+err.Error())
			continue
		}
		return b, info, nil
	}
	return nil, Info{}, errors.New("no container runtime available (" + strings.Join(reasons, "; ") + ")")
}
