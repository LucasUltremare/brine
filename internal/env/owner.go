package env

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"syscall"
)

// ContainerUID is the uid (and gid) sessions run as: ContainerUser.
const ContainerUID = 1000

// NeedsChown reports whether Brine must hand the folders it mounts to the
// container user itself. A rootful runtime on Linux uses host uids as they
// are, so a folder Brine (as root) made is root's, and uid 1000 inside cannot
// write it. Rootless Podman maps the user to 1000 (keep-id); on macOS and
// Docker Desktop a VM translates ownership. Only root can chown; another user
// with a rootful runtime is reported by `brine doctor`.
func NeedsChown(rootless bool) bool {
	return runtime.GOOS == "linux" && !rootless && os.Geteuid() == 0
}

// ChownTree makes everything under dir owned by the container user, skipping
// what already is. It goes through os.Root, so a symlink a container leaves
// in the tree (even swapped in mid-walk) never leads outside dir, and links
// themselves are changed, not followed.
func ChownTree(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var errs []error
	_ = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, err)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			errs = append(errs, err)
			return nil
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid == ContainerUID && st.Gid == ContainerUID {
			return nil
		}
		if err := root.Lchown(p, ContainerUID, ContainerUID); err != nil {
			errs = append(errs, err)
		}
		return nil
	})
	return errors.Join(errs...)
}

// chownMounts prepares s's writable bind mounts for the container user when
// NeedsChown. Read-only mounts (the user's own CLI setup) are left alone.
func chownMounts(s Spec, rootless bool) error {
	if !NeedsChown(rootless) {
		return nil
	}
	var errs []error
	for _, m := range s.Mounts {
		if m.ReadOnly {
			continue
		}
		if err := ChownTree(m.Source); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
