package session

import (
	"context"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"time"
)

// windowsHome is the user's Windows home as a Linux path (/mnt/c/Users/me)
// when Brine runs in WSL, or "". It asks Windows once (cmd.exe at its fixed
// path, through WSL's interop) and keeps the answer. A var so tests can
// replace it.
var windowsHome = sync.OnceValue(func() string {
	if !inWSL() {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/mnt/c/Windows/System32/cmd.exe", "/d", "/c", "echo %USERPROFILE%")
	cmd.Dir = "/mnt/c" // a Linux folder would make cmd.exe warn about UNC paths
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return wslPath(strings.TrimSpace(string(out)))
})

func inWSL() bool {
	if _, err := os.Stat("/proc/sys/fs/binfmt_misc/WSLInterop"); err == nil {
		return true
	}
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
}

// wslPath turns a Windows path on a local drive (C:\Users\me) into its
// WSL path (/mnt/c/Users/me). Anything else (a network path, an unexpanded
// %USERPROFILE%, odd characters) gives "".
func wslPath(win string) string {
	if len(win) < 3 || win[1] != ':' || win[2] != '\\' {
		return ""
	}
	drive := win[0] | 0x20
	if drive < 'a' || drive > 'z' || strings.ContainsAny(win, "%,\n\x00/") {
		return ""
	}
	rest := strings.ReplaceAll(win[3:], `\`, "/")
	p := path.Clean("/mnt/" + string(drive) + "/" + rest)
	if !strings.HasPrefix(p, "/mnt/"+string(drive)+"/") || strings.Contains(p, "..") {
		return ""
	}
	return p
}
