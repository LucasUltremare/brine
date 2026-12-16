package watch

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/execx"
	"github.com/LucasUltremare/brine/internal/store"
)

type fakeStore struct {
	mu       sync.Mutex
	settings map[string]string
	projects []store.Project
	sessions []store.Session
}

func newStore() *fakeStore { return &fakeStore{settings: map[string]string{}} }

func (f *fakeStore) Setting(_ context.Context, k string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.settings[k]
	return v, ok, nil
}

func (f *fakeStore) SetSetting(_ context.Context, k, v string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settings[k] = v
	return nil
}

func (f *fakeStore) Projects(context.Context) ([]store.Project, error) { return f.projects, nil }

func (f *fakeStore) Sessions(context.Context, bool) ([]store.Session, error) { return f.sessions, nil }

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+dir,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// world is a remote (bare), the project's folder on this computer (a clone
// of it) and someone else's clone that pushes news.
type world struct {
	remote, host, other string
}

func newWorld(t *testing.T) world {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	w := world{remote: filepath.Join(root, "remote.git"), host: filepath.Join(root, "host"), other: filepath.Join(root, "other")}
	git(t, root, "init", "-q", "--bare", "-b", "main", w.remote)
	git(t, root, "clone", "-q", w.remote, w.other)
	git(t, w.other, "checkout", "-q", "-b", "main")
	commit(t, w.other, "first")
	git(t, w.other, "push", "-q", "origin", "main")
	git(t, root, "clone", "-q", w.remote, w.host)
	return w
}

func commit(t *testing.T, dir, msg string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(msg+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-qm", msg)
	return git(t, dir, "rev-parse", "HEAD")
}

func find(ups []Update, branch string) (Update, bool) {
	for _, u := range ups {
		if u.Branch == branch {
			return u, true
		}
	}
	return Update{}, false
}

func TestCheckReportsNews(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	st := newStore()
	st.projects = []store.Project{{ID: "p1", Name: "demo", HostPath: w.host}}
	st.sessions = []store.Session{
		{ID: "s1", ProjectID: "p1", Branch: "brine/alpha", Status: store.StatusRunning},
		{ID: "s2", ProjectID: "p1", Branch: "brine/gone", Status: store.StatusTrashed},
	}
	var published []Update
	wt := &Watcher{St: st, Publish: func(typ string, d any) {
		if typ != Event {
			t.Errorf("event type %q", typ)
		}
		published = append(published, d.(Update))
	}}
	if _, err := wt.SetConfig(ctx, Patch{Branches: &[]string{"release/*"}}); err != nil {
		t.Fatal(err)
	}

	// First look: remembers, says nothing.
	ups, err := wt.Check(ctx)
	if err != nil || len(ups) != 0 {
		t.Fatalf("first check = %v, %v", ups, err)
	}
	s := wt.Status(ctx)
	if len(s.Projects) != 1 || s.Projects[0].DefaultBranch != "main" || s.Projects[0].Error != "" {
		t.Fatalf("status = %+v", s.Projects)
	}

	hostRefs := git(t, w.host, "for-each-ref")
	hostHead := git(t, w.host, "rev-parse", "HEAD")

	oldMain := git(t, w.other, "rev-parse", "HEAD")
	newMain := commit(t, w.other, "second")
	git(t, w.other, "push", "-q", "origin", "main")
	git(t, w.other, "push", "-q", "origin", "main:brine/alpha")  // a session's branch
	git(t, w.other, "push", "-q", "origin", "main:release/1.0")  // matches a pattern
	git(t, w.other, "push", "-q", "origin", "main:someone/else") // not followed
	git(t, w.other, "push", "-q", "origin", "main:brine/gone")   // trashed session: not followed

	ups, err = wt.Check(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ups) != 3 {
		t.Fatalf("updates = %+v", ups)
	}
	if u, ok := find(ups, "main"); !ok || u.Kind != KindMoved || !u.Default || u.Old != oldMain || u.New != newMain {
		t.Fatalf("main update = %+v", u)
	}
	if u, ok := find(ups, "brine/alpha"); !ok || u.Kind != KindNew || u.Default {
		t.Fatalf("session branch update = %+v", u)
	}
	if u, ok := find(ups, "release/1.0"); !ok || u.Kind != KindNew {
		t.Fatalf("pattern update = %+v", u)
	}
	if len(published) != 3 {
		t.Fatalf("published %d events", len(published))
	}

	// Nothing new: nothing to say.
	if ups, _ := wt.Check(ctx); len(ups) != 0 {
		t.Fatalf("quiet check = %+v", ups)
	}

	git(t, w.other, "push", "-q", "origin", ":release/1.0")
	ups, _ = wt.Check(ctx)
	if u, ok := find(ups, "release/1.0"); len(ups) != 1 || !ok || u.Kind != KindDeleted {
		t.Fatalf("deleted = %+v", ups)
	}

	// The watcher only read: the project's folder is as it was.
	if got := git(t, w.host, "for-each-ref"); got != hostRefs {
		t.Fatalf("host refs changed:\n%s\n---\n%s", hostRefs, got)
	}
	if got := git(t, w.host, "rev-parse", "HEAD"); got != hostHead {
		t.Fatal("host HEAD moved")
	}
	if got := git(t, w.host, "status", "--porcelain"); got != "" {
		t.Fatalf("host work tree changed: %s", got)
	}
	if len(wt.Status(ctx).Recent) != 4 {
		t.Fatalf("recent = %+v", wt.Status(ctx).Recent)
	}
}

func TestSeenSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	st := newStore()
	st.projects = []store.Project{{ID: "p1", Name: "demo", HostPath: w.host}}
	if _, err := (&Watcher{St: st}).Check(ctx); err != nil {
		t.Fatal(err)
	}
	commit(t, w.other, "while Brine was off")
	git(t, w.other, "push", "-q", "origin", "main")
	ups, err := (&Watcher{St: st}).Check(ctx)
	if err != nil || len(ups) != 1 || ups[0].Kind != KindMoved {
		t.Fatalf("after restart = %+v, %v", ups, err)
	}
}

func TestProjectWithoutRemote(t *testing.T) {
	ctx := context.Background()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	st := newStore()
	st.projects = []store.Project{{ID: "p1", Name: "local", HostPath: dir}}
	wt := &Watcher{St: st}
	if _, err := wt.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if p := wt.Status(ctx).Projects; len(p) != 1 || p[0].Error != "no origin remote" {
		t.Fatalf("status = %+v", p)
	}
}

// countingGit counts the remote calls.
type countingGit struct {
	mu    sync.Mutex
	calls int
}

func (c *countingGit) Run(_ context.Context, _ string, args []string, _ execx.Opts) (execx.Result, error) {
	if has(args, "ls-remote") {
		c.mu.Lock()
		c.calls++
		c.mu.Unlock()
	}
	if has(args, "get-url") {
		return execx.Result{Stdout: []byte("https://github.com/o/r.git\n")}, nil
	}
	return execx.Result{Stdout: []byte("ref: refs/heads/main\tHEAD\nabc\tHEAD\nabc\trefs/heads/main\n")}, nil
}

func (c *countingGit) n() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func has(args []string, s string) bool {
	for _, a := range args {
		if a == s {
			return true
		}
	}
	return false
}

func TestOffRunsNoGit(t *testing.T) {
	st := newStore()
	st.projects = []store.Project{{ID: "p1", Name: "demo", HostPath: "/nowhere"}}
	g := &countingGit{}
	wt := &Watcher{St: st, Git: g}
	if wt.Config(context.Background()).Enabled {
		t.Fatal("the watcher must be off by default")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	wt.Run(ctx, 10*time.Millisecond)
	if g.n() != 0 {
		t.Fatalf("git ran %d times while off", g.n())
	}
	if _, ok := st.settings[settingSeen]; ok {
		t.Fatal("state saved while off")
	}
}

func TestRunChecksOnInterval(t *testing.T) {
	st := newStore()
	st.projects = []store.Project{{ID: "p1", Name: "demo", HostPath: "/nowhere"}}
	g := &countingGit{}
	var mu sync.Mutex
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	wt := &Watcher{St: st, Git: g, Now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now }}
	on := true
	if _, err := wt.SetConfig(context.Background(), Patch{Enabled: &on}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { wt.Run(ctx, 5*time.Millisecond); close(done) }()
	waitFor(t, func() bool { return g.n() == 1 })
	time.Sleep(30 * time.Millisecond)
	if g.n() != 1 {
		t.Fatalf("checked again before the interval: %d calls", g.n())
	}
	mu.Lock()
	now = now.Add(DefaultInterval * time.Minute)
	mu.Unlock()
	waitFor(t, func() bool { return g.n() == 2 })
	cancel()
	<-done
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestSetConfig(t *testing.T) {
	ctx := context.Background()
	wt := &Watcher{St: newStore()}
	c := wt.Config(ctx)
	if c.Enabled || c.Interval != DefaultInterval || len(c.Branches) != 0 {
		t.Fatalf("defaults = %+v", c)
	}
	for _, n := range []int{0, MinInterval - 1, MaxInterval + 1} {
		if _, err := wt.SetConfig(ctx, Patch{Interval: &n}); !errors.Is(err, ErrInput) {
			t.Fatalf("interval %d: %v", n, err)
		}
	}
	on, n := true, 30
	bad := []string{"ok/*", "no spaces"}
	if _, err := wt.SetConfig(ctx, Patch{Enabled: &on, Interval: &n, Branches: &bad}); !errors.Is(err, ErrInput) {
		t.Fatalf("bad pattern: %v", err)
	}
	if wt.Config(ctx).Enabled {
		t.Fatal("a rejected change must save nothing")
	}
	good := []string{" release/* ", "release/*", "", "hotfix-?"}
	c, err := wt.SetConfig(ctx, Patch{Enabled: &on, Interval: &n, Branches: &good})
	if err != nil {
		t.Fatal(err)
	}
	if !c.Enabled || c.Interval != 30 || strings.Join(c.Branches, ",") != "release/*,hotfix-?" {
		t.Fatalf("config = %+v", c)
	}
}

func TestParseLsRemote(t *testing.T) {
	out := "ref: refs/heads/trunk\tHEAD\n111\tHEAD\n111\trefs/heads/trunk\n222\trefs/heads/feature/x\n333\trefs/tags/v1\n"
	def, heads := ParseLsRemote(out)
	if def != "trunk" || len(heads) != 2 || heads["trunk"] != "111" || heads["feature/x"] != "222" {
		t.Fatalf("def %q heads %v", def, heads)
	}
}

func TestStripCredentials(t *testing.T) {
	// Built at run time: no credential-looking literal in the source.
	cred := "user" + ":" + strings.Repeat("x", 12)
	in := "fatal: could not read from https://" + cred + "@github.com/o/r.git"
	got := StripCredentials(in)
	if strings.Contains(got, cred) || !strings.Contains(got, "https://github.com/o/r.git") {
		t.Fatalf("got %q", got)
	}
}

type truncatingGit struct{}

func (truncatingGit) Run(_ context.Context, _ string, args []string, _ execx.Opts) (execx.Result, error) {
	if has(args, "get-url") {
		return execx.Result{Stdout: []byte("https://github.com/o/r.git\n")}, nil
	}
	return execx.Result{Stdout: []byte("ref: refs/heads/main\tHEAD\n"), Truncated: true}, nil
}

func TestTruncatedListIsAnError(t *testing.T) {
	ctx := context.Background()
	st := newStore()
	st.projects = []store.Project{{ID: "p1", Name: "demo", HostPath: "/nowhere"}}
	st.settings[settingSeen] = `{"p1":{"main":"abc"}}`
	wt := &Watcher{St: st, Git: truncatingGit{}}
	ups, err := wt.Check(ctx)
	if err != nil || len(ups) != 0 {
		t.Fatalf("check = %+v, %v", ups, err)
	}
	if p := wt.Status(ctx).Projects; len(p) != 1 || !strings.Contains(p[0].Error, "too many branches") {
		t.Fatalf("status = %+v", p)
	}
}

func TestBehindAndPrivateRemote(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	st := newStore()
	st.projects = []store.Project{{ID: "p1", Name: "demo", HostPath: w.host}}
	wt := &Watcher{St: st}
	status := func() ProjectStatus {
		t.Helper()
		if _, err := wt.Check(ctx); err != nil {
			t.Fatal(err)
		}
		return wt.Status(ctx).Projects[0]
	}
	if s := status(); s.Behind || s.Error != "" {
		t.Fatalf("same commit: %+v", s)
	}
	commit(t, w.other, "second")
	git(t, w.other, "push", "-q", "origin", "main")
	if s := status(); !s.Behind {
		t.Fatalf("new commit: %+v", s)
	}
	wt.Updated("p1")
	if s := wt.Status(ctx).Projects[0]; s.Behind {
		t.Fatalf("after an update: %+v", s)
	}
	git(t, w.host, "pull", "-q", "--ff-only")
	commit(t, w.host, "local only")
	if s := status(); s.Behind {
		t.Fatalf("a folder ahead of the remote: %+v", s)
	}

	// git cannot read the remote.
	heads := git(t, w.host, "ls-remote", "--symref", "origin", "HEAD", "refs/heads/*")
	git(t, w.host, "remote", "set-url", "origin", "https://user:secret@127.0.0.1:1/octo/private.git")
	if s := status(); s.Error == "" {
		t.Fatal("no error")
	}
	var asked string
	answer := error(nil)
	wt.ReadRemote = func(_ context.Context, _, remote string, err error) (string, error) {
		asked = remote
		if err == nil {
			t.Error("git's error is missing")
		}
		return heads, answer
	}
	if s := status(); s.Error != "" || s.DefaultBranch != "main" || !strings.Contains(asked, "octo/private") {
		t.Fatalf("read another way: %+v (asked %q)", s, asked)
	}
	answer = errors.New("connect GitHub")
	if s := status(); s.Error != "connect GitHub" {
		t.Fatalf("its error: %+v", s)
	}
}
