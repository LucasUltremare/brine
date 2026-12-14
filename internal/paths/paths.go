// Package paths resolves where Brine keeps its data.
package paths

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
)

// DataDir is BRINE_DATA_DIR if set, otherwise the OS convention:
// ~/Library/Application Support/Brine on macOS, $XDG_DATA_HOME/brine
// (default ~/.local/share/brine) elsewhere.
func DataDir() string {
	if d := os.Getenv("BRINE_DATA_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		// A system service may run without HOME: ask the user database
		// rather than fall back to a folder relative to the working one.
		if u, err := user.Current(); err == nil {
			home = u.HomeDir
		}
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Brine")
	}
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "brine")
	}
	return filepath.Join(home, ".local", "share", "brine")
}

// Socket is the daemon's control socket (owner-only).
func Socket(dataDir string) string { return filepath.Join(dataDir, "brined.sock") }

// DB is the state database.
func DB(dataDir string) string { return filepath.Join(dataDir, "brine.db") }

// Memory is the memory database (internal/memory), created only when
// memory is turned on.
func Memory(dataDir string) string { return filepath.Join(dataDir, "memory.db") }

// SessionDir holds one session's clone and home.
func SessionDir(dataDir, sessionID string) string {
	return filepath.Join(dataDir, "sessions", sessionID)
}
