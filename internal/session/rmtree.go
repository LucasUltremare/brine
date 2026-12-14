package session

import (
	"io/fs"
	"os"
	"path/filepath"
)

// removeTree deletes dir like os.RemoveAll, also when the tree has
// read-only folders. Tools in a session leave those behind (Go's module
// cache, for one), and a folder without the write bit keeps its entries from
// being removed. On failure it gives the owner write access to every folder
// under dir and tries again. Symbolic links are never followed, so nothing
// outside dir changes. Call it only once the container is gone, so the tree
// cannot change underneath.
func removeTree(dir string) error {
	if err := os.RemoveAll(dir); err == nil {
		return nil
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil // WalkDir reports links as links, never as folders
		}
		if info, e := os.Lstat(p); e == nil && info.IsDir() && info.Mode().Perm()&0o700 != 0o700 {
			_ = os.Chmod(p, info.Mode().Perm()|0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}
