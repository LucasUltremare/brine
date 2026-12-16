package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRemoteLine(t *testing.T) {
	const b = "https://brine.example.com/"
	for cli, want := range map[string]string{
		"claude": "claude mcp remove --scope user brine; claude mcp add --scope user --transport http brine https://brine.example.com/mcp; claude mcp login brine",
		"codex":  "codex mcp add brine --url https://brine.example.com/mcp",
		"gemini": "gemini mcp add --scope user --transport http brine https://brine.example.com/mcp",
	} {
		if got := remoteLine(cli, b, false); got != want {
			t.Errorf("%s: %q", cli, got)
		}
	}
	// On Tailscale, Gemini CLI needs its private-network switch.
	g := remoteLine("gemini", "https://brine-x.tail1.ts.net", true)
	if !strings.HasPrefix(g, "gemini mcp add --scope user --transport http brine https://brine-x.tail1.ts.net/mcp && node -e ") ||
		!strings.Contains(g, "allowPrivateNetwork:true") {
		t.Fatalf("gemini on tailscale: %q", g)
	}
	// ui/src/lib/agent.test.ts expects this exact text too.
	const geminiTS = "gemini mcp add --scope user --transport http brine https://b.ts.net/mcp && " +
		`node -e "const p=require('path').join(require('os').homedir(),'.gemini','settings.json'),fs=require('fs'),` +
		`s=JSON.parse(fs.readFileSync(p,'utf8'));s.mcpServers.brine.oauth={...s.mcpServers.brine.oauth,allowPrivateNetwork:true};` +
		`fs.writeFileSync(p,JSON.stringify(s,null,2))"`
	if got := remoteLine("gemini", "https://b.ts.net", true); got != geminiTS {
		t.Fatalf("gemini line: %q", got)
	}
	if remoteLine("claude", b, true) != remoteLine("claude", b, false) {
		t.Fatal("only Gemini needs the switch")
	}
}

// fakeDaemon answers the approval API like the daemon.
type fakeDaemon struct {
	reqs     []pendingSignIn
	answered map[string]int
	right    int
}

func (f *fakeDaemon) do(method, path string, body, out any) error {
	switch {
	case method == "GET" && path == "/api/v1/mcp/requests":
		b, _ := json.Marshal(map[string]any{"requests": f.reqs})
		return json.Unmarshal(b, out)
	case method == "POST" && strings.HasPrefix(path, "/api/v1/mcp/requests/"):
		n := body.(map[string]int)["number"]
		f.answered[strings.TrimPrefix(path, "/api/v1/mcp/requests/")] = n
		b, _ := json.Marshal(map[string]bool{"approved": n == f.right})
		return json.Unmarshal(b, out)
	}
	return errors.New("unexpected " + method + " " + path)
}

func TestMCPApprove(t *testing.T) {
	now := time.Now()
	f := &fakeDaemon{answered: map[string]int{}, right: 42}
	var out strings.Builder
	if err := mcpApprove(nil, f.do, strings.NewReader(""), &out); err == nil || !strings.Contains(err.Error(), "no CLI is waiting") {
		t.Fatalf("none waiting: %v", err)
	}
	f.reqs = []pendingSignIn{{ID: "r1", Name: "Codex", Options: [3]int{17, 42, 88}, CreatedAt: now}}
	out.Reset()
	if err := mcpApprove(nil, f.do, strings.NewReader("42\n"), &out); err != nil || f.answered["r1"] != 42 {
		t.Fatalf("approve: %v %v", err, f.answered)
	}
	if !strings.Contains(out.String(), "17, 42 or 88") || !strings.Contains(out.String(), "Codex is connected") {
		t.Fatalf("output: %q", out.String())
	}
	// A wrong number is an error (it denied the request).
	if err := mcpApprove([]string{"17"}, f.do, strings.NewReader(""), &out); err == nil || f.answered["r1"] != 17 {
		t.Fatalf("wrong number: %v", err)
	}
	// n denies; nonsense is refused before anything is sent.
	if err := mcpApprove(nil, f.do, strings.NewReader("n\n"), &out); err != nil || f.answered["r1"] != 0 {
		t.Fatalf("deny: %v %v", err, f.answered)
	}
	f.answered = map[string]int{}
	if err := mcpApprove([]string{"7"}, f.do, strings.NewReader(""), &out); err == nil || len(f.answered) != 0 {
		t.Fatalf("one digit: %v", err)
	}
	// Several waiting: choose which one first.
	f.reqs = append(f.reqs, pendingSignIn{ID: "r2", Name: "Gemini CLI", Options: [3]int{11, 22, 33}, CreatedAt: now})
	if err := mcpApprove(nil, f.do, strings.NewReader("2\n42\n"), &out); err != nil || f.answered["r2"] != 42 {
		t.Fatalf("second request: %v %v", err, f.answered)
	}
}

func TestMCPConnections(t *testing.T) {
	var out strings.Builder
	do := func(_, _ string, _, o any) error {
		return json.Unmarshal([]byte(`{"enabled":true,"connections":[{"id":"m-1","name":"Codex","approved_by":"user (Phone)","last_used_at":"2026-12-16T10:00:00Z"}]}`), o)
	}
	if err := mcpConnections(do, &out); err != nil || !strings.Contains(out.String(), "m-1  Codex") {
		t.Fatalf("list: %v %q", err, out.String())
	}
	off := func(_, _ string, _, o any) error {
		return json.Unmarshal([]byte(`{"enabled":false,"connections":[]}`), o)
	}
	if err := mcpConnections(off, &out); err == nil {
		t.Fatal("off, and no error")
	}
}
