package main

import (
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// isWSL reports whether brine runs inside Windows' WSL (the supported way to
// run Brine on Windows).
func isWSL() bool {
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return wslFrom(runtime.GOOS, os.Getenv("WSL_DISTRO_NAME"), string(b))
}

func wslFrom(goos, distro, osrelease string) bool {
	if goos != "linux" {
		return false
	}
	return distro != "" || strings.Contains(strings.ToLower(osrelease), "microsoft")
}

// openURL opens a link in the user's browser. Inside WSL that is the Windows
// browser.
func openURL(link string) error {
	switch {
	case runtime.GOOS == "darwin":
		return exec.Command("open", link).Start()
	case isWSL():
		// Wait for the Windows side: when brine exits first, WSL ends the
		// interop process before it reaches the browser. Both return at once.
		if p, err := exec.LookPath("wslview"); err == nil {
			return exec.Command(p, link).Run()
		}
		// cmd's `start` opens the default browser. The link is ours (an
		// address and a hex token), so it carries no cmd metacharacters.
		c := exec.Command("cmd.exe", "/c", "start", "", link)
		if st, err := os.Stat("/mnt/c"); err == nil && st.IsDir() {
			c.Dir = "/mnt/c" // cmd.exe refuses a WSL path as its folder
		}
		return c.Run()
	default:
		return exec.Command("xdg-open", link).Start()
	}
}

// bridgeIP is the address of the docker0 bridge on a Linux Docker Engine host.
// There, host.docker.internal (host-gateway) is this address, so the MCP
// endpoint must also listen on it for the Brine agent's container to reach it.
// It is not reachable from other computers.
func bridgeIP(addrs func(iface string) ([]net.Addr, error)) string {
	as, err := addrs("docker0")
	if err != nil {
		return ""
	}
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			return n.IP.String()
		}
	}
	return ""
}

func ifaceAddrs(name string) ([]net.Addr, error) {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return nil, err
	}
	return i.Addrs()
}
