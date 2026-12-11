package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/LucasUltremare/brine/internal/netx"
	"github.com/LucasUltremare/brine/internal/paths"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// splitName pulls a leading positional NAME out of args so flags may follow it.
func splitName(args []string) (string, []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return "", args
}

// ---------- brine (no arguments) / brine open ----------

func daemonRunning() bool {
	var h map[string]any
	return newClient().do("GET", "/api/v1/health", nil, &h) == nil
}

// startDaemon runs `brine up` in the background, logging to the data dir.
func startDaemon() error {
	data := paths.DataDir()
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	logf, err := os.OpenFile(filepath.Join(data, "brined.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, "up")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // survives this terminal
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	for i := 0; i < 100; i++ {
		if daemonRunning() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("the daemon did not start; see %s", filepath.Join(data, "brined.log"))
}

// startCmd starts the daemon in the background if it is not running (used by
// the desktop app and login items).
func startCmd() error {
	if daemonRunning() {
		return nil
	}
	return startDaemon()
}

func hasDisplay() bool {
	if runtime.GOOS == "darwin" || isWSL() {
		return os.Getenv("SSH_CONNECTION") == ""
	}
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

// openCmd starts the daemon if needed and opens the web UI. Without a screen
// (a server over SSH) it shows a pairing QR instead.
func openCmd(args []string) error {
	if !daemonRunning() {
		fmt.Println("Starting Brine…")
		if err := startDaemon(); err != nil {
			return err
		}
	}
	if hasDisplay() {
		fmt.Println("Opening Brine in your browser. (`brine pair` adds a phone.)")
		return uiCmd([]string{"--open"})
	}
	fmt.Println("No screen here. Open Brine from another device:")
	return pairCmd(nil)
}

// ---------- pairing and devices ----------

func pairCmd(args []string) error {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	base := fs.String("base", "", "address the device will open (default: the best one)")
	view := fs.Bool("view", false, "view only: the device can watch sessions and get notifications, not type or change anything")
	fs.Parse(args)
	body := map[string]string{}
	if *view {
		body["role"] = "view"
	}
	if *base != "" {
		body["base"] = *base
	}
	var r struct {
		Code      string         `json:"code"`
		ExpiresAt time.Time      `json:"expires_at"`
		URL       string         `json:"url"`
		QRText    string         `json:"qr_text"`
		Addresses []netx.Address `json:"addresses"`
	}
	if err := newClient().do("POST", "/api/v1/pair/code?text=1", body, &r); err != nil {
		return err
	}
	onlyLocal := true
	for _, a := range r.Addresses {
		if a.Kind != "local" {
			onlyLocal = false
		}
	}
	if onlyLocal {
		fmt.Println("Brine is only reachable from this computer. Turn on local network or Tailscale first:")
		fmt.Println("  brine net lan on        (same Wi-Fi; not encrypted)")
		fmt.Println("  brine net tailscale on  (anywhere; HTTPS)")
		fmt.Println()
	}
	if r.QRText != "" {
		fmt.Print(r.QRText)
	}
	fmt.Printf("\nScan the code, or open %s and type %s\n", r.URL, r.Code)
	fmt.Printf("The code works once and expires at %s.\n", r.ExpiresAt.Local().Format("15:04"))
	if *view {
		fmt.Println("The device will be view only: it can watch and get notifications, not type or change anything.")
	}
	return nil
}

func devicesCmd(args []string) error {
	c := newClient()
	sub, rest := "ls", args
	if len(args) > 0 {
		sub, rest = args[0], args[1:]
	}
	switch sub {
	case "ls":
		var r struct {
			Devices []store.Device `json:"devices"`
		}
		if err := c.do("GET", "/api/v1/devices", nil, &r); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tPAIRED\tLAST SEEN")
		for _, d := range r.Devices {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", d.ID, d.Name, d.CreatedAt.Local().Format("2006-01-02"), ago(d.LastSeenAt))
		}
		tw.Flush()
	case "revoke":
		if len(rest) != 1 {
			return errors.New("usage: brine devices revoke ID")
		}
		if err := c.do("DELETE", "/api/v1/devices/"+rest[0], nil, nil); err != nil {
			return err
		}
		fmt.Println("revoked", rest[0])
	default:
		return errors.New("usage: brine devices [ls | revoke ID]")
	}
	return nil
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// ---------- attach and top ----------

// attachCmd replaces this process with the session's terminal.
func attachCmd(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: brine attach NAME")
	}
	var r struct {
		Session string   `json:"session"`
		Bin     string   `json:"bin"`
		Args    []string `json:"args"`
		Env     []string `json:"env"`
	}
	if err := newClient().do("GET", "/api/v1/sessions/"+args[0]+"/attach", nil, &r); err != nil {
		return err
	}
	bin, err := exec.LookPath(r.Bin)
	if err != nil {
		return err
	}
	env := os.Environ()
	if r.Env != nil {
		env = append(r.Env, "TERM="+os.Getenv("TERM"))
	}
	fmt.Fprintf(os.Stderr, "Attached to %s. Close this terminal to leave; the session keeps running.\n", r.Session)
	return syscall.Exec(bin, append([]string{filepath.Base(bin)}, r.Args...), env)
}

// topCmd shows live sessions until Ctrl+C.
func topCmd(args []string) error {
	c := newClient()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	out := bufio.NewWriter(os.Stdout)
	fmt.Fprint(out, "\x1b[?1049h\x1b[?25l") // alternate screen, hide cursor
	out.Flush()
	defer func() { fmt.Print("\x1b[?25h\x1b[?1049l") }()
	for {
		var vs []session.View
		err := c.do("GET", "/api/v1/sessions?stats=1", nil, &vs)
		fmt.Fprint(out, "\x1b[H\x1b[2J")
		fmt.Fprintf(out, "\x1b[1mBrine\x1b[0m  %s   (Ctrl+C to quit)\n\n", time.Now().Format("15:04:05"))
		if err != nil {
			fmt.Fprintln(out, "  ", err)
		} else {
			renderTop(out, vs)
		}
		out.Flush()
		select {
		case <-sig:
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

var statusColor = map[string]string{
	"running": "\x1b[32m", "paused": "\x1b[33m", "creating": "\x1b[36m", "error": "\x1b[31m", "stopped": "\x1b[90m",
}

func renderTop(w io.Writer, vs []session.View) {
	if len(vs) == 0 {
		fmt.Fprintln(w, "  No sessions. Start one with `brine session new --project P --cli claude`.")
		return
	}
	sort.SliceStable(vs, func(i, j int) bool { return vs[i].Status == "running" && vs[j].Status != "running" })
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	// Every STATUS cell carries the same 9 bytes of colour codes, so tabwriter,
	// which counts them as text, still lines the columns up.
	fmt.Fprintln(tw, "  NAME\tCLI\t\x1b[39mSTATUS\x1b[0m\tCPU\tMEM\tPROJECT\tBRANCH")
	for _, v := range vs {
		cpu, mem := "-", "-"
		if v.Stats != nil {
			cpu = fmt.Sprintf("%.0f%%", v.Stats.CPUPercent)
			mem = fmt.Sprintf("%d MiB", v.Stats.MemBytes>>20)
		}
		color, ok := statusColor[v.Status]
		if !ok {
			color = "\x1b[39m"
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s%s\x1b[0m\t%s\t%s\t%s\t%s\n", v.Name, v.CLI, color, v.Status, cpu, mem, v.Project, v.Branch)
	}
	tw.Flush()
}

// ---------- folders ----------

func folderCmd(args []string) error {
	c := newClient()
	sub, rest := "ls", args
	if len(args) > 0 {
		sub, rest = args[0], args[1:]
	}
	switch sub {
	case "ls":
		var fs []store.Folder
		if err := c.do("GET", "/api/v1/folders", nil, &fs); err != nil {
			return err
		}
		for _, f := range fs {
			indent := ""
			if f.ParentID != "" {
				indent = "  └ "
			}
			fmt.Printf("%s%s  (%s)\n", indent, f.Name, f.ID)
		}
	case "add":
		name, rest := splitName(rest)
		fl := flag.NewFlagSet("folder add", flag.ExitOnError)
		parent := fl.String("parent", "", "parent folder id")
		fl.Parse(rest)
		if name == "" {
			return errors.New("usage: brine folder add NAME [--parent ID]")
		}
		var f store.Folder
		if err := c.do("POST", "/api/v1/folders", map[string]string{"name": name, "parent_id": *parent}, &f); err != nil {
			return err
		}
		fmt.Printf("folder %s (%s)\n", f.Name, f.ID)
	case "rm":
		if len(rest) != 1 {
			return errors.New("usage: brine folder rm ID   (what it holds moves to the top level)")
		}
		return c.do("DELETE", "/api/v1/folders/"+rest[0], nil, nil)
	case "mv":
		if len(rest) != 3 || (rest[0] != "session" && rest[0] != "project") {
			return errors.New(`usage: brine folder mv session|project NAME FOLDER_ID   ("-" for the top level)`)
		}
		folder := rest[2]
		if folder == "-" {
			folder = ""
		}
		path := "/api/v1/sessions/"
		if rest[0] == "project" {
			path = "/api/v1/projects/"
		}
		return c.do("PUT", path+rest[1]+"/folder", map[string]string{"folder_id": folder}, nil)
	default:
		return errors.New("usage: brine folder [ls | add NAME [--parent ID] | rm ID | mv session|project NAME FOLDER_ID]")
	}
	return nil
}

// ---------- trash ----------

func trashCmd(args []string) error {
	c := newClient()
	sub, rest := "ls", args
	if len(args) > 0 {
		sub, rest = args[0], args[1:]
	}
	switch sub {
	case "ls":
		var vs []session.View
		if err := c.do("GET", "/api/v1/trash", nil, &vs); err != nil {
			return err
		}
		var u session.Usage
		_ = c.do("GET", "/api/v1/storage", nil, &u)
		if len(vs) == 0 {
			fmt.Println("The trash is empty.")
			return nil
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tPROJECT\tBRANCH\tTRASHED\tSIZE")
		for _, v := range vs {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", v.Name, v.Project, v.Branch, ago(*v.TrashedAt), human(u.Sessions[v.ID]))
		}
		tw.Flush()
	case "restore":
		if len(rest) != 1 {
			return errors.New("usage: brine trash restore NAME")
		}
		var x store.Session
		if err := c.do("POST", "/api/v1/sessions/"+rest[0]+"/restore", nil, &x); err != nil {
			return err
		}
		fmt.Printf("%s restored (%s)\n", x.Name, x.Status)
	case "empty":
		var r struct {
			Purged []string `json:"purged"`
		}
		if err := c.do("DELETE", "/api/v1/trash", nil, &r); err != nil {
			return err
		}
		fmt.Printf("deleted for good: %s\n", strings.Join(r.Purged, ", "))
	default:
		return errors.New("usage: brine trash [ls | restore NAME | empty]")
	}
	return nil
}

func human(b int64) string {
	const u = 1024
	switch {
	case b >= u*u*u:
		return fmt.Sprintf("%.1f GB", float64(b)/(u*u*u))
	case b >= u*u:
		return fmt.Sprintf("%.0f MB", float64(b)/(u*u))
	case b >= u:
		return fmt.Sprintf("%.0f KB", float64(b)/u)
	}
	return fmt.Sprintf("%d B", b)
}

// ---------- network ----------

func netCmd(args []string) error {
	c := newClient()
	if len(args) == 0 || args[0] == "status" {
		var st netx.Status
		if err := c.do("GET", "/api/v1/network", nil, &st); err != nil {
			return err
		}
		onoff := map[bool]string{true: "on", false: "off"}
		fmt.Printf("Local network  %s\n", strings.TrimSpace(onoff[st.LAN.Enabled]+"  "+strings.Join(st.LAN.Addresses, " ")))
		ts := st.Tailscale
		fmt.Printf("Tailscale      %s\n", strings.TrimSpace(onoff[ts.Enabled]+"  "+detail(ts.Enabled, ts.State, ts.URL)))
		if ts.AuthURL != "" {
			fmt.Printf("               sign in: %s\n", ts.AuthURL)
		}
		if ts.State == "running" && !ts.HTTPS {
			fmt.Println("               turn on MagicDNS and HTTPS Certificates in the Tailscale admin console for HTTPS")
		}
		cf := st.Cloudflare
		fmt.Printf("Cloudflare     %s\n", strings.TrimSpace(onoff[cf.Enabled]+"  "+detail(cf.Enabled, cf.State, cf.Hostname)))
		if cf.Error != "" {
			fmt.Printf("               %s\n", cf.Error)
		}
		fmt.Println("\nAddresses:")
		for _, a := range st.Addresses {
			fmt.Printf("  %-10s %s\n", a.Kind, a.URL)
		}
		return nil
	}
	on := func(v string) (bool, error) {
		switch v {
		case "on":
			return true, nil
		case "off":
			return false, nil
		}
		return false, errors.New("say on or off")
	}
	var st netx.Status
	switch args[0] {
	case "lan":
		if len(args) != 2 {
			return errors.New("usage: brine net lan on|off")
		}
		v, err := on(args[1])
		if err != nil {
			return err
		}
		if err := c.do("PATCH", "/api/v1/network", map[string]any{"lan": v}, &st); err != nil {
			return err
		}
	case "tailscale":
		if len(args) != 2 {
			return errors.New("usage: brine net tailscale on|off|logout")
		}
		if args[1] == "logout" {
			if err := c.do("POST", "/api/v1/network/tailscale/logout", nil, &st); err != nil {
				return err
			}
			break
		}
		v, err := on(args[1])
		if err != nil {
			return err
		}
		if err := c.do("PATCH", "/api/v1/network", map[string]any{"tailscale": v}, &st); err != nil {
			return err
		}
		if v {
			fmt.Println("Tailscale is starting; `brine net` shows the sign-in link in a few seconds.")
		}
	case "cloudflare":
		fl := flag.NewFlagSet("net cloudflare", flag.ExitOnError)
		host := fl.String("hostname", "", "the public hostname you routed to http://localhost:7433")
		tokenStdin := fl.Bool("token-stdin", false, "read the tunnel token from stdin (never pass it as an argument)")
		state, rest := splitName(args[1:])
		fl.Parse(rest)
		if state == "test" {
			var r netx.ProbeResult
			if err := c.do("POST", "/api/v1/network/cloudflare/test", nil, &r); err != nil {
				return err
			}
			fmt.Println(r.Detail)
			return nil
		}
		v, err := on(state)
		if err != nil {
			return errors.New("usage: brine net cloudflare on|off|test [--hostname H] [--token-stdin]")
		}
		cfReq := map[string]any{"enabled": v, "hostname": *host}
		if *host == "" {
			var cur netx.Status
			if err := c.do("GET", "/api/v1/network", nil, &cur); err != nil {
				return err
			}
			cfReq["hostname"] = cur.Cloudflare.Hostname
		}
		if *tokenStdin {
			b, err := io.ReadAll(io.LimitReader(os.Stdin, 8192))
			if err != nil {
				return err
			}
			cfReq["token"] = strings.TrimSpace(string(b))
		}
		if err := c.do("PATCH", "/api/v1/network", map[string]any{"cloudflare": cfReq}, &st); err != nil {
			return err
		}
	default:
		return errors.New("usage: brine net [status | lan on|off | tailscale on|off|logout | cloudflare on|off|test]")
	}
	return netCmd(nil)
}

// detail is the state and address shown after on/off, when there is one.
func detail(enabled bool, state, where string) string {
	if !enabled {
		return ""
	}
	return strings.TrimSpace(state + "  " + where)
}
