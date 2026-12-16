// Package redact removes secrets from text before it is stored or shown. It
// is pure Go, offline and has no dependencies: known secret values (the ones
// Brine itself holds), common token shapes, assignments of sensitive names,
// .env blocks and high-entropy strings are replaced by a marker.
//
// It cannot catch a secret written as plain prose ("the password is hunter2");
// callers say so to the user.
package redact

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Marker is what replaces a secret; MarkerKind adds the kind of secret.
const Marker = "[redacted]"

// MarkerKind returns "[redacted:<kind>]".
func MarkerKind(kind string) string { return "[redacted:" + kind + "]" }

// Redactor is safe for concurrent use. The zero value works (no known
// values).
type Redactor struct {
	mu    sync.RWMutex
	known []string // longest first
}

// New returns a redactor that also removes the given exact values.
func New(known ...string) *Redactor {
	r := &Redactor{}
	r.SetKnown(known)
	return r
}

// SetKnown replaces the list of known secret values (held in memory only).
// Values shorter than 4 characters are ignored, and so are values that are
// part of the marker itself (they would make redaction loop).
func (r *Redactor) SetKnown(values []string) {
	var k []string
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if len(v) < 4 || seen[v] || strings.Contains("[redacted:key token password]", v) {
			continue
		}
		seen[v] = true
		k = append(k, v)
	}
	sort.Slice(k, func(i, j int) bool { return len(k[i]) > len(k[j]) })
	r.mu.Lock()
	r.known = k
	r.mu.Unlock()
}

// Result is what Scan found.
type Result struct {
	Text string
	// N is how many secrets were replaced.
	N int
	// Removed is how many bytes of the input were replaced.
	Removed int
}

// Redact returns text with secrets replaced by a marker, and how many it
// replaced.
func (r *Redactor) Redact(text string) (clean string, n int) {
	res := r.Scan(text)
	return res.Text, res.N
}

// Scan is Redact with the number of bytes removed. A replacement can make
// a new match next to it (a name that now precedes a marker), so the passes
// run again until nothing changes: redacting twice gives the same text.
func (r *Redactor) Scan(text string) Result {
	res := Result{Text: text}
	for range 8 {
		next := r.scanOnce(res.Text)
		if next.N == 0 {
			break
		}
		res.Text = next.Text
		res.N += next.N
		res.Removed += next.Removed
	}
	return res
}

func (r *Redactor) scanOnce(text string) Result {
	res := Result{Text: text}
	if text == "" {
		return res
	}
	sub := func(re *regexp.Regexp, fn func(m []string) (string, bool)) {
		res.Text = replaceSubmatch(re, res.Text, func(m []string) string {
			out, ok := fn(m)
			if !ok {
				return m[0]
			}
			res.N++
			res.Removed += max(0, len(m[0])-len(out)+len(Marker))
			return out
		})
	}

	// Private key blocks, whole.
	sub(privateKey, func(m []string) (string, bool) { return MarkerKind("key"), true })

	// The values Brine itself holds.
	if r != nil {
		r.mu.RLock()
		known := r.known
		r.mu.RUnlock()
		for _, v := range known {
			res.Text = r.replaceKnown(res.Text, v, &res)
		}
	}

	// URLs with a password: keep the user and host.
	sub(urlPassword, func(m []string) (string, bool) {
		if isMarker(m[2]) {
			return "", false
		}
		return m[1] + Marker + "@", true
	})

	// Authorization values.
	sub(authHeader, func(m []string) (string, bool) {
		// "Basic authentication" is prose: a credential has a digit or a
		// symbol in it.
		if !strings.ContainsAny(m[2], "0123456789._~+/=-") {
			return "", false
		}
		return m[1] + " " + MarkerKind("token"), true
	})

	// Known token shapes.
	for _, re := range tokenShapes {
		sub(re, func(m []string) (string, bool) { return MarkerKind("token"), true })
	}

	// NAME=value, name: value, "name": "value" with a sensitive name.
	sub(assignment, func(m []string) (string, bool) {
		name, sep, val := m[1], m[2], m[3]
		if !sensitiveName(name) || val == "" {
			return "", false
		}
		inner := strings.Trim(val, `"'`)
		if inner == "" || isMarker(inner) || isReference(inner) || strings.EqualFold(inner, "bearer") || strings.EqualFold(inner, "basic") {
			return "", false
		}
		if strings.TrimSpace(sep) == ":" && proseColon(name, val) {
			return "", false
		}
		q := ""
		if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			q = val[:1]
		}
		return name + sep + q + Marker + q, true
	})

	// .env blocks: two or more KEY=value lines in a row.
	res.Text = r.envBlocks(res.Text, &res)

	// High-entropy strings.
	sub(longToken, func(m []string) (string, bool) {
		if !highEntropy(m[0]) {
			return "", false
		}
		return Marker, true
	})
	return res
}

// replaceSubmatch is ReplaceAllStringSubmatchFunc.
func replaceSubmatch(re *regexp.Regexp, s string, fn func([]string) string) string {
	idx := re.FindAllStringSubmatchIndex(s, -1)
	if idx == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, loc := range idx {
		m := make([]string, len(loc)/2)
		for i := range m {
			if loc[2*i] >= 0 {
				m[i] = s[loc[2*i]:loc[2*i+1]]
			}
		}
		b.WriteString(s[last:loc[0]])
		b.WriteString(fn(m))
		last = loc[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

func (r *Redactor) replaceKnown(s, v string, res *Result) string {
	if len(v) >= 8 {
		if c := strings.Count(s, v); c > 0 {
			res.N += c
			res.Removed += c * len(v)
			return strings.ReplaceAll(s, v, Marker)
		}
		return s
	}
	// Short values only as whole words. A marker's brackets count as part
	// of a word, so a value next to a marker stays as it was.
	var b strings.Builder
	prev := byte(0)
	for {
		i := strings.Index(s, v)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		j := i + len(v)
		before := prev
		if i > 0 {
			before = s[i-1]
		}
		if !wordByte(before) && (j == len(s) || !wordByte(s[j])) {
			b.WriteString(s[:i])
			b.WriteString(Marker)
			res.N++
			res.Removed += len(v)
			prev = ']'
		} else {
			b.WriteString(s[:j])
			prev = s[j-1]
		}
		s = s[j:]
	}
}

func wordByte(c byte) bool {
	return c == '_' || c == '[' || c == ']' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

var (
	privateKey  = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----(?s:.*?)(-----END [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----|\z)`)
	urlPassword = regexp.MustCompile(`(\b[a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:)([^/\s@]+)@`)
	authHeader  = regexp.MustCompile(`(?i)\b(bearer|basic)\s+([A-Za-z0-9._~+/-]{8,}=*)`)
	tokenShapes = []*regexp.Regexp{
		regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),                                // AWS access key id
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}\b`),                               // GitHub tokens
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{40,}\b`),                             // GitHub fine-grained tokens
		regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}\b`),                            // Slack
		regexp.MustCompile(`\b[sr]k_(?:live|test)_[A-Za-z0-9]{16,}\b`),                     // Stripe
		regexp.MustCompile(`\bsk-(?:ant-|proj-)?[A-Za-z0-9_-]{20,}`),                       // OpenAI, Anthropic
		regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),                                    // Google API keys
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), // JWT
		regexp.MustCompile(`\bbrine_(?:mcp[acr]?|agent|dev|pair)_[A-Za-z0-9_]{16,}\b`),     // Brine's own tokens
	}
	// The name may be quoted ("name": "value") or exported (export NAME=).
	assignment = regexp.MustCompile(`(?i)((?:export\s+)?["']?[A-Za-z][A-Za-z0-9_.-]*["']?)(\s*[:=]\s*)(\[redacted[^\]\s]*\]|"[^"\n]*"|'[^'\n]*'|[^\s,;}\]]+)`)
	envLine    = regexp.MustCompile(`^(\s*(?:export\s+)?[A-Za-z_][A-Za-z0-9_]*=)(.*)$`)
	longToken  = regexp.MustCompile(`[A-Za-z0-9+/_=-]{24,}`)
	uuid       = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	hexOnly    = regexp.MustCompile(`^[0-9a-fA-F]+$`)
	pathSeg    = regexp.MustCompile(`^[a-z0-9_.-]*$`)
)

var sensitiveWords = []string{"password", "passwd", "secret", "token", "api_key", "apikey", "api-key",
	"private_key", "privatekey", "credential", "auth", "cookie"}

func sensitiveName(name string) bool {
	n := strings.ToLower(strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "export")), `"'`))
	for _, w := range sensitiveWords {
		if !strings.Contains(n, w) {
			continue
		}
		// "author" is not a credential; "authorization" is.
		if w == "auth" && strings.Contains(n, "author") && !strings.Contains(n, "authoriz") {
			continue
		}
		return true
	}
	return false
}

// proseColon tells "Auth: sessions in cookies" (a sentence) from
// "password: hunter2" (YAML). An unquoted name and a plain lowercase word as
// the value read as prose, unless the name is exactly a secret's name.
func proseColon(name, val string) bool {
	n := strings.TrimSpace(name)
	if strings.ContainsAny(n, `"'_-.`) || strings.HasPrefix(val, `"`) || strings.HasPrefix(val, "'") {
		return false
	}
	switch strings.ToLower(n) {
	case "password", "passwd", "secret", "token", "apikey", "cookie", "credential", "credentials":
		return false
	}
	for _, c := range val {
		if !unicode.IsLetter(c) {
			return false
		}
	}
	return true
}

// isReference: "$TOKEN", "${TOKEN}", "<token>": a pointer, not a value.
func isReference(v string) bool {
	return strings.HasPrefix(v, "$") || strings.HasPrefix(v, "<") && strings.HasSuffix(v, ">")
}

func isMarker(v string) bool {
	return strings.HasPrefix(v, "[redacted") && strings.HasSuffix(v, "]")
}

func (r *Redactor) envBlocks(s string, res *Result) string {
	lines := strings.Split(s, "\n")
	for i := 0; i < len(lines); {
		j := i
		for j < len(lines) && envLine.MatchString(lines[j]) {
			j++
		}
		if j-i >= 2 {
			for k := i; k < j; k++ {
				m := envLine.FindStringSubmatch(lines[k])
				v := strings.TrimSpace(m[2])
				inner := strings.Trim(v, `"'`)
				if inner == "" || isMarker(inner) || isReference(inner) {
					continue
				}
				lines[k] = m[1] + Marker
				res.N++
				res.Removed += len(v)
			}
		}
		if j == i {
			j++
		}
		i = j
	}
	return strings.Join(lines, "\n")
}

// highEntropy: 24+ characters (the regexp), above 4.0 bits per character,
// at least three character classes including digits, and not a git hash, a
// UUID or a path.
func highEntropy(t string) bool {
	if hexOnly.MatchString(t) || uuid.MatchString(t) || isPath(t) {
		return false
	}
	var lower, upper, digit, other bool
	for _, c := range t {
		switch {
		case unicode.IsLower(c):
			lower = true
		case unicode.IsUpper(c):
			upper = true
		case unicode.IsDigit(c):
			digit = true
		default:
			other = true
		}
	}
	classes := 0
	for _, b := range []bool{lower, upper, digit, other} {
		if b {
			classes++
		}
	}
	return digit && classes >= 3 && entropy(t) > 4.0
}

// isPath: slash-separated lowercase segments (internal/redact/redact_test).
func isPath(t string) bool {
	if !strings.Contains(t, "/") {
		return false
	}
	for _, seg := range strings.Split(t, "/") {
		if !pathSeg.MatchString(seg) {
			return false
		}
	}
	return true
}

func entropy(s string) float64 {
	freq := map[rune]int{}
	n := 0
	for _, c := range s {
		freq[c]++
		n++
	}
	h := 0.0
	for _, f := range freq {
		p := float64(f) / float64(n)
		h -= p * math.Log2(p)
	}
	return h
}
