package session

import (
	"context"
	"slices"
	"testing"
)

func TestFullAccessSetting(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 8)
	if !m.FullAccess(ctx) {
		t.Fatal("full access is the default")
	}
	if err := m.Store().SetSetting(ctx, SettingFullAccess, "false"); err != nil {
		t.Fatal(err)
	}
	if m.FullAccess(ctx) {
		t.Fatal("setting ignored")
	}
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range fb.execs {
		if c[0] == x.ContainerName && slices.Contains(c, "start") && slices.Contains(c, "--full") {
			t.Fatalf("launched with full access while off: %v", c)
		}
	}
}
