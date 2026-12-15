// Package llmproxy is Brine's /llm/ proxy for sessions with a local model
// (local AI, beta). A session's container never gets the model server's
// address or any way to use it freely: its CLI gets this proxy's URL and a
// token for that one session, and the proxy
//
//   - accepts only the token of a session that is still running with a
//     local model (an HMAC of the session id; nothing to store or leak),
//   - forwards only a short list of routes (Anthropic's Messages API,
//     which Claude Code speaks), never Ollama's own API (pull, delete,
//     create, copy, push…),
//   - replaces the model in every request with the session's own, so a
//     session cannot load another model (Brine's own chat may name any
//     model readied for local use, see Target.Allow),
//   - drops the caller's headers except a few harmless ones (no
//     credentials go upstream), bounds the request size and the number of
//     requests in flight per session, and refuses browsers (Origin).
//
// The model server itself (Ollama on the host) has no authentication, so
// the proxy cannot stop a container that can reach it directly: see the
// README's local AI notes.
package llmproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Prefix is where the proxy is mounted.
const Prefix = "/llm"

// Routes are the only requests forwarded, as "METHOD /path" after Prefix.
// The query string is dropped.
var Routes = map[string]bool{
	"POST /v1/messages":              true,
	"POST /v1/messages/count_tokens": true,
}

// Limits.
const (
	MaxBody     = 32 << 20 // a long conversation with a few images
	MaxInFlight = 4        // requests per session at once
)

// headers are the only request headers passed on.
var headers = []string{"Content-Type", "Accept", "Anthropic-Version", "Anthropic-Beta"}

// Target is where one session's requests go.
type Target struct {
	// BaseURL is the model server, such as http://127.0.0.1:11434.
	BaseURL string
	// Model replaces the model in every request.
	Model string
	// Allow, when Model is "", decides which model a request may name
	// (Brine's chat, whose conversations each pick one). Nil allows none.
	Allow func(model string) bool
}

// Proxy serves Prefix. Check and Resolve are required.
type Proxy struct {
	// Check maps a token to its session (false: not a proxy token).
	Check func(token string) (sessionID string, ok bool)
	// Resolve says where a session's requests go; an error refuses them
	// (the session ended, local AI is off...).
	Resolve func(ctx context.Context, sessionID string) (Target, error)
	// HTTP calls the model server (nil: a client without overall timeout,
	// since answers stream for minutes).
	HTTP *http.Client
	Log  *slog.Logger

	mu       sync.Mutex
	inFlight map[string]int
}

func (p *Proxy) log() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.New(slog.DiscardHandler)
}

func (p *Proxy) client() *http.Client {
	if p.HTTP != nil {
		return p.HTTP
	}
	return &http.Client{
		// Never follow a redirect: the model server has no reason to send one.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Token reads the caller's token: Claude Code sends ANTHROPIC_AUTH_TOKEN as
// a bearer token, other clients use x-api-key.
func Token(r *http.Request) string {
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(v)
	}
	return strings.TrimSpace(r.Header.Get("X-Api-Key"))
}

// fail answers in the Anthropic error shape, which the CLIs show.
func fail(w http.ResponseWriter, status int, kind, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "error", "error": map[string]string{"type": kind, "message": "Brine: " + msg},
	})
}

func (p *Proxy) enter(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.inFlight == nil {
		p.inFlight = map[string]int{}
	}
	if p.inFlight[id] >= MaxInFlight {
		return false
	}
	p.inFlight[id]++
	return true
}

func (p *Proxy) leave(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.inFlight[id]--; p.inFlight[id] <= 0 {
		delete(p.inFlight, id)
	}
}

// ServeHTTP handles Prefix and everything under it.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route, ok := strings.CutPrefix(r.URL.Path, Prefix)
	if !ok || (route != "" && route[0] != '/') {
		http.NotFound(w, r)
		return
	}
	// Browsers must not reach this (DNS rebinding, CSRF).
	if r.Header.Get("Origin") != "" {
		fail(w, http.StatusForbidden, "permission_error", "browsers may not use this endpoint")
		return
	}
	id, ok := "", false
	if tok := Token(r); tok != "" && p.Check != nil {
		id, ok = p.Check(tok)
	}
	if !ok {
		fail(w, http.StatusUnauthorized, "authentication_error", "invalid token for local models")
		return
	}
	key := r.Method + " " + route
	if !Routes[key] {
		p.log().Warn("llm proxy: route refused", "session", id, "route", key)
		fail(w, http.StatusForbidden, "permission_error", "this route is not available to sessions")
		return
	}
	t, err := p.Resolve(r.Context(), id)
	if err != nil {
		fail(w, http.StatusForbidden, "permission_error", err.Error())
		return
	}
	if !p.enter(id) {
		fail(w, http.StatusTooManyRequests, "rate_limit_error", "too many requests at once from this session")
		return
	}
	defer p.leave(id)

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "request_too_large", "the request is too large")
		return
	}
	body, err = withModel(body, t)
	if errors.Is(err, errModel) {
		p.log().Warn("llm proxy: model refused", "session", id)
		fail(w, http.StatusForbidden, "permission_error", err.Error())
		return
	} else if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	out, err := http.NewRequestWithContext(r.Context(), r.Method, strings.TrimRight(t.BaseURL, "/")+route, bytes.NewReader(body))
	if err != nil {
		fail(w, http.StatusBadGateway, "api_error", "bad model server address")
		return
	}
	for _, h := range headers {
		if v := r.Header.Values(h); len(v) > 0 {
			out.Header[h] = v
		}
	}
	start := time.Now()
	resp, err := p.client().Do(out)
	if err != nil {
		if r.Context().Err() == nil {
			p.log().Warn("llm proxy: model server", "session", id, "err", err)
		}
		fail(w, http.StatusBadGateway, "api_error", "the local model server is not reachable")
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Cache-Control"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	// Answers stream (server-sent events): pass each piece on at once.
	flush := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			_ = flush.Flush()
		}
		if rerr != nil {
			break
		}
	}
	p.log().Debug("llm proxy", "session", id, "route", key, "status", resp.StatusCode, "ms", time.Since(start).Milliseconds())
}

// errModel: the request names a model the caller may not use.
var errModel = errors.New("this model is not available here")

// withModel sets (or checks) the request's model. The body must be a JSON
// object.
func withModel(body []byte, t Target) ([]byte, error) {
	var req map[string]json.RawMessage
	if err := json.Unmarshal(body, &req); err != nil || req == nil {
		return nil, errors.New("the request must be a JSON object")
	}
	model := t.Model
	if model == "" {
		var asked string
		if err := json.Unmarshal(req["model"], &asked); err != nil || asked == "" || t.Allow == nil || !t.Allow(asked) {
			return nil, errModel
		}
		model = asked
	}
	m, _ := json.Marshal(model)
	req["model"] = m
	return json.Marshal(req)
}
