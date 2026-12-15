package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMCPStdio(t *testing.T) {
	slow := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer new" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m struct {
			ID     json.RawMessage
			Method string
		}
		_ = json.Unmarshal(b, &m)
		if len(m.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if m.Method == "slow" {
			<-slow // until the fast one is out
		}
		fmt.Fprintf(w, "{\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%q}\n", m.ID, m.Method)
	}))
	defer ts.Close()
	var asked atomic.Int32
	access := func() (mcpAccess, error) {
		if asked.Add(1) == 1 {
			return mcpAccess{Token: "old", URL: ts.URL}, nil // rotated since
		}
		return mcpAccess{Token: "new", URL: ts.URL}, nil
	}
	in := `{"jsonrpc":"2.0","id":1,"method":"slow"}` + "\n\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":"b","method":"fast"}` + "\n"
	var out bytes.Buffer
	w := writerFunc(func(p []byte) (int, error) {
		if bytes.Contains(p, []byte(`"fast"`)) {
			defer close(slow)
		}
		return out.Write(p)
	})
	if err := mcpStdio(strings.NewReader(in), w, access); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"fast"`) || !strings.Contains(lines[1], `"id":1`) {
		t.Fatalf("answers: %q", lines)
	}
	if strings.Contains(out.String(), "old") || asked.Load() != 2 {
		t.Fatalf("asked %d times, %q", asked.Load(), out.String())
	}

	out.Reset()
	down := func() (mcpAccess, error) { return mcpAccess{}, errors.New("not running") }
	_ = mcpStdio(strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"initialize"}`+"\n"+`{"jsonrpc":"2.0","method":"x"}`+"\n"), &out, down)
	if s := out.String(); strings.Count(s, "\n") != 1 || !strings.Contains(s, `"id":7`) || !strings.Contains(s, "not running") {
		t.Fatalf("daemon down: %q", s)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestMCPAdd(t *testing.T) {
	var ran []string
	run := func(bin string, args ...string) ([]byte, error) {
		ran = append(ran, bin+" "+strings.Join(args, " "))
		if args[1] == "remove" {
			return nil, errors.New("none")
		}
		return nil, nil
	}
	look := func(n string) (string, error) {
		if n == "codex" {
			return "", errors.New("no")
		}
		return "/bin/" + n, nil
	}
	if err := mcpAdd(nil, look, run); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 4 || !strings.HasPrefix(ran[1], "/bin/claude mcp add --scope user brine -- /") || !strings.HasSuffix(ran[1], " mcp stdio") ||
		!strings.HasPrefix(ran[3], "/bin/gemini mcp add --scope user brine /") {
		t.Fatalf("ran %q", ran)
	}
	if err := mcpAdd([]string{"codex"}, look, run); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("codex: %v", err)
	}
	if err := mcpAdd([]string{"rm"}, look, run); err == nil {
		t.Fatal("unknown CLI accepted")
	}
	none := func(string) (string, error) { return "", errors.New("no") }
	if err := mcpAdd(nil, none, run); err == nil {
		t.Fatal("nothing installed, and no error")
	}
	bad := func(_ string, args ...string) ([]byte, error) { return []byte("boom"), errors.New("exit 1") }
	if err := mcpAdd([]string{"claude"}, look, bad); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("failure: %v", err)
	}
}
