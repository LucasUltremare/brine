package term

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestClampSize(t *testing.T) {
	for _, c := range [][4]int{{0, 0, 80, 24}, {5000, 9000, MaxCols, MaxRows}, {120, 40, 120, 40}} {
		if gc, gr := ClampSize(c[0], c[1]); gc != c[2] || gr != c[3] {
			t.Errorf("ClampSize(%d,%d) = %d,%d", c[0], c[1], gc, gr)
		}
	}
}

func TestHistoryPreamble(t *testing.T) {
	if HistoryPreamble("  \n\n", 10) != nil {
		t.Fatal("blank history must produce nothing")
	}
	got := string(HistoryPreamble("a\nb\n", 3))
	if got != "a\r\nb\x1b[0m\r\n\r\n\r\n" {
		t.Fatalf("got %q", got)
	}
}

// End to end over a real PTY: `cat` echoes input; resize reaches the PTY;
// closing the process sends "exit".
func TestBridgeRoundTrip(t *testing.T) {
	ready := make(chan *PTY, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := Start("/bin/sh", []string{"-c", "stty -echo; cat"}, os.Environ(), 80, 24)
		if err != nil {
			t.Error(err)
			return
		}
		ready <- p
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		_ = Bridge(r.Context(), c, p, HistoryPreamble("old line\n", 2))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := <-ready

	// preamble, then ready
	typ, data, err := c.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || !strings.HasPrefix(string(data), "old line\x1b[0m\r\n") {
		t.Fatalf("preamble: %v %q", err, data)
	}
	typ, data, _ = c.Read(ctx)
	if typ != websocket.MessageText || !strings.Contains(string(data), `"ready"`) {
		t.Fatalf("ready: %q", data)
	}

	rs, _ := json.Marshal(control{T: "resize", Cols: 100, Rows: 30})
	c.Write(ctx, websocket.MessageText, rs)
	time.Sleep(200 * time.Millisecond)
	if err := c.Write(ctx, websocket.MessageBinary, []byte("hello brine\n")); err != nil {
		t.Fatal(err)
	}
	var echoed strings.Builder
	for !strings.Contains(echoed.String(), "hello brine") {
		typ, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read echo: %v (so far %q)", err, echoed.String())
		}
		if typ == websocket.MessageBinary {
			echoed.Write(data)
		}
	}

	// process ends -> exit message
	p.Close()
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("expected exit message: %v", err)
		}
		if typ == websocket.MessageText && strings.Contains(string(data), `"exit"`) {
			break
		}
	}
}

func TestGatePausesAndResumes(t *testing.T) {
	g := newGate()
	g.set(true)
	done := make(chan error, 1)
	go func() { done <- g.wait(context.Background()) }()
	select {
	case <-done:
		t.Fatal("wait returned while paused")
	case <-time.After(50 * time.Millisecond):
	}
	g.set(false)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not resume")
	}
}
