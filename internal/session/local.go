package session

import (
	"context"
	"errors"
	"fmt"

	"github.com/LucasUltremare/brine/internal/store"
)

// CLILocal is a session whose CLI (Claude Code) runs a local model (local
// AI, beta). It never reaches the model server itself: Brine's /llm/ proxy
// (internal/llmproxy) forwards a few routes, with this session's token and
// only to its own model.
const CLILocal = "local"

// LocalConfig connects local sessions to the /llm/ proxy.
type LocalConfig struct {
	// URL is the proxy as containers see it ("" disables local sessions).
	URL string
	// Token returns one session's proxy token.
	Token func(sessionID string) string
	// HostLoopback: containers reach URL only with the host's whole loopback
	// opened to them (see env.Spec). Local models are refused then.
	HostLoopback bool
	// HostSocket: URL is env.SocketURL, relayed to the socket in this folder
	// (see env.Spec).
	HostSocket string
	// Prepare checks that a model can run a session and readies it. It
	// returns the model's name as the session's requests must use it.
	Prepare func(ctx context.Context, model string) (string, error)
	// Normalize gives a model name its canonical form ("qwen3" is
	// "qwen3:latest").
	Normalize func(model string) (string, error)
}

// SetLocal enables local sessions.
func (m *Manager) SetLocal(c LocalConfig) { m.local = c }

// LocalEnabled reports whether local sessions can start.
func (m *Manager) LocalEnabled() bool { return m.LocalReady() == nil }

// LocalReady says why local sessions and local chat cannot run here:
// ErrLocalOff, ErrLocalLoopback, or nil when they can.
func (m *Manager) LocalReady() error {
	if m.local.URL == "" || m.local.Token == nil || m.local.Prepare == nil {
		return ErrLocalOff
	}
	if m.local.HostLoopback {
		return ErrLocalLoopback
	}
	return nil
}

// ErrLocalOff: local sessions need the MCP endpoint (which also serves the
// proxy) and local AI.
var ErrLocalOff = errors.New("local models are not available: Brine's endpoint for containers is off (--mcp-listen)")

// ErrLocalLoopback: the container would reach everything that listens on the
// host's loopback (Ollama's own API, Brine's UI, other programs), past the
// proxy. A local model is too easily steered by what it reads for that.
var ErrLocalLoopback = errors.New("local models are not available with rootless Podman and slirp4netns: their container would reach every program listening on this computer's localhost. Docker Engine or rootful Podman on Linux does not need that")

// ErrSessionEnded: the session is not running (or not a local one), so its
// proxy token no longer works.
var ErrSessionEnded = errors.New("this session has ended")

// prepareLocal checks a local session's request and readies its model.
func (m *Manager) prepareLocal(ctx context.Context, req *CreateRequest) error {
	if req.CLI != CLILocal {
		if req.Model != "" {
			return fmt.Errorf("%w: a model is only chosen for local sessions", ErrBadRequest)
		}
		return nil
	}
	if err := m.LocalReady(); err != nil {
		return fmt.Errorf("%w: %v", ErrConflict, err)
	}
	if req.Model == "" {
		return fmt.Errorf("%w: choose an installed model for a local session", ErrBadRequest)
	}
	if m.local.Normalize != nil {
		n, err := m.local.Normalize(req.Model)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrBadRequest, err)
		}
		req.Model = n
	}
	if _, err := m.local.Prepare(ctx, req.Model); err != nil {
		return fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	return nil
}

// LocalModel returns the model a running local session may use, as the
// user chose it. Anything else (unknown, stopped, paused, trashed, another
// CLI) is ErrSessionEnded: the proxy refuses it.
func (m *Manager) LocalModel(ctx context.Context, sessionID string) (string, error) {
	if sessionID == "" || !m.LocalEnabled() {
		return "", ErrSessionEnded
	}
	x, err := m.st.Session(ctx, sessionID)
	if err != nil || x.ID != sessionID { // Session also matches names
		return "", ErrSessionEnded
	}
	// "creating": the CLI starts before the session is marked running.
	if (x.Status != store.StatusRunning && x.Status != store.StatusCreating) || x.CLI != CLILocal || x.Model == "" {
		return "", ErrSessionEnded
	}
	return x.Model, nil
}

// ChatLocal readies model for a chat turn on Brine's machine (local AI,
// beta). It returns the proxy's URL and the model's name as requests must
// use it.
func (m *Manager) ChatLocal(ctx context.Context, model string) (proxyURL, served string, err error) {
	if err := m.LocalReady(); err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrConflict, err)
	}
	if model == "" {
		return "", "", fmt.Errorf("%w: choose an installed model for a local conversation", ErrBadRequest)
	}
	if m.local.Normalize != nil {
		if model, err = m.local.Normalize(model); err != nil {
			return "", "", fmt.Errorf("%w: %v", ErrBadRequest, err)
		}
	}
	if served, err = m.local.Prepare(ctx, model); err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	return m.local.URL, served, nil
}

// NormalizeModel gives a local model name its canonical form.
func (m *Manager) NormalizeModel(model string) (string, error) {
	if m.local.Normalize == nil {
		return model, nil
	}
	n, err := m.local.Normalize(model)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	return n, nil
}

// IsChatMachine reports whether sessionID is Brine's machine, running. Its
// chat turns may use any model readied for local use (the conversation
// picks it); the proxy checks that.
func (m *Manager) IsChatMachine(ctx context.Context, sessionID string) bool {
	if sessionID == "" || !m.LocalEnabled() {
		return false
	}
	x, err := m.st.Session(ctx, sessionID)
	if err != nil || x.ID != sessionID || (x.Status != store.StatusRunning && x.Status != store.StatusCreating) || x.CLI != "shell" || x.Name != MachineName {
		return false
	}
	return m.IsAgent(ctx, x)
}
