package session

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/store"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// remoteWorld is a manager with the project "api", whose folder was cloned
// from a remote; push adds a commit to the remote.
func remoteWorld(t *testing.T, spares int) (m *Manager, folder string, push func() string) {
	t.Helper()
	root, data := t.TempDir(), t.TempDir()
	st, err := store.Open(filepath.Join(data, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m = New(st, newFake(), gitx.New(), Config{DataDir: data, Image: "brine-base:test", Spares: spares})
	t.Cleanup(m.WaitSpares)
	other := gitRepo(t)
	remote := filepath.Join(root, "remote.git")
	folder = filepath.Join(root, "folder")
	gitIn(t, root, "clone", "-q", "--bare", other, remote)
	gitIn(t, other, "remote", "add", "origin", remote)
	gitIn(t, root, "clone", "-q", remote, folder)
	if _, err := m.AddProject(context.Background(), folder, "api"); err != nil {
		t.Fatal(err)
	}
	m.WaitSpares()
	return m, folder, func() string {
		t.Helper()
		gitIn(t, other, "commit", "-q", "--allow-empty", "-m", "pushed")
		gitIn(t, other, "push", "-q", "origin", "main")
		return gitIn(t, other, "rev-parse", "HEAD")
	}
}

func TestSessionStartsFromTheRemote(t *testing.T) {
	ctx := context.Background()
	m, folder, push := remoteWorld(t, 1)
	old, head := gitIn(t, folder, "rev-parse", "HEAD"), push()

	x, tm, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil || tm.FromSpare {
		t.Fatalf("create: %+v %v", tm, err)
	}
	if got := gitIn(t, x.ClonePath, "rev-parse", "HEAD"); got != head {
		t.Fatalf("the session is at %s, want the remote's %s", got, head)
	}
	if gitIn(t, folder, "rev-parse", "HEAD") != old {
		t.Fatal("the folder moved")
	}
	// The spare made meanwhile is at the remote's commit too, and is used.
	m.WaitSpares()
	y, tm, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil || !tm.FromSpare || gitIn(t, y.ClonePath, "rev-parse", "HEAD") != head {
		t.Fatalf("spare: %+v %v", tm, err)
	}
	// A ref that was asked for wins.
	z, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell", Ref: old})
	if err != nil || gitIn(t, z.ClonePath, "rev-parse", "HEAD") != old {
		t.Fatalf("--ref: %v", err)
	}
}

func TestSessionStartsFromTheFolder(t *testing.T) {
	ctx := context.Background()
	m, folder, push := remoteWorld(t, 0)
	var asked atomic.Int32
	m.SetRemoteFetcher(func(context.Context, string, string, string, error) error { asked.Add(1); return nil })
	push()
	gitIn(t, folder, "checkout", "-q", "-b", "topic")
	gitIn(t, folder, "remote", "set-url", "origin", "/nowhere")
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil || gitIn(t, x.ClonePath, "rev-parse", "HEAD") != gitIn(t, folder, "rev-parse", "HEAD") {
		t.Fatalf("another branch: %v", err)
	}
	if asked.Load() != 0 {
		t.Fatal("the remote was read for nothing")
	}
}

func TestRemoteThatCannotBeRead(t *testing.T) {
	ctx := context.Background()
	m, folder, push := remoteWorld(t, 0)
	remote, old := gitIn(t, folder, "remote", "get-url", "origin"), gitIn(t, folder, "rev-parse", "HEAD")
	gitIn(t, folder, "remote", "set-url", "origin", "/nowhere")
	create := func() string {
		t.Helper()
		x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
		if err != nil {
			t.Fatal(err)
		}
		return gitIn(t, x.ClonePath, "rev-parse", "HEAD")
	}
	asked := 0
	m.SetRemoteFetcher(func(_ context.Context, project, dir, branch string, hostErr error) error {
		asked++
		if project == "" || dir != gitIn(t, dir, "rev-parse", "--show-toplevel") || branch != "main" || hostErr == nil {
			t.Errorf("asked with %q %q %q %v", project, dir, branch, hostErr)
		}
		return errors.New("offline")
	})
	if create() != old || create() != old || asked != 1 {
		t.Fatalf("offline: asked %d times, want 1", asked)
	}

	// The GitHub account can read what the computer's git cannot.
	head := push()
	m.remote.m = nil
	m.SetRemoteFetcher(func(_ context.Context, _, dir, _ string, _ error) error {
		gitIn(t, dir, "fetch", "-q", remote, "+refs/heads/main:refs/remotes/origin/main")
		return nil
	})
	if got := create(); got != head {
		t.Fatalf("at %s, want %s", got, head)
	}
}

// A slow remote does not hold a session up, and is not asked twice at once.
func TestSlowRemote(t *testing.T) {
	m, folder, _ := remoteWorld(t, 0)
	gitIn(t, folder, "remote", "set-url", "origin", "/nowhere")
	release := make(chan struct{})
	var asked atomic.Int32
	m.SetRemoteFetcher(func(context.Context, string, string, string, error) error { asked.Add(1); <-release; return nil })
	p, err := m.st.Project(context.Background(), "api")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	began := time.Now()
	m.startOf(ctx, p)
	if d := time.Since(began); d > remoteWait {
		t.Fatalf("waited %s", d)
	}
	if a, b := m.fetchRemote(p, "main"), m.fetchRemote(p, "main"); a == nil || a != b {
		t.Fatal("not the fetch under way")
	}
	close(release)
	m.WaitSpares()
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
	if m.fetchRemote(p, "main") != nil {
		t.Fatal("asked again right after an answer")
	}
}
