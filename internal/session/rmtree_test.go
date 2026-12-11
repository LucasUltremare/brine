package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveTreeReadOnlyFolders(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	base := t.TempDir()
	dir := filepath.Join(base, "s")
	mod := filepath.Join(dir, "home", "go", "pkg", "mod", "x@v1")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mod, "LICENSE"), []byte("x"), 0o444); err != nil {
		t.Fatal(err)
	}
	// A folder outside the tree, read-only, reached through a link inside it.
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(outside, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(outside, 0o755) })
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{mod, filepath.Dir(mod)} {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(dir); err == nil {
		t.Fatal("expected plain RemoveAll to fail on read-only folders")
	}

	if err := removeTree(dir); err != nil {
		t.Fatalf("removeTree: %v", err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("tree still there: %v", err)
	}
	info, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o555 {
		t.Fatalf("followed the link: outside is now %v", info.Mode().Perm())
	}
}
