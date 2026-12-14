package vault

import (
	"context"
	"testing"
)

func TestValues(t *testing.T) {
	ctx := context.Background()
	v, _ := open(t, t.TempDir())
	if vs := v.Values(ctx); len(vs) != 0 {
		t.Fatalf("empty vault: %q", vs)
	}
	_ = v.Put(ctx, "a", []byte("first-value"))
	_ = v.Put(ctx, "b", []byte("second-value"))
	if vs := v.Values(ctx); len(vs) != 2 || vs[0] != "first-value" || vs[1] != "second-value" {
		t.Fatalf("values %q", vs)
	}
}
