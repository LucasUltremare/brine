package main

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"time"
)

// Local sessions (local AI, beta) run Claude Code with a local model. The
// daemon sets BRINE_LLM_URL (its /llm/ proxy) and BRINE_LLM_MODEL in the
// container and sends BRINE_LLM_TOKEN on stdin. Claude Code only ever talks
// to the proxy, which forwards a few routes to the model server with this
// session's model.

// localVars are removed from a local session's environment: no Anthropic
// credential or other provider may be used next to the local model.
var localVars = []string{
	"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN",
	"ANTHROPIC_MODEL", "ANTHROPIC_SMALL_FAST_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL",
	"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
}

// localMaxOutput bounds one answer, so it fits in the 32k-token context the
// daemon gives local models (Claude Code otherwise asks for much more).
const localMaxOutput = "8192"

// localEnv returns env without localVars, plus Claude Code's settings for
// the proxy. token is the session's proxy token.
func localEnv(env []string, proxy, model, token string) ([]string, error) {
	u, err := url.Parse(proxy)
	if proxy == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("this local session has no model proxy (BRINE_LLM_URL)")
	}
	if model == "" || strings.ContainsAny(model, "\n\r\x00") {
		return nil, errors.New("this local session has no model (BRINE_LLM_MODEL)")
	}
	if token == "" {
		return nil, errors.New("this local session has no proxy token")
	}
	out := make([]string, 0, len(env)+12)
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if !contains(localVars, k) {
			out = append(out, kv)
		}
	}
	out = append(out,
		"ANTHROPIC_BASE_URL="+strings.TrimRight(proxy, "/"),
		"ANTHROPIC_AUTH_TOKEN="+token,
		// Every model Claude Code might pick is the local one (the proxy
		// enforces it anyway).
		"ANTHROPIC_MODEL="+model,
		"ANTHROPIC_SMALL_FAST_MODEL="+model,
		"ANTHROPIC_DEFAULT_OPUS_MODEL="+model,
		"ANTHROPIC_DEFAULT_SONNET_MODEL="+model,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL="+model,
		"CLAUDE_CODE_SUBAGENT_MODEL="+model,
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS="+localMaxOutput,
		// No telemetry, error reports or update checks: nothing leaves for
		// Anthropic from a local session.
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	)
	return out, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ollamaPort is where Ollama listens unless told otherwise.
const ollamaPort = "11434"

// directOllama reports whether the container can open a connection to
// Ollama on the host without the proxy. Brine cannot block that (Ollama has
// no authentication and the runtime decides what a container reaches), but
// the user should know. dial is net.DialTimeout in production.
func directOllama(dial func(network, addr string, timeout time.Duration) (net.Conn, error)) string {
	for _, host := range []string{"host.containers.internal", "host.docker.internal", "10.0.2.2"} {
		addr := net.JoinHostPort(host, ollamaPort)
		c, err := dial("tcp", addr, 300*time.Millisecond)
		if err == nil {
			c.Close()
			return addr
		}
	}
	return ""
}

// localBanner is shown above Claude Code in a local session.
func localBanner(model, direct string) string {
	b := "[brine] Local model (beta, experimental): " + model + ". It runs on this computer and is much weaker than Claude; expect mistakes.\n"
	if direct != "" {
		b += "[brine] Warning: this container can reach Ollama directly at " + direct + ", without Brine's proxy. See the README (local AI).\n"
	}
	return b
}
