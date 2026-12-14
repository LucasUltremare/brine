package main

// Every session's workspace is Brine's own clone in its own container, so
// the CLIs are told to trust it: a trust prompt there only stalls the
// session. With full access (Brine's default) they also run without asking
// before each command or edit; the container is the boundary.

// trustWorkspace marks /workspace as trusted for cli.
func trustWorkspace(cli string, argv []string) []string {
	switch cli {
	case "claude":
		_ = mergeJSON(".claude.json", func(cfg map[string]any) {
			projects, _ := cfg["projects"].(map[string]any)
			if projects == nil {
				projects = map[string]any{}
			}
			ws, _ := projects[workdir].(map[string]any)
			if ws == nil {
				ws = map[string]any{}
			}
			ws["hasTrustDialogAccepted"] = true
			projects[workdir] = ws
			cfg["projects"] = projects
		})
	case "codex":
		return append(append([]string{}, argv...), "-c", `projects={"/workspace"={trust_level="trusted"}}`)
	case "gemini":
		_ = mergeJSON(".gemini/trustedFolders.json", func(cfg map[string]any) { cfg[workdir] = "TRUST_FOLDER" })
	}
	return argv
}

// fullAccess lets cli act without asking first.
func fullAccess(cli string, argv []string) []string {
	switch cli {
	case "claude":
		// The one-time warning about this mode would stall the session too.
		_ = mergeJSON(".claude.json", func(cfg map[string]any) { cfg["bypassPermissionsModeAccepted"] = true })
		return append(append([]string{}, argv...), "--dangerously-skip-permissions")
	case "codex":
		return append(append([]string{}, argv...), "--dangerously-bypass-approvals-and-sandbox")
	case "gemini":
		return append(append([]string{}, argv...), "--yolo")
	}
	return argv
}
