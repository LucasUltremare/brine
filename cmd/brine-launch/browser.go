package main

// Every session has a headless browser for its CLI: brine-browser-mcp, a
// Playwright MCP server driving the image's Chromium (see image/Dockerfile).
// Codex and Gemini find it in their system config (/etc/codex/config.toml,
// /etc/gemini-cli/settings.json). Claude Code and the Antigravity CLI have no
// system-level MCP list that keeps the user's own servers, so it is added to
// their user config here, unless the user already has a server of that name.

const (
	browserServer  = "browser"
	browserCommand = "brine-browser-mcp"
)

// addBrowserMCP registers the browser for Claude Code and the Antigravity
// CLI. Both files are written whatever the session's CLI is, so either CLI
// started from the session's shell has the browser too.
func addBrowserMCP() {
	_ = mergeJSON(".claude.json", func(cfg map[string]any) {
		addServer(cfg, map[string]any{"type": "stdio", "command": browserCommand, "args": []any{}})
	})
	_ = mergeJSON(".gemini/config/mcp_config.json", func(cfg map[string]any) {
		addServer(cfg, map[string]any{"command": browserCommand})
	})
}

// addServer adds the browser to cfg's mcpServers unless one is there.
func addServer(cfg map[string]any, server map[string]any) {
	servers, _ := cfg["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	if _, ok := servers[browserServer]; ok {
		return
	}
	servers[browserServer] = server
	cfg["mcpServers"] = servers
}
