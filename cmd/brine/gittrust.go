package main

import (
	"os"
	"strconv"
)

// trustAllRepos lets the daemon's git (and git run by its children) work in
// clones owned by the container user while Brine runs as root. Without it
// git refuses them as "dubious ownership". The setting goes in through
// GIT_CONFIG_COUNT, which git treats as command-line config, the only place
// besides the system and global files it reads safe.directory from.
func trustAllRepos() {
	n, _ := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT"))
	i := strconv.Itoa(n)
	os.Setenv("GIT_CONFIG_KEY_"+i, "safe.directory")
	os.Setenv("GIT_CONFIG_VALUE_"+i, "*")
	os.Setenv("GIT_CONFIG_COUNT", strconv.Itoa(n+1))
}
