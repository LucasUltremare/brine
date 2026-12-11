package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWSLPath(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\me`:       "/mnt/c/Users/me",
		`d:\home\Some One`:  "/mnt/d/home/Some One",
		`C:\Users\me\..\..`: "",
		`\\server\share\me`: "",
		`%USERPROFILE%`:     "",
		`C:\Users\a,b`:      "",
		`C:/Users/me`:       "",
		``:                  "",
	} {
		if got := wslPath(in); got != want {
			t.Errorf("wslPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// The Linux home wins when it has the CLI's folder; otherwise the next home
// (the Windows one on WSL) is used.
func TestSetupFromFirstHomeWithTheFolder(t *testing.T) {
	linux, win := t.TempDir(), hostHome(t)
	if ms := setupFrom([]string{linux, win}, "claude"); len(ms) == 0 || ms[0].Source[:len(win)] != win {
		t.Fatalf("want items from the second home, got %+v", ms)
	}
	if err := os.MkdirAll(filepath.Join(linux, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if ms := setupFrom([]string{linux, win}, "claude"); len(ms) != 0 {
		t.Fatalf("an empty ~/.claude in the first home still wins, got %+v", ms)
	}
	if ms := setupFrom([]string{"", win}, "shell"); ms != nil {
		t.Fatalf("shell has no setup, got %+v", ms)
	}
}
