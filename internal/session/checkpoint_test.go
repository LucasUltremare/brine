package session

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/execx"
)

func TestParseCheckpoint(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 64)
	if c, ok := ParseCheckpoint(a + ":" + b); !ok || c.Commit != a || c.Head != b || c.String() != a+":"+b {
		t.Fatalf("good: %+v %v", c, ok)
	}
	for _, s := range []string{"", a, a + ":", a + ":HEAD", "--hard:" + a, a + ":" + a + "; rm -rf /", strings.ToUpper(a) + ":" + a} {
		if _, ok := ParseCheckpoint(s); ok {
			t.Errorf("accepted %q", s)
		}
	}
}

// The scripts run for real, on a git repository standing in for the
// container's /workspace.
func TestCheckpointRestore(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 8)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", ws, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(ws, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(ws, name))
		if err != nil {
			return "<none>"
		}
		return string(b)
	}
	git("init", "-q", "-b", "main")
	write(".gitignore", "node_modules\n")
	write("a.txt", "one\n")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	// The state before the answer: a change, a staged file, an untracked one.
	write("a.txt", "two\n")
	write("staged.txt", "s\n")
	git("add", "staged.txt")
	write("notes.txt", "mine\n")
	head := git("rev-parse", "HEAD")

	var ran []string
	fb.run = func(argv []string) *execx.Result {
		if len(argv) < 5 || argv[0] != "sh" || argv[4] != "/workspace" {
			return nil
		}
		ran = append(ran, argv[3])
		args := append([]string{"-c", argv[2], argv[3], ws}, argv[5:]...)
		c := exec.Command("sh", args...)
		var out, errb strings.Builder
		c.Stdout, c.Stderr = &out, &errb
		r := &execx.Result{}
		if err := c.Run(); err != nil {
			r.Code = 1
		}
		r.Stdout, r.Stderr = []byte(out.String()), []byte(errb.String())
		return r
	}
	ck, err := m.TakeCheckpoint(ctx, x.Name)
	if err != nil {
		t.Fatal(err)
	}
	if ck.Head != head {
		t.Fatalf("head %s, want %s", ck.Head, head)
	}
	if got := git("diff", "--cached", "--name-only"); got != "staged.txt" {
		t.Fatalf("the checkpoint changed the staging: %q", got)
	}

	// What the answer led to: edits, a new file, a deleted one, a commit,
	// and an install (ignored).
	write("a.txt", "three\n")
	write("new.txt", "new\n")
	os.Remove(filepath.Join(ws, "notes.txt"))
	os.MkdirAll(filepath.Join(ws, "node_modules"), 0o755)
	write("node_modules/dep.js", "x")
	git("add", "-A")
	git("commit", "-q", "-m", "after")

	if err := m.RestoreCheckpoint(ctx, x.Name, ck); err != nil {
		t.Fatal(err)
	}
	if got := git("rev-parse", "HEAD"); got != head {
		t.Fatalf("HEAD %s, want %s", got, head)
	}
	for name, want := range map[string]string{"a.txt": "two\n", "staged.txt": "s\n", "notes.txt": "mine\n", "new.txt": "<none>", "node_modules/dep.js": "x"} {
		if got := read(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if strings.Join(ran, ",") != "brine-checkpoint,brine-restore" {
		t.Fatalf("ran %v", ran)
	}

	// A bad checkpoint never reaches the container.
	if err := m.RestoreCheckpoint(ctx, x.Name, Checkpoint{Commit: "HEAD~1", Head: head}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad checkpoint: %v", err)
	}
	// Odd output from the container is refused.
	fb.run = func(argv []string) *execx.Result {
		return &execx.Result{Stdout: []byte("--hard $(reboot)\n")}
	}
	if _, err := m.TakeCheckpoint(ctx, x.Name); err == nil {
		t.Fatal("odd output accepted")
	}
}
