package api

import (
	"regexp"
	"strings"
	"sync"

	"github.com/LucasUltremare/brine/internal/term"
)

// tokenCatcher watches what `claude setup-token` prints and hands the token to
// found once, so the person does not have to select, copy and paste it back.
// It sees the same bytes the browser already gets; it keeps only a small tail
// of the output in memory and nothing once the token is found.
type tokenCatcher struct {
	term.Terminal
	found func(token string)

	mu   sync.Mutex
	buf  []byte
	done bool
}

const (
	// catchMax bounds the output kept to look for the token.
	catchMax = 16 << 10
	// catchCols keeps the sign-in terminal wide enough that the CLI prints
	// the token (about 110 characters) on one line. In a narrow terminal it
	// wraps it while redrawing, and a wrapped token cannot be told apart from
	// a short one. The browser wraps the wide lines for display.
	catchCols = 200
	// minTokenLen rejects a token that is clearly cut short.
	minTokenLen = 80
)

func catchToken(t term.Terminal, found func(string)) *tokenCatcher {
	return &tokenCatcher{Terminal: t, found: found}
}

// Resize keeps the terminal at least catchCols wide.
func (c *tokenCatcher) Resize(cols, rows int) error {
	return c.Terminal.Resize(max(cols, catchCols), rows)
}

func (c *tokenCatcher) Read(p []byte) (int, error) {
	n, err := c.Terminal.Read(p)
	if n > 0 {
		c.see(p[:n])
	}
	return n, err
}

func (c *tokenCatcher) see(b []byte) {
	c.mu.Lock()
	if c.done {
		c.mu.Unlock()
		return
	}
	c.buf = append(c.buf, b...)
	if len(c.buf) > catchMax {
		c.buf = append(c.buf[:0], c.buf[len(c.buf)-catchMax:]...)
	}
	tok := findSetupToken(c.buf)
	if tok != "" {
		c.done = true
		clear(c.buf)
		c.buf = nil
	}
	c.mu.Unlock()
	if tok != "" {
		c.found(tok)
	}
}

var (
	// CSI, OSC (ended by BEL or ST) and two-byte escapes.
	ansiRe     = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]`)
	tokenStart = regexp.MustCompile(`sk-ant-oat[A-Za-z0-9_-]*`)
	tokenPart  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// findSetupToken returns the sk-ant-oat… token in a terminal's output once it
// has been printed in full, or "". A long token wraps onto following lines
// that hold nothing else; the token ends at the first complete line that is
// not part of it, so a token still being printed is never returned cut short.
func findSetupToken(out []byte) string {
	s := ansiRe.ReplaceAllString(string(out), "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	complete := lines[:len(lines)-1] // the last piece may still be arriving
	trim := func(l string) string { return strings.Trim(l, " \t│┃|") }
	for i := len(complete) - 1; i >= 0; i-- {
		line := trim(complete[i])
		loc := tokenStart.FindStringIndex(line)
		if loc == nil {
			continue
		}
		tok := line[loc[0]:loc[1]]
		if loc[1] == len(line) { // reaches the end of the line: it may wrap
			j := i + 1
			for ; j < len(complete); j++ {
				next := trim(complete[j])
				if !tokenPart.MatchString(next) {
					break
				}
				tok += next
			}
			if j == len(complete) {
				return "" // no line after it yet: it may not be finished
			}
		}
		if len(tok) < minTokenLen {
			return ""
		}
		return tok
	}
	return ""
}
