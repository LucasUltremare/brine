package localai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Sessions with a local model (beta). A session's CLI never talks to Ollama:
// it talks to Brine's /llm/ proxy (internal/llmproxy), which forwards a short
// list of routes to the address in use here, with the session's model.

// SessionContext is the context, in tokens, every local session gets. The
// fit estimates assume the same (DefaultContext), and coding agents send
// long instructions: Ollama's own default (a few thousand tokens) silently
// cuts them off.
const SessionContext = DefaultContext

// MinOllamaVersion is the first Ollama with the Anthropic Messages API
// (/v1/messages), which Claude Code speaks.
const MinOllamaVersion = "0.14.0"

// contextSuffix marks the copies Brine makes to fix a model's context.
var contextSuffix = "-brine-" + strconv.Itoa(SessionContext/1024) + "k"

// ContextModel names the copy of model that runs with SessionContext. It
// shares the original's weights (Ollama stores layers once), so it costs a
// few kilobytes.
func ContextModel(model string) string { return model + contextSuffix }

// IsContextModel reports whether name is such a copy. They are Brine's,
// so the lists leave them out.
func IsContextModel(name string) bool { return strings.HasSuffix(name, contextSuffix) }

// ModelInfo is what Ollama says a model can do (/api/show).
type ModelInfo struct {
	Capabilities []string `json:"capabilities"`
}

// Show asks Ollama about one installed model.
func (c *Client) Show(ctx context.Context, name string) (ModelInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, shortCall)
	defer cancel()
	resp, err := c.do(ctx, http.MethodPost, "/api/show", map[string]string{"model": name})
	if err != nil {
		return ModelInfo{}, err
	}
	defer resp.Body.Close()
	var v ModelInfo
	// The answer carries the whole template and license: read a bounded
	// amount, the capabilities come with it.
	if err := decodeLimited(resp, &v, 16<<20); err != nil {
		return ModelInfo{}, fmt.Errorf("ollama: unreadable model details: %w", err)
	}
	return v, nil
}

// Create makes model from another one with different parameters (no new
// weights). Ollama answers with a progress stream; its last line says
// whether it worked.
func (c *Client) Create(ctx context.Context, model, from string, params map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	resp, err := c.do(ctx, http.MethodPost, "/api/create",
		map[string]any{"model": model, "from": from, "parameters": params, "stream": false})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var v struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := decodeLimited(resp, &v, 64<<10); err != nil {
		return fmt.Errorf("ollama: %w", err)
	}
	if v.Error != "" {
		return fmt.Errorf("ollama: %s", v.Error)
	}
	return nil
}

// SessionModel is an installed model as the new-session dialog shows it.
type SessionModel struct {
	Name    string       `json:"name"`
	Size    int64        `json:"size"`
	Details ModelDetails `json:"details"`
	// Tools: the model can call tools, which every coding agent needs.
	// Models without it are listed (so the user knows why) but cannot run
	// a session.
	Tools bool `json:"tools"`
}

// SessionModels lists the installed models with whether they can call
// tools. The answers are cached by digest.
func (s *Service) SessionModels(ctx context.Context) ([]SessionModel, error) {
	c := s.client(s.URL(ctx))
	ms, err := c.Models(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	out := make([]SessionModel, 0, len(ms))
	for _, m := range ms {
		if IsContextModel(m.Name) {
			continue
		}
		tools, err := s.canUseTools(ctx, c, m)
		if err != nil {
			s.log().Warn("local model details", "model", m.Name, "err", err)
		}
		out = append(out, SessionModel{Name: m.Name, Size: m.Size, Details: m.Details, Tools: tools})
	}
	slices.SortFunc(out, func(a, b SessionModel) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (s *Service) canUseTools(ctx context.Context, c *Client, m Model) (bool, error) {
	key := m.Name + "@" + m.Digest
	s.mu.Lock()
	v, ok := s.tools[key]
	s.mu.Unlock()
	if ok {
		return v, nil
	}
	info, err := c.Show(ctx, m.Name)
	if err != nil {
		return false, err
	}
	v = slices.Contains(info.Capabilities, "tools")
	s.mu.Lock()
	if s.tools == nil || len(s.tools) > maxFacts {
		s.tools = map[string]bool{}
	}
	s.tools[key] = v
	s.mu.Unlock()
	return v, nil
}

// Errors for sessions.
var (
	ErrNoTools = errors.New("this model cannot call tools, which coding agents need")
	ErrOld     = errors.New("this Ollama is too old for coding agents: update it to " + MinOllamaVersion + " or later")
)

// PrepareSession checks that model can run a session (installed, can call
// tools, a recent enough Ollama) and makes its copy with SessionContext.
// It returns the name the session's requests must use.
func (s *Service) PrepareSession(ctx context.Context, model string) (string, error) {
	n, err := NormalizeName(model)
	if err != nil {
		return "", err
	}
	c := s.client(s.URL(ctx))
	v, err := c.Version(ctx)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if !versionAtLeast(v, MinOllamaVersion) {
		return "", fmt.Errorf("%w (it is %s)", ErrOld, v)
	}
	ms, err := c.Models(ctx)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	i := slices.IndexFunc(ms, func(m Model) bool { return m.Name == n })
	if i < 0 || IsContextModel(n) {
		return "", fmt.Errorf("%w: %s is not installed; install it in Settings → Local AI", ErrInput, n)
	}
	tools, err := s.canUseTools(ctx, c, ms[i])
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if !tools {
		return "", fmt.Errorf("%w: %s", ErrNoTools, n)
	}
	cm := ContextModel(n)
	if slices.ContainsFunc(ms, func(m Model) bool { return m.Name == cm }) {
		return cm, nil
	}
	if err := c.Create(ctx, cm, n, map[string]any{"num_ctx": SessionContext}); err != nil {
		return "", fmt.Errorf("%w: preparing %s with a %d-token context: %v", ErrUnavailable, n, SessionContext, err)
	}
	s.log().Info("local model prepared for sessions", "model", n, "as", cm)
	return cm, nil
}

// versionAtLeast compares dotted versions ("0.14.2", "0.15.0-rc1"). An
// unreadable version passes: a development build should not be refused.
func versionAtLeast(have, want string) bool {
	parse := func(v string) ([]int, bool) {
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		if i := strings.IndexAny(v, "-+ "); i >= 0 {
			v = v[:i]
		}
		var out []int
		for p := range strings.SplitSeq(v, ".") {
			n, err := strconv.Atoi(p)
			if err != nil {
				return nil, false
			}
			out = append(out, n)
		}
		return out, len(out) > 0
	}
	h, ok1 := parse(have)
	w, ok2 := parse(want)
	if !ok1 || !ok2 {
		return true
	}
	return slices.Compare(h, w) >= 0
}
