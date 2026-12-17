package preview

import (
	"bytes"
	_ "embed"
	"io"
	"mime"
	"net/http"
	"strconv"
)

// PickPath serves the selector the preview's pages load (pick.js): it lets a
// person point at an element of the site in the UI's Select mode.
const PickPath = "/__brine/pick.js"

//go:embed pick.js
var pickJS []byte

// pickTag is what goes into the site's pages.
const pickTag = `<script src="` + PickPath + `"></script>`

// maxScan is how much of a page is read looking for where the tag goes.
const maxScan = 32 << 10

// servePick answers PickPath.
func servePick(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("Cache-Control", "private, max-age=60")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.Itoa(len(pickJS)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(pickJS)
}

// frameNavigation is a page load inside the UI's frame: the only requests
// whose answer gets the selector.
func frameNavigation(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Dest") == "iframe"
}

// injectPick adds the selector's tag to a page for the frame. Anything else
// (scripts, styles, data, streams, a compressed body, a new tab) is left as
// it came.
func injectPick(resp *http.Response) {
	if !frameNavigation(resp.Request) || resp.StatusCode != http.StatusOK || resp.Body == nil {
		return
	}
	if ce := resp.Header.Get("Content-Encoding"); ce != "" && ce != "identity" {
		return
	}
	mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mt != "text/html" {
		return
	}
	resp.Body = &pickBody{src: resp.Body}
	resp.Header.Del("Content-Length")
	resp.ContentLength = -1
	// The stored copy differs from the site's: no revalidation against it.
	resp.Header.Del("ETag")
	resp.Header.Del("Last-Modified")
}

// pickBody puts the tag into a page as it streams: it reads only until it
// knows where the tag goes (or maxScan), then passes the rest on as it comes.
type pickBody struct {
	src  io.ReadCloser
	out  []byte // what is ready to be returned
	done bool   // the tag is placed: read straight from src
	err  error  // src's error, returned once out is empty
}

func (b *pickBody) Read(p []byte) (int, error) {
	if !b.done {
		b.scan()
	}
	if len(b.out) > 0 {
		n := copy(p, b.out)
		b.out = b.out[n:]
		return n, nil
	}
	if b.err != nil {
		return 0, b.err
	}
	return b.src.Read(p)
}

func (b *pickBody) Close() error { return b.src.Close() }

// scan reads the start of the page and places the tag.
func (b *pickBody) scan() {
	b.done = true
	var buf []byte
	chunk := make([]byte, 4096)
	for len(buf) < maxScan {
		n, err := b.src.Read(chunk)
		buf = append(buf, chunk[:n]...)
		if err != nil {
			b.err = err
			break
		}
		if settled(buf) {
			break
		}
	}
	at := tagPosition(buf)
	out := make([]byte, 0, len(buf)+len(pickTag))
	out = append(out, buf[:at]...)
	out = append(out, pickTag...)
	b.out = append(out, buf[at:]...)
}

// settled: the page's start says where the tag goes, more would not change it.
func settled(buf []byte) bool {
	if _, ok := afterTag(buf, "head"); ok {
		return true
	}
	// A <head> never comes after <body>; an unfinished tag may still be one.
	i := indexTag(buf, "body")
	return i >= 0 && bytes.IndexByte(buf[i:], '>') >= 0
}

// tagPosition is where the tag goes: after <head …>, else after <html …>,
// else after the doctype, else at the start.
func tagPosition(buf []byte) int {
	for _, name := range []string{"head", "html"} {
		if at, ok := afterTag(buf, name); ok {
			return at
		}
	}
	if at, ok := afterTag(buf, "!doctype"); ok {
		return at
	}
	return 0
}

// afterTag is the position just past the first complete <name …> tag.
func afterTag(buf []byte, name string) (int, bool) {
	i := indexTag(buf, name)
	if i < 0 {
		return 0, false
	}
	end := bytes.IndexByte(buf[i:], '>')
	if end < 0 {
		return 0, false
	}
	return i + end + 1, true
}

// indexTag finds "<name" followed by a space, ">" or "/", in any case ("<head"
// but not "<header").
func indexTag(buf []byte, name string) int {
	pat := []byte("<" + name)
	for from := 0; from < len(buf); {
		j := indexFold(buf[from:], pat)
		if j < 0 {
			return -1
		}
		k := from + j + len(pat)
		if k >= len(buf) {
			return -1 // cannot tell yet
		}
		switch buf[k] {
		case ' ', '\t', '\n', '\r', '\f', '>', '/':
			return from + j
		}
		from += j + 1
	}
	return -1
}

// indexFold is bytes.Index, ignoring ASCII case.
func indexFold(s, sub []byte) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if bytes.EqualFold(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}
