package api

import (
	"strings"
	"testing"
)

const fakeTok = "sk-ant-oat01-" + "Ab3_dE-fGh1JkLmNoPqRsTuVwXyZ0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRST-uvAA"

func TestFindSetupToken(t *testing.T) {
	half := len(fakeTok) / 2
	cases := []struct {
		name, out, want string
	}{
		{"one line", "Your OAuth token (valid for 1 year):\r\n\r\n" + fakeTok + "\r\n\r\nStore this token securely.\r\n", fakeTok},
		{"wrapped", "token:\n" + fakeTok[:half] + "\n" + fakeTok[half:] + "\n\nStore this token securely.\n", fakeTok},
		{"colours and box", "\x1b[1m│ " + fakeTok[:half] + " │\x1b[0m\r\n│ " + fakeTok[half:] + " │\r\n│ Store this │\r\n", fakeTok},
		{"osc link around", "\x1b]8;;https://x\x07link\x1b]8;;\x07\n" + fakeTok + "\n\n", fakeTok},
		{"still printing", "token:\n" + fakeTok[:half], ""},
		{"wrapped, rest not yet", "token:\n" + fakeTok[:half] + "\n" + fakeTok[half:], ""},
		{"wrapped, no line after yet", "token:\n" + fakeTok[:half] + "\n" + fakeTok[half:] + "\n", ""},
		{"too short", "sk-ant-oat01-abc\n\n", ""},
		// What happened in a narrow terminal: the CLI wrapped the token and
		// redrew, so the first 65 characters were followed by another line.
		{"cut by a redraw", "token:\n" + fakeTok[:65] + "\n\x1b[2K\x1b[1A✻ Saving…\n", ""},
		{"none", "Paste code here if prompted >\n", ""},
	}
	for _, c := range cases {
		if got := findSetupToken([]byte(c.out)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTokenCatcherKeepsTerminalWide(t *testing.T) {
	f := &fakeTerm{}
	c := catchToken(f, func(string) {})
	_ = c.Resize(66, 20)
	if f.cols != catchCols || f.rows != 20 {
		t.Errorf("narrow resize: got %dx%d", f.cols, f.rows)
	}
	_ = c.Resize(240, 30)
	if f.cols != 240 {
		t.Errorf("wide resize: got %d cols", f.cols)
	}
	if len(fakeTok) <= minTokenLen || len(fakeTok) > catchCols {
		t.Errorf("test token length %d outside (%d, %d]", len(fakeTok), minTokenLen, catchCols)
	}
}

// fakeTerm feeds fixed chunks, the way a PTY delivers output.
type fakeTerm struct {
	chunks     []string
	cols, rows int
}

func (f *fakeTerm) Read(p []byte) (int, error) {
	if len(f.chunks) == 0 {
		return 0, nil
	}
	n := copy(p, f.chunks[0])
	f.chunks = f.chunks[1:]
	return n, nil
}
func (f *fakeTerm) Write(p []byte) (int, error) { return len(p), nil }
func (f *fakeTerm) Resize(c, r int) error       { f.cols, f.rows = c, r; return nil }
func (f *fakeTerm) Done() <-chan struct{}       { return nil }
func (f *fakeTerm) ExitCode() int               { return 0 }
func (f *fakeTerm) Close()                      {}

func TestTokenCatcherAcrossChunksOnce(t *testing.T) {
	out := "Your OAuth token:\r\n\r\n" + fakeTok + "\r\n\r\nStore it.\r\n" + fakeTok + "\r\n\r\n"
	var chunks []string
	for len(out) > 0 { // 7-byte reads split the token and the escapes
		n := min(7, len(out))
		chunks = append(chunks, out[:n])
		out = out[n:]
	}
	var got []string
	c := catchToken(&fakeTerm{chunks: chunks}, func(s string) { got = append(got, s) })
	buf := make([]byte, 64)
	for range len(chunks) {
		_, _ = c.Read(buf)
	}
	if len(got) != 1 || got[0] != fakeTok {
		t.Fatalf("found %d times: %q", len(got), got)
	}
	if c.buf != nil {
		t.Error("output kept after the token was found")
	}
	if strings.Contains(string(c.buf), "sk-ant") {
		t.Error("token kept in memory")
	}
}
