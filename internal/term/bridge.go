package term

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Wire protocol on /api/v1/sessions/{id}/term:
//
//	server → client  binary  terminal output bytes
//	client → server  binary  keyboard input bytes (≤ 64 KiB per frame)
//	client → server  text    {"t":"resize","cols":C,"rows":R} | {"t":"pause"} | {"t":"resume"}
//	server → client  text    {"t":"ready"} once attached | {"t":"exit","code":N} when the attach ends
//
// Flow control uses a watermark: the client sends "pause" when
// xterm.js has too much unrendered output and "resume" when it catches up.
// While paused the daemon stops reading the PTY, so tmux slows the client
// down instead of anything being dropped.

const (
	readChunk     = 32 << 10
	maxInputFrame = 64 << 10
	pingEvery     = 25 * time.Second
	pingTimeout   = 10 * time.Second
	writeTimeout  = 15 * time.Second
)

type control struct {
	T    string `json:"t"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
	Code *int   `json:"code,omitempty"`
}

// Terminal is what Bridge needs from a PTY (an interface for tests).
type Terminal interface {
	io.ReadWriter
	Resize(cols, rows int) error
	Done() <-chan struct{}
	ExitCode() int
	Close()
}

// gate blocks the output pump while the client asks for a pause.
type gate struct {
	mu     sync.Mutex
	paused bool
	ch     chan struct{}
}

func newGate() *gate { return &gate{ch: make(chan struct{})} }

func (g *gate) set(paused bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.paused == paused {
		return
	}
	g.paused = paused
	if !paused {
		close(g.ch)
		g.ch = make(chan struct{})
	}
}

func (g *gate) wait(ctx context.Context) error {
	for {
		g.mu.Lock()
		if !g.paused {
			g.mu.Unlock()
			return nil
		}
		ch := g.ch
		g.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Bridge pumps bytes between conn and t until either side ends. preamble
// (scrollback history) is sent before live output. Bridge closes t.
func Bridge(ctx context.Context, conn *websocket.Conn, t Terminal, preamble []byte) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer t.Close()
	conn.SetReadLimit(maxInputFrame + 1024)

	var wmu sync.Mutex
	write := func(typ websocket.MessageType, b []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		wctx, c := context.WithTimeout(ctx, writeTimeout)
		defer c()
		return conn.Write(wctx, typ, b)
	}
	writeJSON := func(v control) error {
		b, _ := json.Marshal(v)
		return write(websocket.MessageText, b)
	}

	if len(preamble) > 0 {
		if err := write(websocket.MessageBinary, preamble); err != nil {
			return err
		}
	}
	if err := writeJSON(control{T: "ready"}); err != nil {
		return err
	}

	g := newGate()
	errc := make(chan error, 3)

	// PTY → client
	go func() {
		buf := make([]byte, readChunk)
		for {
			if err := g.wait(ctx); err != nil {
				errc <- err
				return
			}
			n, err := t.Read(buf)
			if n > 0 {
				if werr := write(websocket.MessageBinary, buf[:n]); werr != nil {
					errc <- werr
					return
				}
			}
			if err != nil {
				// The attach process ended (session stopped, tmux exited).
				<-t.Done()
				code := t.ExitCode()
				_ = writeJSON(control{T: "exit", Code: &code})
				errc <- io.EOF
				return
			}
		}
	}()

	// client → PTY
	go func() {
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				errc <- err
				return
			}
			if typ == websocket.MessageBinary {
				if len(data) > maxInputFrame {
					continue
				}
				if _, err := t.Write(data); err != nil {
					errc <- err
					return
				}
				continue
			}
			var c control
			if json.Unmarshal(data, &c) != nil {
				continue
			}
			switch c.T {
			case "resize":
				_ = t.Resize(c.Cols, c.Rows)
			case "pause":
				g.set(true)
			case "resume":
				g.set(false)
			}
		}
	}()

	// keepalive: a phone that vanished without closing is detected here
	go func() {
		tk := time.NewTicker(pingEvery)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				pctx, c := context.WithTimeout(ctx, pingTimeout)
				err := conn.Ping(pctx)
				c()
				if err != nil {
					errc <- err
					return
				}
			}
		}
	}()

	err := <-errc
	cancel()
	if errors.Is(err, io.EOF) {
		conn.Close(websocket.StatusNormalClosure, "session ended")
		return nil
	}
	conn.Close(websocket.StatusGoingAway, "")
	if websocket.CloseStatus(err) == websocket.StatusNormalClosure || websocket.CloseStatus(err) == websocket.StatusGoingAway {
		return nil
	}
	return err
}

// HistoryPreamble turns `tmux capture-pane -p -e` output (LF-separated
// lines, scrollback above the visible screen) into bytes for xterm.js: CRLF
// line ends, then enough blank lines to push the history into scrollback
// before tmux redraws the visible screen.
func HistoryPreamble(history string, rows int) []byte {
	history = strings.TrimRight(history, "\n")
	if strings.TrimSpace(history) == "" {
		return nil
	}
	var b strings.Builder
	b.WriteString(strings.ReplaceAll(history, "\n", "\r\n"))
	b.WriteString("\x1b[0m")
	for i := 0; i < rows; i++ {
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}
