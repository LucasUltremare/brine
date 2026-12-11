package session

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/env"
)

// hostHome builds a host home with CLI setups, credentials next to them,
// links and a missing item.
func hostHome(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	elsewhere := t.TempDir()
	mk := func(rel string) {
		if err := os.MkdirAll(filepath.Join(h, rel), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := func(rel string) {
		if err := os.WriteFile(filepath.Join(h, rel), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(rel string) {
		if err := os.Symlink(elsewhere, filepath.Join(h, rel)); err != nil {
			t.Fatal(err)
		}
	}
	mk(".claude/agents")
	file(".claude/CLAUDE.md")
	link(".claude/commands") // a link: skipped, not followed
	// .claude/skills is missing
	file(".claude/.credentials.json")
	file(".claude/settings.json")
	file(".claude.json")
	mk(".codex")
	file(".codex/AGENTS.md")
	file(".codex/auth.json")
	file(".codex/config.toml")
	mk(".gemini/commands")
	link(".gemini/GEMINI.md")
	file(".gemini/settings.json")
	return h
}

type setupCreds struct{ codexDir string }

func (c *setupCreds) Launch(context.Context, string) (env.Launch, error) {
	return env.Launch{AuthMode: "none"}, nil
}

func (c *setupCreds) Mounts(cli string) []env.Mount {
	if cli == "codex" {
		return []env.Mount{{Source: c.codexDir, Target: env.HomeDir + "/.codex"}}
	}
	return nil
}

func setupOnly(ms []env.Mount) []env.Mount {
	var out []env.Mount
	for _, m := range ms {
		if m.Setup {
			out = append(out, m)
		}
	}
	return out
}

func targets(ms []env.Mount) []string {
	var out []string
	for _, m := range ms {
		out = append(out, strings.TrimPrefix(m.Target, env.HomeDir+"/"))
	}
	return out
}

func TestHostSetupMounts(t *testing.T) {
	ctx := context.Background()
	m, fb, data := setup(t, 20)
	home := hostHome(t)
	m.cfg.HostHome = home
	codexDir := t.TempDir()
	m.SetCredentials(&setupCreds{codexDir: codexDir})

	// Off by default: nothing from the host.
	if m.HostSetup(ctx) {
		t.Fatal("on by default")
	}
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if ms := fb.specs[x.ContainerName].Mounts; len(ms) != 2 || len(setupOnly(ms)) != 0 {
		t.Fatalf("setting off: %+v", ms)
	}
	if _, err := os.Lstat(filepath.Join(data, "sessions", x.ID, "home", ".claude")); err == nil {
		t.Fatal("setting off made mount points")
	}

	if err := m.st.SetSetting(ctx, SettingHostSetup, "true"); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"claude":      {".claude/CLAUDE.md", ".claude/agents"}, // commands is a link, skills missing
		"codex":       {".codex/AGENTS.md"},                    // prompts missing
		"gemini":      {".gemini/commands"},                    // GEMINI.md is a link
		"antigravity": nil,
		"shell":       nil,
	}
	for cli, w := range want {
		y, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: cli})
		if err != nil {
			t.Fatalf("%s: %v", cli, err)
		}
		ms := fb.specs[y.ContainerName].Mounts
		got := setupOnly(ms)
		if !slices.Equal(targets(got), w) {
			t.Errorf("%s: setup mounts %v, want %v", cli, targets(got), w)
		}
		for _, mt := range ms {
			if credentialFile(mt.Source) {
				t.Errorf("%s: credentials mounted: %+v", cli, mt)
			}
		}
		for _, mt := range got {
			rel := strings.TrimPrefix(mt.Target, env.HomeDir+"/")
			if !mt.ReadOnly || mt.Source != filepath.Join(home, rel) {
				t.Errorf("%s: %+v", cli, mt)
			}
		}
		// The mount points exist, empty, in the folder that holds them.
		holder := filepath.Join(data, "sessions", y.ID, "home")
		if cli == "codex" {
			holder = codexDir
		}
		for _, rel := range w {
			if cli == "codex" {
				rel = strings.TrimPrefix(rel, ".codex/") // inside the sign-in folder
			}
			fi, err := os.Lstat(filepath.Join(holder, rel))
			if err != nil {
				t.Errorf("%s: no mount point for %s: %v", cli, rel, err)
				continue
			}
			if strings.HasSuffix(rel, ".md") != fi.Mode().IsRegular() || fi.Size() != 0 && fi.Mode().IsRegular() {
				t.Errorf("%s: mount point %s: %v", cli, rel, fi.Mode())
			}
		}
	}

	// The Brine agent keeps its own instructions.
	m.SetAgent(AgentConfig{MCPURL: "http://10.0.2.2:7434/mcp", Token: func(string) string { return "t" }})
	a, err := m.AskBrine(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if ms := setupOnly(fb.specs[a.ContainerName].Mounts); len(ms) != 0 {
		t.Fatalf("agent got the user's setup: %+v", ms)
	}
}

func credentialFile(p string) bool {
	switch path.Base(p) {
	case ".credentials.json", ".claude.json", "settings.json", "auth.json", "config.toml":
		return true
	}
	return false
}

// A stopped container keeps its mounts: starting it again after the setting
// changed makes it again from the current spec.
func TestHostSetupOnRestart(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 8)
	m.cfg.HostHome = hostHome(t)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	restart := func() []env.Mount {
		t.Helper()
		if _, err := m.Do(ctx, x.ID, Stop); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Do(ctx, x.ID, Start); err != nil {
			t.Fatal(err)
		}
		if fb.state[x.ContainerName].State != "running" {
			t.Fatalf("not running: %+v", fb.state[x.ContainerName])
		}
		return setupOnly(fb.specs[x.ContainerName].Mounts)
	}
	_ = m.st.SetSetting(ctx, SettingHostSetup, "true")
	if got := restart(); len(got) != 2 {
		t.Fatalf("after turning on: %+v", got)
	}
	// Unchanged: a plain start, so the blanked record stays blank.
	fb.specs[x.ContainerName] = env.Spec{}
	if got := restart(); len(got) != 0 {
		t.Fatalf("recreated without a change: %+v", got)
	}
	_ = m.st.SetSetting(ctx, SettingHostSetup, "false")
	if got := restart(); len(got) != 0 || len(fb.specs[x.ContainerName].Mounts) != 2 {
		t.Fatalf("after turning off: %+v", fb.specs[x.ContainerName].Mounts)
	}
}

// The CLI folder itself being a link skips its items too.
func TestHostSetupSkipsLinkedCLIFolder(t *testing.T) {
	h := t.TempDir()
	real := t.TempDir()
	_ = os.WriteFile(filepath.Join(real, "CLAUDE.md"), []byte("x"), 0o600)
	if err := os.Symlink(real, filepath.Join(h, ".claude")); err != nil {
		t.Fatal(err)
	}
	if ms := setupItems(h, "claude"); len(ms) != 0 {
		t.Fatalf("followed a linked folder: %+v", ms)
	}
	if ms := setupItems("relative/home", "claude"); len(ms) != 0 {
		t.Fatalf("relative home: %+v", ms)
	}
}

// Mount points are never made through a link the container left in its home.
func TestMountPointRefusesLinks(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	base := []env.Mount{{Source: home, Target: env.HomeDir}}
	if err := os.Symlink(outside, filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	if err := mountPoint(base, env.HomeDir+"/.claude/CLAUDE.md", true); err == nil {
		t.Fatal("made a mount point through a link")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Fatalf("wrote outside the home: %v", ents)
	}
	// A link at the item itself is refused too.
	_ = os.MkdirAll(filepath.Join(home, ".gemini"), 0o700)
	_ = os.Symlink(filepath.Join(outside, "x"), filepath.Join(home, ".gemini", "GEMINI.md"))
	if err := mountPoint(base, env.HomeDir+"/.gemini/GEMINI.md", true); err == nil {
		t.Fatal("accepted a link as the mount point")
	}
	if _, err := os.Lstat(filepath.Join(outside, "x")); err == nil {
		t.Fatal("created the link's target")
	}
	// A folder where a file belongs is refused; a fresh path is made.
	_ = os.MkdirAll(filepath.Join(home, ".codex", "AGENTS.md"), 0o700)
	if err := mountPoint(base, env.HomeDir+"/.codex/AGENTS.md", true); err == nil {
		t.Fatal("accepted a folder for a file")
	}
	if err := mountPoint(base, env.HomeDir+"/.claude2/skills", false); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(home, ".claude2", "skills")); err != nil || !fi.IsDir() {
		t.Fatalf("skills: %v", err)
	}
	if err := mountPoint(nil, env.HomeDir+"/.claude/agents", false); err == nil {
		t.Fatal("no holder accepted")
	}
}
