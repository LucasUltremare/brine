//go:build linux

package env

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func owner(t *testing.T, p string) (uint32, uint32) {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	return st.Uid, st.Gid
}

// Needs root: run in a container as root (go test -run ChownTree).
func TestChownTree(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "home", ".config"), 0o700))
	must(os.WriteFile(filepath.Join(dir, "home", ".bash_profile"), []byte("x"), 0o600))
	must(os.Symlink(outside, filepath.Join(dir, "home", "escape")))
	must(os.Symlink(filepath.Dir(outside), filepath.Join(dir, "dirlink")))

	must(ChownTree(dir))
	for _, p := range []string{".", "home", "home/.config", "home/.bash_profile", "home/escape", "dirlink"} {
		if u, g := owner(t, filepath.Join(dir, p)); u != ContainerUID || g != ContainerUID {
			t.Errorf("%s owned by %d:%d", p, u, g)
		}
	}
	if u, _ := owner(t, outside); u != 0 {
		t.Fatal("a symlink led the chown outside the tree")
	}
	if u, _ := owner(t, filepath.Dir(outside)); u != 0 {
		t.Fatal("a directory symlink was followed")
	}
	// Already owned: nothing to do, no error.
	must(ChownTree(dir))
}

func TestChownMountsSkipsReadOnly(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	rw, ro := t.TempDir(), t.TempDir()
	s := Spec{Mounts: []Mount{{Source: rw, Target: "/workspace"}, {Source: ro, Target: HomeDir + "/.claude/skills", ReadOnly: true}}}
	if err := chownMounts(s, false); err != nil {
		t.Fatal(err)
	}
	if u, _ := owner(t, rw); u != ContainerUID {
		t.Fatal("writable mount not handed over")
	}
	if u, _ := owner(t, ro); u != 0 {
		t.Fatal("read-only mount changed")
	}
	if err := chownMounts(Spec{Mounts: []Mount{{Source: t.TempDir(), Target: "/workspace"}}}, true); err != nil {
		t.Fatal(err)
	}
}
