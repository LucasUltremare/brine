package session

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/store"
)

func TestTrashRestoreAndEmpty(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 2)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(x.ClonePath+"/wip.txt", []byte("uncommitted"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, x.Name, DeleteTrash); err != nil {
		t.Fatal(err)
	}
	if len(fb.state) != 0 {
		t.Fatalf("trash left the container: %v", fb.state)
	}
	if views, _ := m.List(ctx, false); len(views) != 0 {
		t.Fatalf("trashed session still listed: %+v", views)
	}
	trash, _ := m.Trash(ctx)
	if len(trash) != 1 || trash[0].Name != x.Name || trash[0].Project != "api" {
		t.Fatalf("trash: %+v", trash)
	}
	// Generated names skip the trash, so nothing clashes on restore.
	y, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil || y.Name == x.Name {
		t.Fatalf("new session %q reused the trashed name (%v)", y.Name, err)
	}
	if _, err := m.Do(ctx, x.Name, Stop); !errors.Is(err, ErrConflict) {
		t.Fatalf("stop on a trashed session: %v", err)
	}
	if err := m.Delete(ctx, x.Name, DeleteTrash); !errors.Is(err, ErrConflict) {
		t.Fatalf("trashed twice: %v", err)
	}

	// Restore respects the cap: two slots, one taken by y, so x fits.
	z, err := m.Restore(ctx, x.Name)
	if err != nil || z.Status != store.StatusRunning {
		t.Fatalf("restore: %+v %v", z, err)
	}
	if b, err := os.ReadFile(x.ClonePath + "/wip.txt"); err != nil || string(b) != "uncommitted" {
		t.Fatal("restore lost uncommitted work")
	}
	if fb.state[x.ContainerName].State != "running" {
		t.Fatalf("no container after restore: %v", fb.state)
	}
	if _, err := m.Restore(ctx, x.Name); !errors.Is(err, ErrConflict) {
		t.Fatalf("restore of a live session: %v", err)
	}

	// The cap also blocks a restore when full.
	_ = m.Delete(ctx, x.Name, DeleteTrash)
	if _, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Restore(ctx, x.Name); !errors.Is(err, ErrLimit) {
		t.Fatalf("restore over the cap: %v", err)
	}
	if tr, _ := m.Trash(ctx); len(tr) != 1 {
		t.Fatalf("failed restore left the trash: %+v", tr)
	}

	// Emptying with a cutoff keeps recent items; a zero cutoff takes all.
	if gone, _ := m.EmptyTrash(ctx, time.Now().Add(-time.Hour)); len(gone) != 0 {
		t.Fatalf("emptied recent items: %v", gone)
	}
	gone, err := m.EmptyTrash(ctx, time.Time{})
	if err != nil || len(gone) != 1 {
		t.Fatalf("empty: %v %v", gone, err)
	}
	if _, err := os.Stat(x.ClonePath); !os.IsNotExist(err) {
		t.Fatal("emptied trash kept the workspace")
	}
}

func TestReconcileSkipsTrash(t *testing.T) {
	ctx := context.Background()
	m, _, _ := setup(t, 4)
	x, _, _ := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	_ = m.Delete(ctx, x.Name, DeleteTrash)
	rep, err := m.Reconcile(ctx)
	if err != nil || len(rep.MarkedMissing) != 0 {
		t.Fatalf("reconcile touched the trash: %+v %v", rep, err)
	}
	if tr, _ := m.Trash(ctx); len(tr) != 1 {
		t.Fatal("trashed session lost after reconcile")
	}
}

func TestFoldersAndMoves(t *testing.T) {
	ctx := context.Background()
	m, _, _ := setup(t, 4)
	rec := &recorder{}
	m.SetEvents(rec)
	work, err := m.AddFolder(ctx, "  Work ", "")
	if err != nil || work.Name != "Work" {
		t.Fatalf("%+v %v", work, err)
	}
	sub, err := m.AddFolder(ctx, "Clients", work.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddFolder(ctx, "Deep", sub.ID); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("nested twice: %v", err)
	}
	if _, err := m.AddFolder(ctx, "", ""); !errors.Is(err, ErrBadRequest) {
		t.Fatal("empty name accepted")
	}
	if _, err := m.AddFolder(ctx, "x", "f-nope"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("unknown parent: %v", err)
	}
	if _, err := m.MoveProject(ctx, "api", sub.ID); err != nil {
		t.Fatal(err)
	}
	x, _, _ := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if _, err := m.MoveSession(ctx, x.Name, "f-nope"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("move to unknown folder: %v", err)
	}
	if got, err := m.MoveSession(ctx, x.Name, work.ID); err != nil || got.FolderID != work.ID {
		t.Fatalf("%+v %v", got, err)
	}
	if err := m.DeleteFolder(ctx, work.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Get(ctx, x.Name)
	if got.FolderID != "" {
		t.Fatal("session still filed in a deleted folder")
	}
	if len(rec.types(EventFoldersChanged)) < 3 {
		t.Fatalf("folder events: %v", rec.all())
	}
}

func TestDiskUsage(t *testing.T) {
	ctx := context.Background()
	m, _, _ := setup(t, 4)
	x, _, _ := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err := os.WriteFile(x.ClonePath+"/big.bin", make([]byte, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	u, err := m.DiskUsage(ctx)
	if err != nil || u.Sessions[x.ID] < 1<<20 || u.Total < u.Live || u.Trash != 0 {
		t.Fatalf("%+v %v", u, err)
	}
	_ = m.Delete(ctx, x.Name, DeleteTrash)
	m.InvalidateUsage()
	u, _ = m.DiskUsage(ctx)
	if u.Trash < 1<<20 || u.Live != 0 {
		t.Fatalf("after trash: %+v", u)
	}
}

func (r *recorder) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.evs...)
}

func (r *recorder) types(typ string) []string {
	var out []string
	for _, e := range r.all() {
		if e == typ || len(e) > len(typ) && e[:len(typ)+1] == typ+":" {
			out = append(out, e)
		}
	}
	return out
}

// A session in the trash does not hold its name: a new session can take it,
// the name then means the live one, and the old one cannot come back while
// the name is taken.
func TestTrashFreesName(t *testing.T) {
	ctx := context.Background()
	m, _, _ := setup(t, 3)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell", Name: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, "work", DeleteTrash); err != nil {
		t.Fatal(err)
	}
	y, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell", Name: "work"})
	if err != nil {
		t.Fatalf("name held by the trash: %v", err)
	}
	if got, err := m.Get(ctx, "work"); err != nil || got.ID != y.ID {
		t.Fatalf("the name resolves to %+v (%v), want the live session", got, err)
	}
	if got, err := m.Get(ctx, x.ID); err != nil || got.ID != x.ID {
		t.Fatalf("by id: %+v %v", got, err)
	}
	if _, err := m.Restore(ctx, x.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("restore over a taken name: %v", err)
	}
	if tr, _ := m.Trash(ctx); len(tr) != 1 || tr[0].ID != x.ID {
		t.Fatalf("refused restore left the trash: %+v", tr)
	}
	if _, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell", Name: "work"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("two live sessions with one name: %v", err)
	}
	if err := m.Delete(ctx, "work", DeletePurge); err != nil {
		t.Fatal(err)
	}
	if z, err := m.Restore(ctx, x.ID); err != nil || z.Name != "work" {
		t.Fatalf("restore once the name is free: %+v %v", z, err)
	}
}
