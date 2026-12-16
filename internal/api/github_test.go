package api

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/LucasUltremare/brine/internal/accounts"
	"github.com/LucasUltremare/brine/internal/gitx"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

func TestChooseGitHubAccount(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.AddProject(ctx, store.Project{ID: "p-1", Name: "demo", HostPath: dir}); err != nil {
		t.Fatal(err)
	}
	accts := accounts.New(accounts.Config{Store: st, DataDir: dir, Image: "img", Instance: "i-test"})
	const work = "github-0a1b2c3d"
	for _, id := range []string{accounts.GitHubID, work} {
		if err := os.MkdirAll(accts.Dir(id), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(accts.Dir(id), "hosts.yml"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := session.New(st, &okBackend{names: map[string]string{}}, gitx.New(), session.Config{DataDir: dir, Image: "img", MaxActive: 1})
	ts := httptest.NewServer((&Server{M: m, Accounts: accts}).Handler())
	defer ts.Close()

	if code, b := call(t, ts, "PUT", "/api/v1/projects/demo/github", `{"account":"`+work+`"}`); code != 204 {
		t.Fatalf("choose: %d %v", code, b)
	}
	if d, err := accts.GitHubDir(ctx, "p-1", ""); err != nil || d != accts.Dir(work) {
		t.Fatalf("the project uses %q %v", d, err)
	}
	if code, _ := call(t, ts, "PUT", "/api/v1/projects/demo/github", `{"account":"github-ffffffff"}`); code != 404 {
		t.Fatalf("not connected: %d", code)
	}
	if code, _ := call(t, ts, "PUT", "/api/v1/projects/nope/github", `{"account":""}`); code != 404 {
		t.Fatalf("no such project: %d", code)
	}
	if code, _ := call(t, ts, "PUT", "/api/v1/github/default", `{"account":"`+work+`"}`); code != 204 {
		t.Fatalf("default: %d", code)
	}
	if d, _ := accts.GitHubDir(ctx, "", ""); d != accts.Dir(work) {
		t.Fatalf("default account: %q", d)
	}
	// A removed project takes its choice with it.
	if code, b := call(t, ts, "DELETE", "/api/v1/projects/p-1", ""); code != 204 {
		t.Fatalf("remove: %d %v", code, b)
	}
	if v, _, _ := st.Setting(ctx, "github.project.p-1"); v != "" {
		t.Fatalf("choice kept: %q", v)
	}
}
