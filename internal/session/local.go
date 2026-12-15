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
	// HostLoopback: URL is on the host's loopback (see env.Spec).
	HostLoopback bool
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
func (m *Manager) LocalEnabled() bool {
	return m.local.URL != "" && m.local.Token != nil && m.local.Prepare != nil
}

// ErrLocalOff: local sessions need the MCP endpoint (which also serves the
// proxy) and local AI.
var ErrLocalOff = errors.New("local models are not available: Brine's endpoint for containers is off (--mcp-listen)")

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
	if !m.LocalEnabled() {
		return fmt.Errorf("%w: %v", ErrConflict, ErrLocalOff)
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
	if sessionID == "" {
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
