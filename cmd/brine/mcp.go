package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// Connecting an AI CLI to Brine. The CLI starts `brine mcp stdio`, which
// passes its requests on to the daemon and gets the token from it: there is
// no token to copy or to keep in the CLI's settings. Over SSH the same command
// connects a CLI on another computer.

const mcpUsage = "usage: brine mcp [add [claude | codex | gemini] | stdio | config | token | rotate]"

type mcpAccess struct {
	Token string `json:"token"`
	URL   string `json:"url"`
}

func getMCPAccess(method string) (mcpAccess, error) {
	var a mcpAccess
	if err := newClient().do(method, "/api/v1/mcp/token", nil, &a); err != nil {
		return a, err
	}
	if a.URL == "" {
		return a, errors.New("the MCP endpoint is off (start the daemon without --mcp-listen off)")
	}
	return a, nil
}

func mcpCmd(args []string) error {
	sub := "config"
	if len(args) > 0 {
		sub = args[0]
	}
	if len(args) > 1 && sub != "add" {
		return errors.New(mcpUsage)
	}
	switch sub {
	case "add":
		return mcpAdd(args[1:], exec.LookPath, runShown)
	case "stdio":
		return mcpStdio(os.Stdin, os.Stdout, func() (mcpAccess, error) { return getMCPAccess("GET") })
	case "token":
		a, err := getMCPAccess("GET")
		if err == nil {
			fmt.Println(a.Token)
		}
		return err
	case "rotate":
		_, err := getMCPAccess("POST")
		if err == nil {
			fmt.Fprintln(os.Stderr, "New token issued. CLIs connected with `brine mcp add` go on working; whatever kept the old token must get the new one (brine mcp token).")
		}
		return err
	case "config":
		a, err := getMCPAccess("GET")
		if err != nil {
			return err
		}
		self := selfPath()
		fmt.Printf(`Let Claude Code, Codex or Gemini CLI drive Brine.

On this computer:
  brine mcp add            (every one of them that is installed; or: brine mcp add claude)

On another computer, when you can reach this one with an SSH key:
  claude mcp add --scope user brine ssh you@this-computer %[1]s mcp stdio
  codex mcp add brine -- ssh you@this-computer %[1]s mcp stdio
  gemini mcp add --scope user brine ssh you@this-computer %[1]s mcp stdio

Anything else that speaks MCP: run "%[1]s mcp stdio", or use %[2]s
with the header "Authorization: Bearer" and the token from brine mcp token.

What it may do without asking depends on the autonomy mode (brine autonomy).
`, self, a.URL)
		return nil
	}
	return errors.New(mcpUsage)
}

// selfPath is how another program starts this brine.
func selfPath() string {
	if p, err := os.Executable(); err == nil {
		return p
	}
	return "brine"
}

// mcpClients are the CLIs `brine mcp add` connects, with their own commands.
var mcpClients = []struct {
	id, name    string
	add, remove []string
}{
	{"claude", "Claude Code", []string{"mcp", "add", "--scope", "user", "brine", "--"}, []string{"mcp", "remove", "--scope", "user", "brine"}},
	{"codex", "Codex", []string{"mcp", "add", "brine", "--"}, []string{"mcp", "remove", "brine"}},
	{"gemini", "Gemini CLI", []string{"mcp", "add", "--scope", "user", "brine"}, []string{"mcp", "remove", "--scope", "user", "brine"}},
}

func runShown(bin string, args ...string) ([]byte, error) {
	return exec.Command(bin, args...).CombinedOutput()
}

// mcpAdd connects the CLIs installed on this computer, through their own
// `mcp add`. An older connection named brine is replaced.
func mcpAdd(args []string, look func(string) (string, error), run func(string, ...string) ([]byte, error)) error {
	want := ""
	if len(args) == 1 {
		want = args[0]
	}
	known := want == ""
	for _, c := range mcpClients {
		known = known || c.id == want
	}
	if !known || len(args) > 1 {
		return errors.New("usage: brine mcp add [claude | codex | gemini]")
	}
	found := 0
	var failed []string
	for _, c := range mcpClients {
		if want != "" && c.id != want {
			continue
		}
		bin, err := look(c.id)
		if err != nil {
			if want != "" {
				return fmt.Errorf("%s is not installed on this computer", c.name)
			}
			continue
		}
		found++
		_, _ = run(bin, c.remove...) // fails when there is none
		if out, err := run(bin, append(append([]string{}, c.add...), selfPath(), "mcp", "stdio")...); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %s", c.name, strings.TrimSpace(string(out))))
			continue
		}
		fmt.Printf("%s is connected to Brine. Start it again to use it.\n", c.name)
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, "\n"))
	}
	if found == 0 {
		return errors.New("Claude Code, Codex and Gemini CLI are not installed on this computer. For one on another computer, see: brine mcp")
	}
	return nil
}

// mcpStdio speaks MCP on stdin and stdout (one JSON message a line) and
// passes each request to the daemon. Requests run side by side: one may wait
// minutes for a session or for an approval.
func mcpStdio(in io.Reader, out io.Writer, access func() (mcpAccess, error)) error {
	var (
		wg  sync.WaitGroup
		omu sync.Mutex
		amu sync.Mutex
		cur mcpAccess
	)
	reply := func(b []byte) {
		omu.Lock()
		defer omu.Unlock()
		_, _ = out.Write(append(bytes.TrimSpace(b), '\n'))
	}
	// get returns the token, asking the daemon again when old did not work.
	get := func(old string) (mcpAccess, error) {
		amu.Lock()
		defer amu.Unlock()
		if cur.Token == "" || cur.Token == old {
			a, err := access()
			if err != nil {
				return a, err
			}
			cur = a
		}
		return cur, nil
	}
	post := func(msg []byte) ([]byte, error) {
		old := ""
		for try := 0; ; try++ {
			a, err := get(old)
			if err != nil {
				return nil, err
			}
			req, err := http.NewRequest(http.MethodPost, a.URL, bytes.NewReader(msg))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+a.Token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return nil, errors.New("the brine daemon is not running (start it with `brine up`)")
			}
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			switch {
			case err != nil:
				return nil, err
			case resp.StatusCode == http.StatusUnauthorized && try == 0:
				old = a.Token // rotated meanwhile
				continue
			case resp.StatusCode >= 300:
				return nil, fmt.Errorf("Brine answered HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(b))
			}
			return b, nil
		}
	}

	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64<<10), 2<<20)
	for sc.Scan() {
		msg := bytes.Clone(bytes.TrimSpace(sc.Bytes()))
		if len(msg) == 0 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, err := post(msg)
			var m struct {
				ID json.RawMessage `json:"id"`
			}
			_ = json.Unmarshal(msg, &m)
			if len(m.ID) == 0 { // a notification gets no answer, not even an error
				return
			}
			if err != nil {
				b, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32000, "message": err.Error()}})
			}
			reply(b)
		}()
	}
	wg.Wait()
	return sc.Err()
}
