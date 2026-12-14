package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/execx"
)

// runLocal runs an in-container script with sh against dir instead of
// /workspace (the scripts only use git and POSIX tools).
func runLocal(t *testing.T, dir, script string, args ...string) (string, error) {
	t.Helper()
	script = strings.ReplaceAll(script, "/workspace", dir)
	cmd := exec.Command("sh", append([]string{"-c", script, "sh"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.Output()
	return string(out), err
}

// scratchRepo is a repository with one commit, and host/HEAD pointing at it
// (as in a session clone).
func scratchRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, c := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "start"},
		{"update-ref", "refs/remotes/host/HEAD", "HEAD"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, c...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", c, err, out)
		}
	}
	return dir
}

func TestTaskSessionKeepsCreator(t *testing.T) {
	m, _, _ := setup(t, 8)
	x, _, err := m.Create(context.Background(), CreateRequest{Project: "api", CLI: "shell", CreatedBy: CreatedByTask})
	if err != nil || x.CreatedBy != CreatedByTask {
		t.Fatalf("%+v, %v", x, err)
	}
	y, _, _ := m.Create(context.Background(), CreateRequest{Project: "api", CLI: "shell", CreatedBy: "anything"})
	if y.CreatedBy != "user" {
		t.Fatalf("created_by = %q", y.CreatedBy)
	}
}

func TestTaskSummary(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 8)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	fb.run = func(argv []string) *execx.Result {
		if slices.Contains(argv, summaryScript) {
			return &execx.Result{Stdout: []byte("Did it.\x1b[2J\r\n- tests\n" + strings.Repeat("x", 9000))}
		}
		return nil
	}
	s, err := m.TaskSummary(ctx, x.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s, "Did it.[2J\n- tests") || len(s) > TaskSummaryMax+len("…") {
		t.Fatalf("summary %.40q (%d bytes)", s, len(s))
	}
	if err := m.PrepareTask(ctx, x.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Do(ctx, x.ID, Stop); err != nil {
		t.Fatal(err)
	}
	if _, err := m.TaskSummary(ctx, x.ID); err == nil {
		t.Fatal("read from a stopped session")
	}
}

func TestTaskScriptsLocally(t *testing.T) {
	dir := scratchRepo(t)
	for range 2 { // idempotent
		if out, err := runLocal(t, dir, excludeScript); err != nil {
			t.Fatalf("exclude: %v %s", err, out)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if strings.Count(string(b), ".brine/") != 1 {
		t.Fatalf("exclude file: %q", b)
	}
	if out, _ := runLocal(t, dir, summaryScript); out != "" {
		t.Fatalf("no summary yet: %q", out)
	}
	_ = os.MkdirAll(filepath.Join(dir, ".brine"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, ".brine", "summary.md"), []byte("Done."), 0o644)
	if out, _ := runLocal(t, dir, summaryScript); out != "Done." {
		t.Fatalf("summary: %q", out)
	}
	// A link out of the clone is not followed.
	_ = os.Remove(filepath.Join(dir, ".brine", "summary.md"))
	_ = os.Symlink("/etc/hostname", filepath.Join(dir, ".brine", "summary.md"))
	if out, _ := runLocal(t, dir, summaryScript); out != "" {
		t.Fatalf("followed a link: %q", out)
	}
	if out, _ := exec.Command("git", "-C", dir, "status", "--porcelain").Output(); len(out) != 0 {
		t.Fatalf(".brine/ shows in git status: %q", out)
	}
}

func TestCommitScriptLocally(t *testing.T) {
	dir := scratchRepo(t)
	if out, err := runLocal(t, dir, excludeScript); err != nil {
		t.Fatal(out, err)
	}
	if out, err := runLocal(t, dir, commitScript, "Nothing"); err != nil || strings.TrimSpace(out) != "clean" {
		t.Fatalf("%q %v", out, err)
	}
	_ = os.WriteFile(filepath.Join(dir, "left.txt"), []byte("x\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, ".brine"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, ".brine", "summary.md"), []byte("s"), 0o644)
	if out, err := runLocal(t, dir, commitScript, "Fix the login bug"); err != nil || strings.TrimSpace(out) != "committed" {
		t.Fatalf("%q %v", out, err)
	}
	log, _ := exec.Command("git", "-C", dir, "log", "-1", "--format=%s", "--name-only").Output()
	if !strings.Contains(string(log), "Fix the login bug") || !strings.Contains(string(log), "left.txt") || strings.Contains(string(log), ".brine") {
		t.Fatalf("log: %s", log)
	}
}

func TestCommitAll(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 8)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	fb.run = func(a []string) *execx.Result {
		if slices.Contains(a, commitScript) {
			argv = a
			return &execx.Result{Stdout: []byte("committed\n")}
		}
		return nil
	}
	if ok, err := m.CommitAll(ctx, x.ID, "  Title  "); err != nil || !ok || argv[len(argv)-1] != "Title" {
		t.Fatalf("%v %v %q", ok, err, argv)
	}
	if _, err := m.CommitAll(ctx, x.ID, " "); err == nil {
		t.Fatal("empty message accepted")
	}
}
