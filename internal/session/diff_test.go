package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/execx"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fileByPath(d Diff, p string) *DiffFile {
	for i := range d.Files {
		if d.Files[i].Path == p {
			return &d.Files[i]
		}
	}
	return nil
}

// TestDiffScriptLocally runs the real script with git against a scratch
// session clone: committed, uncommitted, untracked, renamed, deleted and
// binary files.
func TestDiffScriptLocally(t *testing.T) {
	dir := scratchRepo(t)
	write(t, dir, "keep.txt", "one\ntwo\nthree\n")
	write(t, dir, "old name.txt", strings.Repeat("same line\n", 20))
	write(t, dir, "gone.txt", "bye\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	git(t, dir, "update-ref", "refs/remotes/host/HEAD", "HEAD")
	if out, err := runLocal(t, dir, excludeScript); err != nil {
		t.Fatal(out, err)
	}

	// The session's work: a commit, then uncommitted and untracked changes.
	write(t, dir, "keep.txt", "one\n2\nthree\nfour\n")
	git(t, dir, "commit", "-q", "-am", "edit")
	git(t, dir, "mv", "old name.txt", "new name.txt")
	git(t, dir, "rm", "-q", "gone.txt")
	write(t, dir, "src/new.go", "package x\n")
	write(t, dir, "logo.bin", "\x00\x01\x02binary")
	write(t, dir, ".brine/summary.md", "never shown")

	sep := "--brine-test--"
	out, err := runLocal(t, dir, diffScript, sep)
	if err != nil {
		t.Fatal(err)
	}
	d := parseDiff(out, sep)
	if len(d.Base) < 7 || d.Total != 5 || len(d.Files) != 5 || d.Truncated {
		t.Fatalf("diff: %+v", d)
	}
	keep := fileByPath(d, "keep.txt")
	if keep == nil || keep.Status != "modified" || keep.Added != 2 || keep.Removed != 1 || len(keep.Hunks) != 1 {
		t.Fatalf("keep.txt: %+v", keep)
	}
	h := keep.Hunks[0]
	if !strings.HasPrefix(h.Header, "@@ -1,3 +1,4 @@") || !slices.Contains(h.Lines, "-two") || !slices.Contains(h.Lines, "+2") || !slices.Contains(h.Lines, " one") {
		t.Fatalf("hunk: %+v", h)
	}
	if f := fileByPath(d, "new name.txt"); f == nil || f.Status != "renamed" || f.OldPath != "old name.txt" {
		t.Fatalf("rename: %+v", f)
	}
	if f := fileByPath(d, "gone.txt"); f == nil || f.Status != "deleted" || f.Removed != 1 || len(f.Hunks) != 1 {
		t.Fatalf("deleted: %+v", f)
	}
	if f := fileByPath(d, "src/new.go"); f == nil || f.Status != "added" || f.Added != 1 || len(f.Hunks) != 1 || f.Hunks[0].Lines[0] != "+package x" {
		t.Fatalf("untracked: %+v", f)
	}
	if f := fileByPath(d, "logo.bin"); f == nil || !f.Binary || len(f.Hunks) != 0 {
		t.Fatalf("binary: %+v", f)
	}
	if fileByPath(d, ".brine/summary.md") != nil {
		t.Fatal(".brine/ in the diff")
	}
	// The real index was not touched: the untracked file is still untracked.
	st, _ := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	if !strings.Contains(string(st), "?? src/") {
		t.Fatalf("index changed: %s", st)
	}
}

func TestParseDiffLimits(t *testing.T) {
	sep := "--s--"
	// Many files: only DiffMaxFiles listed.
	var ns, names strings.Builder
	for i := range DiffMaxFiles + 5 {
		p := "f" + strings.Repeat("x", i%3) + "/" + string(rune('a'+i%26)) + strconv.Itoa(i)
		ns.WriteString("1\t0\t" + p + "\x00")
		names.WriteString("A\x00" + p + "\x00")
	}
	d := parseDiff("abc\n"+sep+ns.String()+sep+names.String()+sep, sep)
	if d.Total != DiffMaxFiles+5 || len(d.Files) != DiffMaxFiles || !d.Truncated {
		t.Fatalf("total %d files %d truncated %v", d.Total, len(d.Files), d.Truncated)
	}

	// Two big files: the first fits the byte budget, the second does not.
	big := func(name string, n int) string {
		var b strings.Builder
		b.WriteString("diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n@@ -0,0 +1," + strconv.Itoa(n) + " @@\n")
		for range n {
			b.WriteString("+" + strings.Repeat("y", 99) + "\n")
		}
		return b.String()
	}
	lines := DiffMaxBytes / 100 * 6 / 10
	p := big("a.txt", lines) + big("b.txt", lines)
	d = parseDiff("abc\n"+sep+"1\t0\ta.txt\x001\t0\tb.txt\x00"+sep+"M\x00a.txt\x00M\x00b.txt\x00"+sep+p, sep)
	a, b := fileByPath(d, "a.txt"), fileByPath(d, "b.txt")
	if a == nil || a.TooLarge || len(a.Hunks) != 1 || len(a.Hunks[0].Lines) != lines {
		t.Fatalf("a: %+v", a != nil && a.TooLarge)
	}
	if b == nil || !b.TooLarge || len(b.Hunks) != 0 {
		t.Fatalf("b: too large = %v", b != nil && b.TooLarge)
	}

	// Output cut by the script inside the last file: that file is too large.
	cut := big("c.txt", 10)
	cut = cut[:len(cut)-50] + strings.Repeat("z", diffScriptCap)
	d = parseDiff("abc\n"+sep+"10\t0\tc.txt\x00"+sep+"A\x00c.txt\x00"+sep+cut, sep)
	if c := fileByPath(d, "c.txt"); c == nil || !c.TooLarge {
		t.Fatalf("cut: %+v", c)
	}
}

func TestParseDiffOddInput(t *testing.T) {
	sep := "--s--"
	for _, in := range []string{"", "garbage", "abc\n" + sep + "x" + sep, "abc\n" + sep + "1\t2\n" + sep + "M" + sep + "diff --git"} {
		d := parseDiff(in, sep)
		if d.Files == nil || len(d.Files) != 0 {
			t.Errorf("%q: %+v", in, d)
		}
	}
	// Quoted paths, a control character in a path (shown, replaced), a binary file.
	ns := "1\t0\ttab\there.txt\x001\t0\tbad\x01.txt\x00-\t-\timg.png\x00"
	names := "M\x00tab\there.txt\x00M\x00bad\x01.txt\x00A\x00img.png\x00"
	patch := "diff --git \"a/tab\\there.txt\" \"b/tab\\there.txt\"\n--- \"a/tab\\there.txt\"\n+++ \"b/tab\\there.txt\"\n@@ -1 +1 @@\n-x\n+y\n" +
		"diff --git a/img.png b/img.png\nnew file mode 100644\nBinary files /dev/null and b/img.png differ\n"
	d := parseDiff("abc\n"+sep+ns+sep+names+sep+patch, sep)
	if len(d.Files) != 3 {
		t.Fatalf("files: %+v", d.Files)
	}
	if f := fileByPath(d, "tab\uFFFDhere.txt"); f == nil || len(f.Hunks) != 1 || f.Hunks[0].Lines[1] != "+y" {
		t.Fatalf("quoted path: %+v", d.Files)
	}
	if f := fileByPath(d, "bad\uFFFD.txt"); f == nil || f.Status != "modified" {
		t.Fatalf("control character: %+v", d.Files)
	}
	if f := fileByPath(d, "img.png"); f == nil || !f.Binary || f.Status != "added" {
		t.Fatalf("binary: %+v", f)
	}
}

func TestDiffRunsInContainer(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 8)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	fb.run = func(a []string) *execx.Result {
		if slices.Contains(a, diffScript) {
			argv = a
			sep := a[len(a)-1]
			return &execx.Result{Stdout: []byte("abc\n" + sep + "1\t0\tx.txt\x00" + sep + "A\x00x.txt\x00" + sep)}
		}
		return nil
	}
	d, err := m.Diff(ctx, x.ID)
	if err != nil || len(d.Files) != 1 || d.Files[0].Path != "x.txt" || d.Files[0].Status != "added" {
		t.Fatalf("%+v, %v", d, err)
	}
	if argv[0] != "sh" || !strings.HasPrefix(argv[len(argv)-1], "--brine-") {
		t.Fatalf("argv %q", argv)
	}
}
