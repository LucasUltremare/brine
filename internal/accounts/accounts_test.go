package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/store"
	"github.com/LucasUltremare/brine/internal/vault"
)

const canary = "sk-ant-oat01-BRINECANARY0123456789abcdefghijklmnopqrstuvwxyz"

// Tests use the vault's key file only: never the real keychain.
func newManager(t *testing.T) (*Manager, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v, err := vault.Open(context.Background(), st, vault.KeySource{Mode: "file", File: filepath.Join(dir, "vault.key")})
	if err != nil {
		t.Fatal(err)
	}
	return New(Config{Store: st, Vault: v, DataDir: dir, Image: "brine-base:test", Instance: "i-test"}), st, dir
}

func get(t *testing.T, m *Manager, id string) Info {
	t.Helper()
	in, err := m.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestPastedToken(t *testing.T) {
	ctx := context.Background()
	m, _, dir := newManager(t)

	if in := get(t, m, "claude"); in.Connected {
		t.Fatal("connected before anything was added")
	}
	if l, _ := m.Launch(ctx, "claude"); l.AuthMode != "none" || len(l.Secrets) != 0 {
		t.Fatalf("launch without an account: %+v", l)
	}

	// Bad pastes are refused without echoing the value.
	for _, bad := range []string{"short", canary + " extra", "\"" + canary + "\"", canary + "\nsecond"} {
		_, err := m.SetSecret(ctx, "claude", MethodToken, bad)
		if !errors.Is(err, ErrInput) {
			t.Fatalf("accepted %q", bad)
		}
		if strings.Contains(err.Error(), "BRINECANARY") || strings.Contains(err.Error(), "short") {
			t.Fatalf("error echoes the value: %v", err)
		}
	}
	if _, err := m.SetSecret(ctx, "gemini", MethodToken, canary); !errors.Is(err, ErrInput) {
		t.Fatal("gemini accepted a subscription token")
	}
	if _, err := m.SetSecret(ctx, "nope", MethodAPIKey, canary); !errors.Is(err, ErrNotFound) {
		t.Fatal("unknown account accepted")
	}

	// Surrounding whitespace from a copy is fine.
	in, err := m.SetSecret(ctx, "claude", MethodToken, "  "+canary+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if !in.Connected || in.Method != MethodToken || len(in.Fingerprint) != 8 || in.ConnectedAt == nil {
		t.Fatalf("info: %+v", in)
	}
	b, _ := json.Marshal(m.List(ctx))
	if strings.Contains(string(b), "BRINECANARY") || strings.Contains(string(b), canary[len(canary)-8:]) {
		t.Fatal("the list carries the token")
	}

	l, err := m.Launch(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if l.AuthMode != "subscription" || l.Secrets["CLAUDE_CODE_OAUTH_TOKEN"] != canary || len(l.Secrets) != 1 {
		t.Fatalf("launch: mode %q, %d secrets", l.AuthMode, len(l.Secrets))
	}
	if l, _ := m.Launch(ctx, "codex"); len(l.Secrets) != 0 {
		t.Fatal("codex received claude's token")
	}

	// The database holds ciphertext only.
	raw, err := os.ReadFile(filepath.Join(dir, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "BRINECANARY") {
		t.Fatal("token in plain text in the database")
	}

	// Switching to an API key drops the token.
	if _, err := m.SetSecret(ctx, "claude", MethodAPIKey, "sk-ant-api03-"+strings.Repeat("k", 40)); err != nil {
		t.Fatal(err)
	}
	l, _ = m.Launch(ctx, "claude")
	if l.AuthMode != "api_key" || l.Secrets["ANTHROPIC_API_KEY"] == "" || l.Secrets["CLAUDE_CODE_OAUTH_TOKEN"] != "" {
		t.Fatalf("after switching: %+v", l.AuthMode)
	}
	if m.cfg.Vault.Has(ctx, secretName("claude", MethodToken)) {
		t.Fatal("old token kept")
	}

	if err := m.Remove(ctx, "claude"); err != nil {
		t.Fatal(err)
	}
	if in := get(t, m, "claude"); in.Connected || in.Fingerprint != "" {
		t.Fatalf("after remove: %+v", in)
	}
	if m.cfg.Vault.Has(ctx, secretName("claude", MethodAPIKey)) {
		t.Fatal("key kept after remove")
	}
}

func TestDeviceSignIn(t *testing.T) {
	ctx := context.Background()
	m, _, _ := newManager(t)

	if _, err := m.LoginSpec("gemini"); !errors.Is(err, ErrInput) {
		t.Fatal("gemini has no sign-in command")
	}
	s, err := m.LoginSpec("codex")
	if err != nil {
		t.Fatal(err)
	}
	if !env.ValidName(s.Name) || !strings.HasPrefix(s.Name, "brine-l-") || !s.HomeTmpfs {
		t.Fatalf("spec: %+v", s)
	}
	if strings.Join(s.Cmd, " ") != "codex login --device-auth" || len(s.Mounts) != 1 || s.Mounts[0].Target != env.HomeDir+"/.codex" {
		t.Fatalf("spec: %v %+v", s.Cmd, s.Mounts)
	}
	args, err := env.InteractiveArgs(s, false, false)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--rm", "-it", "--read-only", "--cap-drop ALL", "--tmpfs " + env.HomeDir + ":"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
	if !get(t, m, "codex").SignInOpen {
		t.Fatal("sign-in not marked open")
	}
	if _, err := m.LoginSpec("codex"); !errors.Is(err, ErrBusy) {
		t.Fatal("two sign-ins at once")
	}

	// Closed without finishing: still not connected.
	if in := m.LoginDone(ctx, "codex"); in.Connected || in.SignInOpen {
		t.Fatalf("after an abandoned sign-in: %+v", in)
	}

	// An API key first, then the device sign-in replaces it.
	if _, err := m.SetSecret(ctx, "codex", MethodAPIKey, "sk-proj-"+strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	if l, _ := m.Launch(ctx, "codex"); l.AuthMode != "api_key" || l.Secrets["OPENAI_API_KEY"] == "" {
		t.Fatal("api key not launched")
	}
	if _, err := m.LoginSpec("codex"); err != nil {
		t.Fatal(err)
	}
	// What the CLI writes; Brine only checks that it exists.
	if err := os.WriteFile(filepath.Join(m.Dir("codex"), "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	in := m.LoginDone(ctx, "codex")
	if !in.Connected || in.Method != MethodDevice {
		t.Fatalf("after sign-in: %+v", in)
	}
	l, _ := m.Launch(ctx, "codex")
	if l.AuthMode != "subscription" || len(l.Secrets) != 0 {
		t.Fatalf("device launch: %+v", l)
	}
	if m.cfg.Vault.Has(ctx, secretName("codex", MethodAPIKey)) {
		t.Fatal("api key kept after the device sign-in")
	}
	if ms := m.Mounts("codex"); len(ms) != 1 || ms[0].Source != m.Dir("codex") {
		t.Fatalf("mounts: %+v", ms)
	}
	if len(m.Mounts("claude")) != 0 || len(m.Mounts("github")) != 0 || len(m.Mounts("shell")) != 0 {
		t.Fatal("claude, github and shell sessions get no sign-in folder")
	}
	if ms := m.Mounts("antigravity"); len(ms) != 1 || ms[0].Target != env.HomeDir+"/.local/share/keyrings" {
		t.Fatalf("antigravity mounts: %v", ms)
	}
	as, err := m.LoginSpec("antigravity")
	if err != nil {
		t.Fatal(err)
	}
	if as.Cmd[0] != "brine-keyring" || !strings.Contains(strings.Join(as.Cmd, " "), "agy login --no-browser && agy login --status") {
		t.Fatalf("antigravity sign-in: %v", as.Cmd)
	}
	if in := m.LoginDone(ctx, "antigravity"); in.Connected {
		t.Fatal("antigravity connected without the marker")
	}

	// GitHub's sign-in is never handed to sessions. It runs without
	// prompts, which the web terminal cannot answer.
	gs, err := m.LoginSpec("github")
	if err != nil {
		t.Fatal(err)
	}
	if gs.Env["GH_PROMPT_DISABLED"] != "1" || gs.Env["TERM"] == "" {
		t.Fatalf("github sign-in env: %v", gs.Env)
	}
	if err := os.WriteFile(filepath.Join(m.Dir("github"), "hosts.yml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if in := m.LoginDone(ctx, "github"); !in.Connected {
		t.Fatal("github not connected")
	}
	if l, _ := m.Launch(ctx, "github"); len(l.Secrets) != 0 {
		t.Fatal("github launch")
	}

	// Disconnect empties the folder.
	if err := m.Remove(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.Dir("codex"), "auth.json")); !os.IsNotExist(err) {
		t.Fatal("sign-in file kept after disconnect")
	}
	if get(t, m, "codex").Connected {
		t.Fatal("still connected")
	}
}

// Claude Code on a subscription starts on Opus unless the user chooses;
// with an API key the CLI decides. The model reaches the container as plain
// environment, and only Claude Code has a choice.
func TestModel(t *testing.T) {
	ctx := context.Background()
	m, _, _ := newManager(t)
	if env := m.CLIEnv(ctx, "claude"); env != nil {
		t.Fatalf("env without an account: %v", env)
	}
	if _, err := m.SetSecret(ctx, "claude", MethodToken, canary); err != nil {
		t.Fatal(err)
	}
	if in := get(t, m, "claude"); in.Model != "opus" || len(in.Models) == 0 {
		t.Fatalf("subscription default: %+v", in)
	}
	if env := m.CLIEnv(ctx, "claude"); env["ANTHROPIC_MODEL"] != "opus" {
		t.Fatalf("env: %v", env)
	}
	if in, err := m.SetModel(ctx, "claude", "sonnet"); err != nil || in.Model != "sonnet" {
		t.Fatalf("set sonnet: %+v %v", in, err)
	}
	if in, err := m.SetModel(ctx, "claude", "fable"); err != nil || in.Model != "fable" {
		t.Fatalf("fable: %+v %v", in, err)
	}
	if in, err := m.SetModel(ctx, "claude", ModelDefault); err != nil || in.Model != "" {
		t.Fatalf("set default: %+v %v", in, err)
	}
	if env := m.CLIEnv(ctx, "claude"); env != nil {
		t.Fatalf("CLI's own choice still sets a model: %v", env)
	}
	for _, bad := range []string{"", "gpt-5", "opus; rm -rf /"} {
		if _, err := m.SetModel(ctx, "claude", bad); !errors.Is(err, ErrInput) {
			t.Fatalf("accepted model %q", bad)
		}
	}
	if _, err := m.SetModel(ctx, "codex", "opus"); !errors.Is(err, ErrInput) {
		t.Fatal("codex accepted a model")
	}

	m2, _, _ := newManager(t)
	if _, err := m2.SetSecret(ctx, "claude", MethodAPIKey, "sk-ant-api03-"+strings.Repeat("k", 40)); err != nil {
		t.Fatal(err)
	}
	if in := get(t, m2, "claude"); in.Model != "" {
		t.Fatalf("API key default: %+v", in)
	}
}
