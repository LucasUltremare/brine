package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/LucasUltremare/brine/internal/paths"
	"github.com/LucasUltremare/brine/internal/update"
)

// updateCmd: brine update [--check]. With the daemon running it asks the
// daemon (which restarts itself on the new build); otherwise it updates the
// binary right here.
func updateCmd(args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	checkOnly := fs.Bool("check", false, "only say whether there is a new version")
	fs.Parse(args)

	if daemonRunning() {
		return updateViaDaemon(*checkOnly)
	}
	exe, _ := os.Executable()
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	s := &update.Service{Version: version, Commit: commit, Src: update.SourceDir(), Exe: exe,
		Runtime: os.Getenv("BRINE_RUNTIME"), LogFile: filepath.Join(paths.DataDir(), "update.log")}
	st, err := s.Check(context.Background())
	if err != nil {
		return err
	}
	if !printCheck(st) || *checkOnly {
		return nil
	}
	if err := s.Apply(context.Background()); err != nil {
		return err
	}
	printed := 0
	for {
		st := s.State()
		printed = printLog(st, printed)
		if !st.Running {
			if st.Error != "" {
				return errors.New(st.Error)
			}
			fmt.Println("\nUpdated. Start Brine with: brine")
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func updateViaDaemon(checkOnly bool) error {
	c := newClient()
	var st update.State
	if err := c.do("POST", "/api/v1/update/check", map[string]any{}, &st); err != nil {
		return err
	}
	if !st.Supported {
		return errors.New(st.Why)
	}
	if st.CheckErr != "" {
		return errors.New("could not check: " + st.CheckErr)
	}
	if !printCheck(st) || checkOnly {
		return nil
	}
	if err := c.do("POST", "/api/v1/update", map[string]any{}, &st); err != nil {
		return err
	}
	printed := 0
	for {
		if err := c.do("GET", "/api/v1/update", nil, &st); err != nil {
			break // the daemon is restarting
		}
		printed = printLog(st, printed)
		if !st.Running {
			if st.Error != "" {
				return errors.New(st.Error)
			}
			if !st.Restart {
				return nil
			}
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Println("\nRestarting Brine on the new version…")
	deadline := time.Now().Add(90 * time.Second)
	time.Sleep(time.Second)
	for time.Now().Before(deadline) {
		var now update.State
		if err := c.do("GET", "/api/v1/update", nil, &now); err == nil && now.Updated != "" {
			fmt.Printf("Brine is running %s. Sessions kept running.\n", short(now.Current))
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("Brine did not come back after the update; see the log in " + paths.DataDir() + " (brined.log) or start it with: brine")
}

// printCheck says what a check found; true when there is something to install.
func printCheck(st update.State) bool {
	if st.Mode == "release" {
		if !st.Available {
			fmt.Printf("Brine is up to date (%s, the latest release).\n", st.Version)
			return false
		}
		fmt.Printf("New release: %s → %s\n", st.Version, st.Latest)
		for _, n := range st.Notes {
			fmt.Println("  • " + n)
		}
		return true
	}
	if !st.Available {
		fmt.Printf("Brine is up to date (%s %s on %s).\n", st.Version, short(st.Current), orMain(st.Branch))
		return false
	}
	fmt.Printf("New version on %s: %s → %s\n", orMain(st.Branch), short(st.Current), short(st.Latest))
	for _, n := range st.Notes {
		fmt.Println("  • " + n)
	}
	return true
}

func printLog(st update.State, printed int) int {
	n := st.Lines - printed
	if n > len(st.Log) {
		n = len(st.Log)
	}
	for _, l := range st.Log[len(st.Log)-max(n, 0):] {
		fmt.Println(l)
	}
	return st.Lines
}

func orMain(b string) string {
	if b == "" || b == "HEAD" {
		return "main"
	}
	return b
}

func short(c string) string {
	if len(c) > 7 {
		return c[:7]
	}
	return c
}
