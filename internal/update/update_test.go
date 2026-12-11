package update

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A fake installer: writes PREFIX/bin/brine (a script that prints a version)
// and logs a step, like scripts/install.sh.
const fakeInstall = `#!/bin/sh
set -eu
prefix=""; runtime=""
while [ $# -gt 0 ]; do
  case "$1" in
    --prefix) prefix="$2"; shift 2 ;;
    --runtime) runtime="$2"; shift 2 ;;
    *) shift ;;
  esac
done
printf '\n==> Building\n'
printf '\033[32m✓ built\033[39m\n'
echo "runtime=$runtime"
mkdir -p "$prefix/bin"
printf '#!/bin/sh\necho brine NEW\n' > "$prefix/bin/.brine.new"
chmod 755 "$prefix/bin/.brine.new"
mv -f "$prefix/bin/.brine.new" "$prefix/bin/brine"
`

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, file, content, msg string) string {
	t.Helper()
	p := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "git", "add", "-A")
	run(t, dir, "git", "commit", "-q", "-m", msg)
	return run(t, dir, "git", "rev-parse", "HEAD")
}

// setup: an upstream repo, a clone as the install's source, and a prefix
// whose bin/brine is "this" binary.
func setup(t *testing.T) (up, src, exe, first string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	root := t.TempDir()
	up = filepath.Join(root, "up")
	run(t, root, "git", "init", "-q", "-b", "main", up)
	first = commit(t, up, "scripts/install.sh", fakeInstall, "First")
	src = filepath.Join(root, "src")
	run(t, root, "git", "clone", "-q", "--depth", "1", "file://"+up, src)
	exe = filepath.Join(root, "prefix", "bin", "brine")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho brine OLD\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return up, src, exe, first
}

func TestCheckAndApply(t *testing.T) {
	up, src, exe, first := setup(t)
	var restarted atomic.Bool
	var events atomic.Int32
	s := &Service{Version: "0.1.0", Src: src, Exe: exe, Runtime: "docker",
		Publish: func(string, any) { events.Add(1) },
		Restart: func() { restarted.Store(true) }}

	st, err := s.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.Supported || st.Available || st.Current != first || st.Branch != "main" {
		t.Fatalf("fresh install: %+v", st)
	}

	commit(t, up, "README.md", "one", "Add a readme")
	latest := commit(t, up, "README.md", "two", "Say more in the readme")
	st, err = s.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.Available || st.Latest != latest {
		t.Fatalf("after a push: %+v", st)
	}
	if strings.Join(st.Notes, "|") != "Say more in the readme|Add a readme" {
		t.Fatalf("notes: %q", st.Notes)
	}

	if err := s.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(context.Background()); err != ErrBusy && err != nil {
		t.Fatalf("second apply: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.Wait(ctx); err != nil {
		t.Fatalf("apply: %v\n%s", err, strings.Join(s.State().Log, "\n"))
	}
	deadline := time.Now().Add(5 * time.Second)
	for !restarted.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !restarted.Load() {
		t.Fatal("Restart was not called")
	}
	if got := run(t, src, "git", "rev-parse", "HEAD"); got != latest {
		t.Fatalf("source at %s, want %s", got, latest)
	}
	if out := run(t, filepath.Dir(exe), exe); out != "brine NEW" {
		t.Fatalf("binary says %q", out)
	}
	st = s.State()
	if st.Available || st.Error != "" || !st.Restart || !strings.Contains(strings.Join(st.Log, "\n"), "runtime=docker") {
		t.Fatalf("after apply: %+v", st)
	}
	if !strings.Contains(strings.Join(st.Log, "\n"), "\n✓ built\n") {
		t.Fatalf("colours were not stripped: %q", st.Log)
	}
	if events.Load() == 0 {
		t.Fatal("no events published")
	}
	if os.Getenv("BRINE_UPDATED_FROM") != first {
		t.Fatalf("BRINE_UPDATED_FROM = %q", os.Getenv("BRINE_UPDATED_FROM"))
	}
	_ = os.Unsetenv("BRINE_UPDATED_FROM")
}

func TestApplyRefusesLocalChanges(t *testing.T) {
	up, src, exe, _ := setup(t)
	commit(t, up, "README.md", "x", "Upstream change")
	// An edit to a tracked file in the install's source.
	if err := os.WriteFile(filepath.Join(src, "scripts/install.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Service{Version: "0.1.0", Src: src, Exe: exe}
	if err := s.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	err := s.Wait(context.Background())
	if err == nil || !strings.Contains(err.Error(), "local changes") {
		t.Fatalf("want a local-changes error, got %v", err)
	}
	if out := run(t, filepath.Dir(exe), exe); out != "brine OLD" {
		t.Fatalf("binary was replaced: %q", out)
	}
}

func TestUnsupported(t *testing.T) {
	_, src, exe, _ := setup(t)
	for name, s := range map[string]*Service{
		"no source":     {Src: t.TempDir(), Exe: exe},
		"not in a bin/": {Src: src, Exe: filepath.Join(t.TempDir(), "brine")},
	} {
		st := s.State()
		if st.Supported || st.Why == "" {
			t.Errorf("%s: %+v", name, st)
		}
		if _, err := s.Check(context.Background()); err == nil {
			t.Errorf("%s: Check succeeded", name)
		}
		if err := s.Apply(context.Background()); err == nil {
			t.Errorf("%s: Apply succeeded", name)
		}
	}
}
