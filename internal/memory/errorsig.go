package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

var (
	errorWords = regexp.MustCompile(`(?i)\b(error|errors|panic|fatal|exception|traceback|failed|failure|undefined|cannot|can't|segmentation fault|not found|no such|denied|refused|timed out|E\d{4})\b|ERR!`)
	sigUUID    = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	sigHex     = regexp.MustCompile(`\b0x[0-9a-f]+\b|\b[0-9a-f]*[0-9][0-9a-f]*[a-f][0-9a-f]*\b|\b[0-9a-f]*[a-f][0-9a-f]*[0-9][0-9a-f]*\b`)
	sigPath    = regexp.MustCompile(`["'(]?(?:[a-z]:)?\S*[/\\]\S*|["'(]?[\w.-]+\.[a-z][a-z0-9]{0,5}:\d+(?::\d+)?:?`)
	sigVersion = regexp.MustCompile(`\bv?\d+(?:\.\d+)+(?:[-+][\w.]+)?\b`)
	sigDur     = regexp.MustCompile(`\b\d+(?:\.\d+)?(?:ns|us|µs|ms|s|m|h)\b`)
	sigNum     = regexp.MustCompile(`\b\d+\b`)
	sigSpace   = regexp.MustCompile(`\s+`)
)

// LooksLikeError reports whether text has a line that reads like an error.
func LooksLikeError(text string) bool { return errorLine(text) != "" }

func errorLine(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if errorWords.MatchString(l) {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

// ErrorSig normalizes an error so the same error at two different times,
// paths and machines gives the same string: the first line that looks like
// an error (else the first line), lowercased, with paths, hex numbers,
// uuids, line and column numbers, durations and versions replaced by
// placeholders, whitespace collapsed and cut at 200 characters, followed by
// a short hash. "" when text is empty. Call it on redacted text.
func ErrorSig(text string) string {
	line := errorLine(text)
	if line == "" {
		for _, l := range strings.Split(text, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				line = l
				break
			}
		}
	}
	if line == "" {
		return ""
	}
	s := strings.ToLower(line)
	s = sigUUID.ReplaceAllString(s, "<uuid>")
	s = sigPath.ReplaceAllString(s, "<path>")
	s = sigHex.ReplaceAllString(s, "<hex>")
	s = sigVersion.ReplaceAllString(s, "<ver>")
	s = sigDur.ReplaceAllString(s, "<dur>")
	s = sigNum.ReplaceAllString(s, "<n>")
	s = strings.TrimSpace(sigSpace.ReplaceAllString(s, " "))
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	if s == "" {
		return ""
	}
	h := sha256.Sum256([]byte(s))
	return s + " #" + hex.EncodeToString(h[:4])
}
