// Package web serves the Brine UI (ui/), embedded in the binary.
// The UI build writes into ./ui; until it runs, a placeholder page says so.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:ui
var files embed.FS

const notBuilt = `<!doctype html><meta charset="utf-8"><title>Brine</title>
<body style="font-family:system-ui;background:#050d1b;color:#e6f4fb;padding:2rem">
<h1>Brine UI not built</h1><p>Run <code>pnpm --filter brine-ui build</code>, then rebuild brine.</p>`

// Built reports whether the UI bundle is embedded.
func Built() bool {
	_, err := fs.Stat(files, "ui/index.html")
	return err == nil
}

// Handler serves static files with an SPA fallback to index.html.
// Hashed assets are cached for a year; everything else is revalidated.
func Handler() http.Handler { return HandlerFrames(nil) }

// HandlerFrames is Handler whose pages may frame the origins frames returns
// for the request (a session's preview); nil frames nothing.
func HandlerFrames(frames func(r *http.Request) []string) http.Handler {
	sub, _ := fs.Sub(files, "ui")
	fileServer := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var allowed []string
		if frames != nil {
			allowed = frames(r)
		}
		setCSP(w, r, allowed)
		if !Built() {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(notBuilt))
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if st, err := fs.Stat(sub, p); err != nil || st.IsDir() || strings.HasPrefix(p, "README") {
			// client-side route: serve the app shell
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, sub, "index.html")
			return
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if p == "sw.js" {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		fileServer.ServeHTTP(w, r)
	})
}

func setCSP(w http.ResponseWriter, r *http.Request, frames []string) {
	host := r.Host
	frameSrc := "frame-src 'none'"
	if len(frames) > 0 {
		frameSrc = "frame-src " + strings.Join(frames, " ")
	}
	w.Header().Set("Content-Security-Policy", strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self' 'unsafe-inline'", // xterm.js sets inline styles
		"img-src 'self' data: blob:",       // blob: previews of files being attached
		"font-src 'self' data:",
		"connect-src 'self' ws://" + host + " wss://" + host,
		"manifest-src 'self'",
		"worker-src 'self'",
		frameSrc,
		"base-uri 'none'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; "))
}
