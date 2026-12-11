package session

import (
	"context"
	"errors"
	"testing"

	"github.com/LucasUltremare/brine/internal/store"
)

func TestRenameAndRemoveProject(t *testing.T) {
	ctx := context.Background()
	m, _, _ := setup(t, 8)
	if _, err := m.AddProject(ctx, gitRepo(t), "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RenameProject(ctx, "api", "Bad Name"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad name: %v", err)
	}
	if _, err := m.RenameProject(ctx, "api", "web"); !errors.Is(err, ErrConflict) {
		t.Fatalf("taken name: %v", err)
	}
	if _, err := m.RenameProject(ctx, "api", AgentProject); !errors.Is(err, ErrConflict) {
		t.Fatalf("agent name: %v", err)
	}
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.RenameProject(ctx, "api", "backend")
	if err != nil || p.Name != "backend" {
		t.Fatalf("rename: %+v %v", p, err)
	}
	vs, _ := m.List(ctx, false)
	if vs[0].Project != "backend" || vs[0].Name != x.Name {
		t.Fatalf("session after rename: %+v", vs[0])
	}

	// A project with a session, live or in the trash, stays.
	if err := m.RemoveProject(ctx, "backend"); !errors.Is(err, ErrConflict) {
		t.Fatalf("remove with a live session: %v", err)
	}
	if err := m.Delete(ctx, x.ID, DeleteTrash); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveProject(ctx, "backend"); !errors.Is(err, ErrConflict) {
		t.Fatalf("remove with a session in the trash: %v", err)
	}
	if err := m.Delete(ctx, x.ID, "purge"); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveProject(ctx, "backend"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := m.Store().Project(ctx, "backend"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("still there: %v", err)
	}
	if err := m.RemoveProject(ctx, "backend"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
}
