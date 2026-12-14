package main

import (
	"os"
	"path/filepath"
	"strconv"
)

// trustAllRepos lets the daemon's git (and git run by its children) work in
// clones owned by the container user while Brine runs as root. Without it
// git refuses them as "dubious ownership".
//
// safe.directory is only read from protected config: the system and global
// files, or the command line. The command line (and GIT_CONFIG_COUNT) does
// not reach the source side of a local clone, which git starts with those
// variables cleared, so it goes in a global config file of Brine's own
// (GIT_CONFIG_GLOBAL), which includes the user's usual one.
func trustAllRepos(dataDir string) error {
	p := filepath.Join(dataDir, "gitconfig")
	body := "# Written by Brine at every start: it runs as root and sessions own their clones.\n"
	if prev := userGitConfig(p); prev != "" {
		body += "[include]\n\tpath = " + strconv.Quote(prev) + "\n"
	}
	body += "[safe]\n\tdirectory = *\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		return err
	}
	return os.Setenv("GIT_CONFIG_GLOBAL", p)
}

// userGitConfig is the global git config git would read otherwise ("" when
// there is none). own is Brine's file: a daemon restarted by an in-place
// update inherits GIT_CONFIG_GLOBAL pointing at it, and including it from
// itself would make every git command fail.
func userGitConfig(own string) string {
	if p := os.Getenv("GIT_CONFIG_GLOBAL"); p != "" && !sameFile(p, own) {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, p := range []string{filepath.Join(home, ".gitconfig"), xdgGitConfig(home)} {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func sameFile(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

func xdgGitConfig(home string) string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "git", "config")
	}
	return filepath.Join(home, ".config", "git", "config")
}
