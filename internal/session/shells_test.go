package session

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/execx"
	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/store"
)

// tmuxBackend answers the tmux calls a shell tab makes.
type tmuxBackend struct {
	*fakeBackend
	sessions string // what `tmux list-sessions` prints
	cwd      string // what the CLI's pane reports
	killCode int
}

func (b *tmuxBackend) Exec(ctx context.Context, name string, argv []string, o env.ExecOpts) (execx.Result, error) {
	if len(argv) > 0 && argv[0] == "tmux" {
		b.fakeBackend.mu.Lock()
		b.fakeBackend.execs = append(b.fakeBackend.execs, append([]string{name}, argv...))
		b.fakeBackend.mu.Unlock()
		switch {
		case slices.Contains(argv, "list-sessions"):
			return execx.Result{Stdout: []byte(b.sessions)}, nil
		case slices.Contains(argv, "display-message"):
			return execx.Result{Stdout: []byte(b.cwd)}, nil
		case slices.Contains(argv, "kill-session"):
			return execx.Result{Code: b.killCode}, nil
		}
		return execx.Result{}, nil
	}
	return b.fakeBackend.Exec(ctx, name, argv, o)
}

func shellSetup(t *testing.T) (*Manager, *tmuxBackend, store.Session) {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	tb := &tmuxBackend{fakeBackend: newFake(), cwd: "/workspace/api\n"}
	m := New(st, tb, gitx.New(), Config{DataDir: data, Image: "brine-base:test", MaxActive: 8})
	if _, err := m.AddProject(context.Background(), gitRepo(t), "api"); err != nil {
		t.Fatal(err)
	}
	x, _, err := m.Create(context.Background(), CreateRequest{Project: "api", CLI: "claude", WaitReady: true})
	if err != nil {
		t.Fatal(err)
	}
	return m, tb, x
}

func lastTmux(b *tmuxBackend, verb string) []string {
	for i := len(b.execs) - 1; i >= 0; i-- {
		if slices.Contains(b.execs[i], verb) {
			return b.execs[i]
		}
	}
	return nil
}

func TestParseShells(t *testing.T) {
	got := parseShells("main\nsh-10\nsh-2\nsh-2\nsh-0\nsh-1; rm\n sh-1 \nsh-100\n\n")
	if !slices.Equal(got, []string{"sh-1", "sh-2", "sh-10"}) {
		t.Fatalf("got %v", got)
	}
	var many strings.Builder
	for i := 1; i < 20; i++ {
		many.WriteString("sh-" + string(rune('0'+i%10)) + "\nsh-1" + string(rune('0'+i%10)) + "\n")
	}
	if n := len(parseShells(many.String())); n > MaxShells {
		t.Fatalf("not capped: %d", n)
	}
}

func TestNextShell(t *testing.T) {
	if nextShell(nil) != "sh-1" || nextShell([]string{"sh-1", "sh-3"}) != "sh-2" {
		t.Fatal("lowest free name expected")
	}
}

func TestSafeDir(t *testing.T) {
	for in, want := range map[string]string{
		"/workspace/api\n": "/workspace/api",
		"relative":         env.Workdir,
		"/a\x1b[31m":       env.Workdir,
		"":                 env.Workdir,
	} {
		if got := safeDir(in); got != want {
			t.Errorf("safeDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOpenAndCloseShell(t *testing.T) {
	ctx := context.Background()
	m, tb, x := shellSetup(t)

	_, id, err := m.OpenShell(ctx, x.Name)
	if err != nil || id != "sh-1" {
		t.Fatalf("open: %q %v", id, err)
	}
	c := lastTmux(tb, "new-session")
	if c == nil || !slices.Contains(c, "sh-1") || !slices.Contains(c, "/workspace/api") {
		t.Fatalf("new-session call: %v", c)
	}

	tb.sessions = "main\nsh-1\nsh-2\n"
	if _, ids, err := m.Shells(ctx, x.Name); err != nil || !slices.Equal(ids, []string{"sh-1", "sh-2"}) {
		t.Fatalf("list: %v %v", ids, err)
	}
	if _, id, _ := m.OpenShell(ctx, x.Name); id != "sh-3" {
		t.Fatalf("next name: %q", id)
	}

	if _, err := m.CloseShell(ctx, x.Name, "sh-2"); err != nil {
		t.Fatal(err)
	}
	if c := lastTmux(tb, "kill-session"); !slices.Contains(c, "=sh-2") {
		t.Fatalf("kill-session call: %v", c)
	}
	// Only extra shells can be closed: never the CLI's own tmux session.
	for _, bad := range []string{"main", "", "-t", "sh-1;x", "sh-0"} {
		if _, err := m.CloseShell(ctx, x.Name, bad); !errors.Is(err, ErrBadRequest) {
			t.Errorf("CloseShell(%q): %v", bad, err)
		}
	}
	tb.killCode = 1
	if _, err := m.CloseShell(ctx, x.Name, "sh-4"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("closing a missing shell: %v", err)
	}
}

func TestShellLimit(t *testing.T) {
	m, tb, x := shellSetup(t)
	tb.sessions = "sh-1\nsh-2\nsh-3\nsh-4\nsh-5\nsh-6\n"
	if _, _, err := m.OpenShell(context.Background(), x.Name); !errors.Is(err, ErrLimit) {
		t.Fatalf("over the limit: %v", err)
	}
}

func TestShellsNeedARunningSession(t *testing.T) {
	ctx := context.Background()
	m, _, x := shellSetup(t)
	if _, err := m.Do(ctx, x.Name, Stop); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.OpenShell(ctx, x.Name); !errors.Is(err, ErrConflict) {
		t.Fatalf("open on a stopped session: %v", err)
	}
	if _, _, err := m.Shells(ctx, x.Name); !errors.Is(err, ErrConflict) {
		t.Fatalf("list on a stopped session: %v", err)
	}
}

func TestShellAttachCommand(t *testing.T) {
	m, _, x := shellSetup(t)
	if _, _, _, _, err := m.ShellAttachCommand(context.Background(), x.Name, "main"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("attach to main as a shell: %v", err)
	}
	if _, _, _, _, err := m.ShellAttachCommand(context.Background(), x.Name, "sh-2"); err != nil {
		t.Fatal(err)
	}
}
