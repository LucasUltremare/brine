// Package mcpauth lets an AI CLI on another computer drive Brine over MCP,
// with no SSH and no secret to copy. The user adds the server by its URL; the
// CLI signs in with OAuth 2.1 (the MCP authorization spec: RFC 9728 and 8414
// metadata, dynamic client registration, PKCE S256, resource indicators).
//
// Signing in opens a Brine page in that computer's browser showing a
// two-digit number. Every device with full access is asked, with three
// numbers to choose from: the right one approves, a wrong one denies. The
// owner can also approve from this computer (`brine mcp approve`).
//
// The tokens it issues open /mcp on the web address and nothing else (not
// the API, not the UI). Only their SHA-256 is stored, apart from devices.
// Revoking a connection cuts it off at once, calls in progress included.
package mcpauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/LucasUltremare/brine/internal/store"
)

// Lifetimes.
const (
	RequestTTL = 5 * time.Minute
	CodeTTL    = 60 * time.Second
	AccessTTL  = time.Hour
	RefreshTTL = 30 * 24 * time.Hour
)

// Limits on what an unauthenticated caller can make Brine hold or do.
const (
	maxPending     = 3  // sign-ins waiting for a device at once
	maxUnused      = 50 // registered clients with no connection
	limitWindow    = 10 * time.Minute
	maxRegisterWin = 10 // registrations per window
	maxRequestWin  = 10 // sign-ins started per window
	// Wrong numbers per window before new sign-ins wait. Only a device's
	// choice counts: bad codes at the token endpoint do not (they are
	// unguessable, and anyone reaching a public tunnel could send them to
	// lock everyone out).
	maxFailWin   = 10
	maxNameRunes = 40
)

// Token prefixes (internal/redact knows them).
const (
	prefixAccess  = "brine_mcpa_"
	prefixRefresh = "brine_mcpr_"
	prefixCode    = "brine_mcpc_"
)

// Events published for the UI. They carry no names or numbers: view-only
// devices receive every event.
const (
	EventRequests    = "mcp.requests"
	EventConnections = "mcp.connections"
)

// Scope is the only scope there is.
const Scope = "mcp"

// Errors from Decide.
var (
	ErrGone = errors.New("this request is over: it was answered, or it expired")
)

// Server serves /mcp, the OAuth endpoints and the metadata on the web
// address. Wrap it in api.Auth (the Host allowlist and headers apply).
type Server struct {
	St *store.Store
	// Serve answers an MCP request from an approved connection. actor is
	// "mcp:NAME", for the audit log and the approval rules.
	Serve func(w http.ResponseWriter, r *http.Request, actor string)
	// Audit records requests, approvals, denials and revocations.
	Audit func(ctx context.Context, e store.AuditEntry)
	// Publish announces changes to the UI (may be nil).
	Publish func(typ string, data any)
	// Ask tells the devices with full access that a computer waits (push).
	Ask func(ctx context.Context, id, name string)
	Log *slog.Logger
	// Now is the clock (nil: time.Now).
	Now func() time.Time

	mu       sync.Mutex
	reqs     map[string]*request
	codes    map[string]*authCode // by code hash
	revoked  map[string]chan struct{}
	touched  map[string]time.Time
	register window
	started  window
	failures window
}

type request struct {
	id          string
	bind        []byte // SHA-256 of the browser cookie
	clientID    string
	name        string
	redirectURI string
	state       string
	challenge   string
	resource    string
	number      int
	options     [3]int
	created     time.Time
	expires     time.Time
	status      string // pending, approved, denied
	decidedBy   string
}

type authCode struct {
	clientID    string
	redirectURI string
	challenge   string
	resource    string
	name        string
	approvedBy  string
	expires     time.Time
}

// window counts events in the last limitWindow.
type window []time.Time

func (w *window) count(now time.Time) int {
	keep := (*w)[:0]
	for _, t := range *w {
		if now.Sub(t) < limitWindow {
			keep = append(keep, t)
		}
	}
	*w = keep
	return len(keep)
}

// take records an event unless max were already seen.
func (w *window) take(now time.Time, max int) bool {
	if w.count(now) >= max {
		return false
	}
	*w = append(*w, now)
	return true
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) publish(typ string) {
	if s.Publish != nil {
		s.Publish(typ, map[string]any{})
	}
}

func (s *Server) audit(ctx context.Context, e store.AuditEntry) {
	if s.Audit != nil {
		s.Audit(context.WithoutCancel(ctx), e)
	}
}

// ---------- helpers ----------

func randomToken(prefix string) string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

func randomID(prefix string, n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}

func randInt(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err)
	}
	return int(v.Int64())
}

func hash(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

func eq(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }

// numbers returns the right number (10–99) and three choices holding it.
func numbers() (int, [3]int) {
	right := 10 + randInt(90)
	opts := [3]int{right}
	for i := 1; i < 3; {
		n := 10 + randInt(90)
		if n != opts[0] && n != opts[1] {
			opts[i] = n
			i++
		}
	}
	for i := 2; i > 0; i-- {
		j := randInt(i + 1)
		opts[i], opts[j] = opts[j], opts[i]
	}
	return right, opts
}

// CleanName makes a client-chosen name safe to show and log: no control,
// format (bidi) or private-use characters, one line, at most 40 characters.
func CleanName(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			space = b.Len() > 0
			continue
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Co, r),
			unicode.Is(unicode.Cs, r), r == unicode.ReplacementChar, !unicode.IsPrint(r):
			continue
		}
		if space {
			b.WriteRune(' ')
			space = false
		}
		b.WriteRune(r)
	}
	out := []rune(b.String())
	if len(out) > maxNameRunes {
		out = append(out[:maxNameRunes-1], '…')
	}
	if len(out) == 0 {
		return "MCP client"
	}
	return string(out)
}

// loopbackRedirect checks a redirect URI: plain http to localhost,
// 127.0.0.1 or [::1], with no user, fragment or path tricks.
func loopbackRedirect(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || u.Opaque != "" || len(raw) > 512 {
		return nil, false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
	default:
		return nil, false
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n <= 0 || n > 65535 {
			return nil, false
		}
	}
	return u, true
}

// sameRedirect compares a redirect URI with a registered one: equal except
// for the port (RFC 8252 §7.3: CLIs pick a free port each time).
func sameRedirect(got, registered string) bool {
	a, ok1 := loopbackRedirect(got)
	b, ok2 := loopbackRedirect(registered)
	if !ok1 || !ok2 {
		return false
	}
	return a.Scheme == b.Scheme && a.Hostname() == b.Hostname() && a.EscapedPath() == b.EscapedPath() &&
		a.RawQuery == b.RawQuery && a.ForceQuery == b.ForceQuery
}

// validPKCE accepts a code challenge or verifier: 43–128 characters of
// [A-Za-z0-9-._~] (RFC 7636).
func validPKCE(s string) bool {
	if len(s) < 43 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-._~", r)) {
			return false
		}
	}
	return true
}

func s256(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// onLoopback reports whether the request reached a loopback listener (the
// computer itself, or a Cloudflare Tunnel's connector on it).
func onLoopback(r *http.Request) bool {
	a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// secureTransport: HTTPS, or a request that never left this computer.
func secureTransport(r *http.Request) bool {
	return r.TLS != nil || onLoopback(r)
}

// base is the address the client used, e.g. https://brine.example.ts.net.
func base(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || (onLoopback(r) && r.Header.Get("X-Forwarded-Proto") == "https") {
		scheme = "https"
	}
	return scheme + "://" + strings.ToLower(r.Host)
}

// foreignOrigin: a browser page from elsewhere. CLIs send no Origin.
func foreignOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o != "" && o != base(r)
}

// HTTPSOnly explains why a plain-HTTP address is refused.
const HTTPSOnly = "Brine connects CLIs on other computers only over HTTPS: over plain HTTP, the sign-in and the access token " +
	"could be read by anyone on the network. Use Brine's HTTPS address (Tailscale with HTTPS certificates, or a Cloudflare " +
	"Tunnel: Settings → Network), or run `brine mcp add` on the computer running Brine."
