package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

// askCmd opens the Brine agent (creating or starting it) in this terminal.
func askCmd(args []string) error {
	fs := flag.NewFlagSet("ask", flag.ExitOnError)
	cli := fs.String("cli", "claude", "claude | codex | gemini")
	fs.Parse(args)
	var x struct {
		Name string `json:"name"`
	}
	if err := newClient().do("POST", "/api/v1/agent/ask", map[string]string{"cli": *cli}, &x); err != nil {
		return err
	}
	return attachCmd([]string{x.Name})
}

func mcpCmd(args []string) error {
	sub := "config"
	if len(args) > 0 {
		sub = args[0]
	}
	var r struct {
		Token string `json:"token"`
		URL   string `json:"url"`
	}
	method := "GET"
	switch sub {
	case "token", "config":
	case "rotate":
		method = "POST"
	default:
		return errors.New("usage: brine mcp [config | token | rotate]")
	}
	if err := newClient().do(method, "/api/v1/mcp/token", nil, &r); err != nil {
		return err
	}
	if r.URL == "" {
		return errors.New("the MCP endpoint is off (start the daemon without --mcp-listen off)")
	}
	switch sub {
	case "token":
		fmt.Println(r.Token)
	case "rotate":
		fmt.Fprintln(os.Stderr, "New token issued; orchestrators using the old one must be reconnected (brine mcp config).")
	case "config":
		fmt.Printf(`Brine MCP endpoint: %s

Connect an orchestrator on this computer (the token stays out of your shell history):

  Claude Code:  claude mcp add --transport http brine %s --header "Authorization: Bearer $(brine mcp token)"
  Codex:        export BRINE_MCP_TOKEN=$(brine mcp token)
                codex mcp add brine --url %s --bearer-token-env-var BRINE_MCP_TOKEN
  Gemini CLI:   gemini mcp add --transport http brine %s --header "Authorization: Bearer $(brine mcp token)"

What the orchestrator may do without asking depends on the autonomy mode (brine autonomy).
`, r.URL, r.URL, r.URL, r.URL)
	}
	return nil
}

func autonomyCmd(args []string) error {
	c := newClient()
	var info struct {
		Mode    string `json:"mode"`
		Pending int    `json:"pending"`
	}
	if len(args) == 1 {
		if err := c.do("PUT", "/api/v1/agent", map[string]string{"mode": args[0]}, &info); err != nil {
			return err
		}
	} else if len(args) == 0 {
		if err := c.do("GET", "/api/v1/agent", nil, &info); err != nil {
			return err
		}
	} else {
		return errors.New("usage: brine autonomy [ask | assist | autopilot]")
	}
	desc := map[string]string{
		"ask":       "every action that changes something asks you first",
		"assist":    "starting sessions and typing into them is free; stopping, trashing and publishing ask",
		"autopilot": "only the hard limits ask (host commands, pushes to the default branch)",
	}
	fmt.Printf("autonomy: %s — %s\n", info.Mode, desc[info.Mode])
	if info.Pending > 0 {
		fmt.Printf("%d approval(s) waiting: brine approvals\n", info.Pending)
	}
	return nil
}

type approval struct {
	ID        string    `json:"id"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	Summary   string    `json:"summary"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

func approvalsCmd(args []string) error {
	c := newClient()
	if len(args) == 2 && (args[0] == "approve" || args[0] == "deny") {
		var a approval
		if err := c.do("POST", "/api/v1/approvals/"+args[1], map[string]bool{"approve": args[0] == "approve"}, &a); err != nil {
			return err
		}
		fmt.Printf("%s: %s\n", a.ID, a.Status)
		return nil
	}
	status := "pending"
	if len(args) == 1 && args[0] == "all" {
		status = ""
	} else if len(args) > 0 && args[0] != "ls" {
		return errors.New("usage: brine approvals [ls | all | approve ID | deny ID]")
	}
	var list []approval
	if err := c.do("GET", "/api/v1/approvals?status="+status, nil, &list); err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("Nothing waiting for your approval.")
		return nil
	}
	for _, a := range list {
		fmt.Printf("%s  %s  %s  (%s, %s)\n    %s\n", a.ID, a.Status, a.Action, a.Actor, a.CreatedAt.Local().Format("Jan 2 15:04"),
			strings.ReplaceAll(a.Summary, "\n", "\n    "))
	}
	return nil
}

func auditCmd(args []string) error {
	var list []struct {
		At      time.Time `json:"at"`
		Actor   string    `json:"actor"`
		Action  string    `json:"action"`
		Target  string    `json:"target"`
		Outcome string    `json:"outcome"`
	}
	if err := newClient().do("GET", "/api/v1/audit", nil, &list); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "WHEN\tWHO\tACTION\tTARGET\tOUTCOME")
	for _, e := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.At.Local().Format("Jan 2 15:04:05"), e.Actor, e.Action, e.Target, e.Outcome)
	}
	return tw.Flush()
}

func publishCmd(args []string) error {
	fs := flag.NewFlagSet("publish", flag.ExitOnError)
	to := fs.String("to", "", "target branch (default: the session's branch)")
	// The session may come before or after --to.
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(args[1:], args[0])
	}
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("usage: brine publish SESSION [--to BRANCH]")
	}
	var r struct {
		Result string `json:"result"`
	}
	body := map[string]string{}
	if *to != "" {
		body["to"] = *to
	}
	if err := newClient().do("POST", "/api/v1/sessions/"+fs.Arg(0)+"/publish", body, &r); err != nil {
		return err
	}
	fmt.Println(r.Result)
	return nil
}

func takeoverCmd(args []string, on bool) error {
	if len(args) != 1 {
		return errors.New("usage: brine takeover|handback SESSION")
	}
	if err := newClient().do("POST", "/api/v1/sessions/"+args[0]+"/takeover", map[string]bool{"on": on}, nil); err != nil {
		return err
	}
	if on {
		fmt.Println("You have the session; orchestrators can only read it until you hand it back.")
	} else {
		fmt.Println("Handed back to the orchestrator.")
	}
	return nil
}
