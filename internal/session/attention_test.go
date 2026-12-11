package session

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func writeAttn(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
}

func TestAttention(t *testing.T) {
	ctx := context.Background()
	m, _, _ := setup(t, 8)
	rec := &recorder{}
	m.SetEvents(rec)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	p := m.attentionFile(x.ID)
	now := strconv.FormatInt(time.Now().UnixMilli(), 10)

	m.pollAttention(ctx)
	if st, _ := m.Attention(x.ID); st != "" {
		t.Fatalf("state before any hook: %q", st)
	}
	writeAttn(t, p, "done "+now+"\n")
	m.pollAttention(ctx)
	if st, _ := m.Attention(x.ID); st != AttentionDone {
		t.Fatalf("got %q", st)
	}
	vs, _ := m.List(ctx, false)
	if vs[0].Attention != AttentionDone || vs[0].AttentionAt == nil {
		t.Fatalf("list: %+v", vs[0])
	}
	// WaitAttention returns at once for done
	if st, err := m.WaitAttention(ctx, x.ID, time.Second); err != nil || st != AttentionDone {
		t.Fatalf("wait: %q %v", st, err)
	}
	// input → working, and the wait then blocks until the file changes
	m.MarkInput(ctx, x)
	if st, _ := m.Attention(x.ID); st != AttentionWorking {
		t.Fatalf("after input: %q", st)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(100 * time.Millisecond)
		future := time.Now().Add(2 * time.Second)
		writeAttn(t, p, "waiting "+now+"\n")
		_ = os.Chtimes(p, future, future)
		m.pollAttention(ctx)
	}()
	if st, _ := m.WaitAttention(ctx, x.ID, 5*time.Second); st != AttentionWaiting {
		t.Fatalf("wait 2: %q", st)
	}
	<-done
	// garbage and links are ignored
	writeAttn(t, p, "rm -rf / 1\n")
	if _, _, _, ok := readAttention(p); ok {
		t.Fatal("accepted garbage")
	}
	os.Remove(p)
	target := filepath.Join(t.TempDir(), "x")
	os.WriteFile(target, []byte("done 1\n"), 0o600)
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := readAttention(p); ok {
		t.Fatal("followed a link")
	}
	// events: a session.attention for each change
	n := 0
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, e := range rec.evs {
		if e == EventSessionAttention {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("attention events: %d in %v", n, rec.evs)
	}
}

type connectedCreds struct {
	fakeCreds
	on map[string]bool
}

func (c *connectedCreds) Connected(_ context.Context, cli string) bool { return c.on[cli] }

func TestAgentCLIPicksAConnectedAccount(t *testing.T) {
	m := &Manager{}
	ctx := context.Background()
	if got := m.agentCLI(ctx); got != "claude" {
		t.Fatalf("no accounts: %q", got)
	}
	m.SetCredentials(&connectedCreds{on: map[string]bool{"codex": true, "gemini": true}})
	if got := m.agentCLI(ctx); got != "codex" {
		t.Fatalf("codex and gemini connected: %q", got)
	}
	m.SetCredentials(&connectedCreds{on: map[string]bool{"gemini": true}})
	if got := m.agentCLI(ctx); got != "gemini" {
		t.Fatalf("only gemini: %q", got)
	}
	m.SetCredentials(&connectedCreds{on: map[string]bool{"claude": true, "gemini": true}})
	if got := m.agentCLI(ctx); got != "claude" {
		t.Fatalf("claude first: %q", got)
	}
}
