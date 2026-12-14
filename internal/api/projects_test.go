package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

func TestUpdateProjectAPI(t *testing.T) {
	root := t.TempDir()
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.test"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	remote, folder := filepath.Join(root, "remote"), filepath.Join(root, "folder")
	git(root, "init", "-q", "-b", "main", remote)
	git(remote, "commit", "-q", "--allow-empty", "-m", "one")
	git(root, "clone", "-q", remote, folder)
	git(remote, "commit", "-q", "--allow-empty", "-m", "two")

	st, err := store.Open(filepath.Join(root, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.AddProject(context.Background(), store.Project{ID: "p-1", Name: "demo", HostPath: folder}); err != nil {
		t.Fatal(err)
	}
	m := session.New(st, &okBackend{names: map[string]string{}}, gitx.New(), session.Config{DataDir: root, Image: "img", MaxActive: 1})
	srv := &Server{M: m}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	if code, _ := call(t, ts, "POST", "/api/v1/projects/p-1/update", ""); code != 409 {
		t.Fatalf("without GitHub support: %d", code)
	}
	srv.GitHub = &orch.GitHubRepos{Dir: filepath.Join(root, "data", "repos")}
	if code, b := call(t, ts, "POST", "/api/v1/projects/nope/update", ""); code != 404 {
		t.Fatalf("no such project: %d %v", code, b)
	}
	if code, b := call(t, ts, "POST", "/api/v1/projects/demo/update", ""); code != 200 || b["commits"] != float64(1) || b["branch"] != "main" {
		t.Fatalf("update: %d %v", code, b)
	}
	// Commits on both sides: the answer says which, and the next request picks.
	for dir, name := range map[string]string{folder: "mine", remote: "three"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		git(dir, "add", name)
		git(dir, "commit", "-q", "-m", name)
	}
	code, b := call(t, ts, "POST", "/api/v1/projects/demo/update", "")
	if d, _ := b["diverged"].(map[string]any); code != 409 || d["own"] != float64(1) || d["remote"] != float64(1) || !strings.Contains(fmt.Sprint(d["commits"]), "mine") {
		t.Fatalf("diverged: %d %v", code, b)
	}
	if code, b := call(t, ts, "POST", "/api/v1/projects/demo/update", `{"diverged":"force"}`); code != 400 {
		t.Fatalf("unknown choice: %d %v", code, b)
	}
	if code, b := call(t, ts, "POST", "/api/v1/projects/demo/update", `{"diverged":"merge"}`); code != 200 || b["merged"] != true || b["backup"] == nil {
		t.Fatalf("merge: %d %v", code, b)
	}
	git(folder, "remote", "remove", "origin")
	code, b = call(t, ts, "POST", "/api/v1/projects/p-1/update", "")
	if msg, _ := b["error"].(string); code != 409 || !strings.Contains(msg, "origin") || strings.Contains(msg, "\n") {
		t.Fatalf("no origin: %d %v", code, b)
	}
}
