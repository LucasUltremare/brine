package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CLIs on other computers: the line each one runs, and approving or
// removing them from this computer. The UI builds the same lines
// (ui/src/lib/agent.ts, remoteLine); keep them in step.

// remoteBase is Brine's best HTTPS address for other computers, and
// whether it is on a private network (Tailscale's addresses are).
func remoteBase() (string, bool) {
	var n struct {
		Addresses []struct {
			Kind   string `json:"kind"`
			URL    string `json:"url"`
			Secure bool   `json:"secure"`
		} `json:"addresses"`
	}
	if err := newClient().do("GET", "/api/v1/network", nil, &n); err != nil {
		return "", false
	}
	for _, a := range n.Addresses {
		if a.Secure && strings.HasPrefix(a.URL, "https://") {
			return a.URL, a.Kind == "tailscale"
		}
	}
	return "", false
}

// geminiPrivate lets Gemini CLI sign in to a server on a private network
// (Tailscale's 100.64.0.0/10): it refuses those unless the server's
// oauth.allowPrivateNetwork is on, and `gemini mcp add` has no flag for it.
const geminiPrivate = `node -e "const p=require('path').join(require('os').homedir(),'.gemini','settings.json'),fs=require('fs'),` +
	`s=JSON.parse(fs.readFileSync(p,'utf8'));s.mcpServers.brine.oauth={...s.mcpServers.brine.oauth,allowPrivateNetwork:true};` +
	`fs.writeFileSync(p,JSON.stringify(s,null,2))"`

// remoteLine is what to run on another computer to connect a CLI to the
// Brine at base. Claude Code refuses a name it already has, so its line
// removes the old one first; the others replace it. It signs in too.
func remoteLine(cli, base string, private bool) string {
	u := strings.TrimRight(base, "/") + "/mcp"
	switch cli {
	case "claude":
		return "claude mcp remove --scope user brine; claude mcp add --scope user --transport http brine " + u + "; claude mcp login brine"
	case "codex":
		return "codex mcp add brine --url " + u
	case "gemini":
		line := "gemini mcp add --scope user --transport http brine " + u
		if private {
			line += " && " + geminiPrivate
		}
		return line
	}
	return ""
}

type pendingSignIn struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Options   [3]int    `json:"options"`
	CreatedAt time.Time `json:"created_at"`
}

type doFunc func(method, path string, body, out any) error

// mcpApprove answers a CLI's sign-in from this computer: the owner picks
// the number its browser shows. A wrong number denies it.
func mcpApprove(args []string, do doFunc, in io.Reader, out io.Writer) error {
	var list struct {
		Requests []pendingSignIn `json:"requests"`
	}
	if err := do("GET", "/api/v1/mcp/requests", nil, &list); err != nil {
		return err
	}
	if len(list.Requests) == 0 {
		return errors.New("no CLI is waiting to connect (it waits 5 minutes after its browser opens)")
	}
	rd := bufio.NewReader(in)
	ask := func(q string) (string, error) {
		fmt.Fprint(out, q)
		s, err := rd.ReadString('\n')
		if err != nil && s == "" {
			return "", errors.New("no answer")
		}
		return strings.TrimSpace(s), nil
	}
	req := list.Requests[0]
	if len(list.Requests) > 1 {
		for i, r := range list.Requests {
			fmt.Fprintf(out, "%d. %s (asked %s ago)\n", i+1, r.Name, time.Since(r.CreatedAt).Round(time.Second))
		}
		a, err := ask("Which one? ")
		if err != nil {
			return err
		}
		i, err := strconv.Atoi(a)
		if err != nil || i < 1 || i > len(list.Requests) {
			return errors.New("no such request")
		}
		req = list.Requests[i-1]
	}
	answer := ""
	if len(args) == 1 {
		answer = args[0]
	} else {
		a, err := ask(fmt.Sprintf("%s wants to control Brine. Which number does its browser show: %d, %d or %d? (or n to deny) ",
			req.Name, req.Options[0], req.Options[1], req.Options[2]))
		if err != nil {
			return err
		}
		answer = a
	}
	n := 0
	if a := strings.ToLower(answer); a != "n" && a != "no" {
		v, err := strconv.Atoi(answer)
		if err != nil || v < 10 || v > 99 {
			return errors.New("answer with the two-digit number its browser shows, or n to deny")
		}
		n = v
	}
	var res struct {
		Approved bool `json:"approved"`
	}
	if err := do("POST", "/api/v1/mcp/requests/"+url.PathEscape(req.ID), map[string]int{"number": n}, &res); err != nil {
		return err
	}
	switch {
	case res.Approved:
		fmt.Fprintf(out, "%s is connected. Remove it any time: brine mcp connections\n", req.Name)
	case n == 0:
		fmt.Fprintln(out, "Denied.")
	default:
		return errors.New("that is not the number its browser shows: denied. Start again from the CLI if it was yours")
	}
	return nil
}

// mcpConnections lists the computers connected over OAuth.
func mcpConnections(do doFunc, out io.Writer) error {
	var list struct {
		Enabled     bool `json:"enabled"`
		Connections []struct {
			ID         string    `json:"id"`
			Name       string    `json:"name"`
			ApprovedBy string    `json:"approved_by"`
			LastUsedAt time.Time `json:"last_used_at"`
		} `json:"connections"`
	}
	if err := do("GET", "/api/v1/mcp/connections", nil, &list); err != nil {
		return err
	}
	if !list.Enabled {
		return errors.New("the MCP endpoint is off (start the daemon without --mcp-listen off)")
	}
	if len(list.Connections) == 0 {
		fmt.Fprintln(out, "No computer is connected. To connect one: brine mcp")
		return nil
	}
	for _, c := range list.Connections {
		fmt.Fprintf(out, "%s  %s  last used %s  (approved by %s)\n", c.ID, c.Name, c.LastUsedAt.Local().Format("2006-01-02 15:04"), c.ApprovedBy)
	}
	fmt.Fprintln(out, "\nRemove one: brine mcp disconnect ID")
	return nil
}
