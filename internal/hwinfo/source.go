package hwinfo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/LucasUltremare/brine/internal/execx"
)

var goos, goarch = runtime.GOOS, runtime.GOARCH

// ErrNotFound means a program is not installed.
var ErrNotFound = errors.New("not installed")

// Source is where detection reads from; tests replace it with fixtures.
type Source interface {
	ReadFile(name string) ([]byte, error)
	Glob(pattern string) ([]string, error)
	Exists(name string) bool
	// Run runs a program and returns its standard output, also when it
	// fails (sysctl prints what it knows and fails on unknown names).
	Run(ctx context.Context, bin string, args ...string) ([]byte, error)
}

// OSSource reads this computer.
type OSSource struct{}

func (OSSource) ReadFile(name string) ([]byte, error)  { return os.ReadFile(name) }
func (OSSource) Glob(pattern string) ([]string, error) { return filepath.Glob(pattern) }
func (OSSource) Exists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}

// Where the vendor tools live when they are not on PATH (the daemon may start
// with a short PATH; WSL keeps nvidia-smi under /usr/lib/wsl).
var extraPaths = map[string][]string{
	"nvidia-smi": {"/usr/bin/nvidia-smi", "/usr/lib/wsl/lib/nvidia-smi", "/opt/bin/nvidia-smi"},
	"rocm-smi":   {"/opt/rocm/bin/rocm-smi"},
	"sysctl":     {"/usr/sbin/sysctl", "/sbin/sysctl"},
	"vm_stat":    {"/usr/bin/vm_stat"},
}

func (OSSource) Run(ctx context.Context, bin string, args ...string) ([]byte, error) {
	path, err := exec.LookPath(bin)
	if err != nil {
		path = ""
		for _, p := range extraPaths[bin] {
			if isExecutable(p) {
				path = p
				break
			}
		}
		if path == "" {
			return nil, fmt.Errorf("%s: %w", bin, ErrNotFound)
		}
	}
	res, err := execx.OS{}.Run(ctx, path, args, execx.Opts{Timeout: 8 * time.Second, MaxBytes: 256 << 10})
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s: %w", bin, err)
	case res.TimedOut:
		return res.Stdout, fmt.Errorf("%s timed out", bin)
	case res.Code != 0:
		msg := execx.LastLine(res.Stderr)
		if msg == "" {
			msg = execx.LastLine(res.Stdout)
		}
		return res.Stdout, fmt.Errorf("%s failed (exit %d): %s", bin, res.Code, msg)
	}
	return res.Stdout, nil
}

func isExecutable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
}
