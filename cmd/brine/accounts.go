package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"

	"github.com/LucasUltremare/brine/internal/accounts"
)

const accountsUsage = `usage:
  brine accounts                       list accounts and how they are connected
  brine accounts connect claude        run ` + "`claude setup-token`" + ` here, then paste the token it prints
  brine accounts connect codex|github  sign in with a one-time code (ChatGPT / GitHub)
  brine accounts token claude          paste a token from ` + "`claude setup-token`" + `
  brine accounts key claude|codex|gemini|antigravity   paste an API key (Antigravity takes a Gemini API key)
  brine accounts add github            connect one more GitHub account
  brine accounts default github-ID     the GitHub account of projects that did not choose one
  brine accounts disconnect NAME
Pasted values are read with the input hidden (or from stdin when piped).`

func accountsCmd(args []string) error {
	c := newClient()
	sub, rest := "ls", args
	if len(args) > 0 {
		sub, rest = args[0], args[1:]
	}
	one := func() (string, error) {
		if len(rest) != 1 {
			return "", errors.New(accountsUsage)
		}
		return rest[0], nil
	}
	switch sub {
	case "ls":
		var list []accounts.Info
		if err := c.do("GET", "/api/v1/accounts", nil, &list); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ACCOUNT\tSTATUS\tHOW\tSINCE")
		for _, a := range list {
			status, how, since := "not connected", "-", "-"
			if a.Connected {
				status, how = "connected", methodLabel(a.ID, a.Method)
				if a.Fingerprint != "" {
					how += " (" + a.Fingerprint + ")"
				}
				if a.ConnectedAt != nil {
					since = a.ConnectedAt.Local().Format("2006-01-02")
				}
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.ID, status, how, since)
			if len(a.GitHub) < 2 {
				continue
			}
			for _, g := range a.GitHub {
				who := "@" + g.Login
				if g.Login == "" {
					who = "unknown user"
				}
				if g.Default {
					who += " (default)"
				}
				fmt.Fprintf(tw, "  %s\tconnected\t%s\t%s\n", g.ID, who, g.ConnectedAt.Local().Format("2006-01-02"))
			}
		}
		return tw.Flush()
	case "token", "key":
		id, err := one()
		if err != nil {
			return err
		}
		method := accounts.MethodAPIKey
		prompt := "API key"
		if sub == "token" {
			method, prompt = accounts.MethodToken, "Token"
		}
		return putSecret(c, id, method, prompt)
	case "default":
		id, err := one()
		if err != nil {
			return err
		}
		if err := c.do("PUT", "/api/v1/github/default", map[string]string{"account": id}, nil); err != nil {
			return err
		}
		fmt.Println("default GitHub account:", id)
	case "connect", "add":
		id, err := one()
		if err != nil {
			return err
		}
		if sub == "add" {
			if id != accounts.GitHubID {
				return errors.New("only GitHub can have more than one account: brine accounts add github")
			}
			var list []accounts.Info
			if err := c.do("GET", "/api/v1/accounts", nil, &list); err != nil {
				return err
			}
			for _, a := range list {
				if a.ID == accounts.GitHubID && a.Connected {
					id = accounts.NewGitHubID()
					fmt.Println("Approve it in a browser signed in to the other GitHub account (a private window works).")
				}
			}
		}
		if id == "gemini" || id == "antigravity" {
			return fmt.Errorf("%s connects with a Gemini API key: brine accounts key %s", id, id)
		}
		a, err := runSignIn(c, id)
		if err != nil {
			return err
		}
		if id == "claude" {
			fmt.Println("\nCopy the token `claude setup-token` printed above (it starts with sk-ant-).")
			return putSecret(c, id, accounts.MethodToken, "Token")
		}
		if !a.Connected {
			return errors.New("the sign-in did not finish; run the command again")
		}
		fmt.Printf("%s connected.\n", a.Name)
	case "disconnect", "rm":
		id, err := one()
		if err != nil {
			return err
		}
		if err := c.do("DELETE", "/api/v1/accounts/"+id, nil, nil); err != nil {
			return err
		}
		fmt.Println("disconnected", id)
	default:
		return errors.New(accountsUsage)
	}
	return nil
}

func methodLabel(id, m string) string {
	switch m {
	case accounts.MethodToken:
		return "subscription token"
	case accounts.MethodAPIKey:
		return "API key"
	case accounts.MethodDevice:
		if accounts.IsGitHub(id) {
			return "GitHub sign-in"
		}
		return "ChatGPT sign-in"
	}
	return m
}

// runSignIn runs the account's official sign-in in a throwaway container on
// this terminal. The container goes away when it ends.
func runSignIn(c client, id string) (info accounts.Info, err error) {
	var r struct {
		Bin       string   `json:"bin"`
		Args      []string `json:"args"`
		Env       []string `json:"env"`
		Container string   `json:"container"`
	}
	if err := c.do("POST", "/api/v1/accounts/"+id+"/sign-in/command", map[string]string{}, &r); err != nil {
		return info, err
	}
	// Always tell Brine the sign-in ended: it removes the container and
	// checks whether the sign-in finished (sets the named result).
	defer func() {
		_ = c.do("POST", "/api/v1/accounts/"+id+"/sign-in/done", map[string]string{"container": r.Container}, &info)
	}()
	bin, err := exec.LookPath(r.Bin)
	if err != nil {
		return info, err
	}
	cmd := exec.Command(bin, r.Args...)
	cmd.Env = append(r.Env, "TERM="+os.Getenv("TERM"))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// Ctrl+C belongs to the sign-in inside the container, not to us.
	signal.Ignore(os.Interrupt)
	defer signal.Reset(os.Interrupt)
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		return info, err
	}
	return info, nil
}

// putSecret reads a token or key without echoing it and sends it to Brine.
func putSecret(c client, id, method, prompt string) error {
	var secret string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprintf(os.Stderr, "%s (input hidden): ", prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return err
		}
		secret = string(b)
		clear(b)
	} else {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("nothing on stdin")
		}
		secret = line
	}
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return errors.New("nothing pasted")
	}
	var a accounts.Info
	err := c.do("PUT", "/api/v1/accounts/"+id, map[string]string{"method": method, "secret": secret}, &a)
	secret = ""
	if err != nil {
		return err
	}
	fmt.Printf("%s connected (%s, %s). Sessions started from now on use it; restart running ones to switch.\n",
		a.Name, methodLabel(id, a.Method), a.Fingerprint)
	return nil
}
