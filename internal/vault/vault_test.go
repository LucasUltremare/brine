package vault

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/LucasUltremare/brine/internal/store"
)

// Tests use the key file only: they must never touch the real keychain.
func open(t *testing.T, dir string) (*Vault, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(dir, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v, err := Open(context.Background(), st, KeySource{Mode: "file", File: filepath.Join(dir, "vault.key")})
	if err != nil {
		t.Fatal(err)
	}
	return v, st
}

func TestSealOpen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	v, st := open(t, dir)
	secret := []byte("cf-tunnel-token-CANARY-1234567890")
	if err := v.Put(ctx, "cloudflare.token", secret); err != nil {
		t.Fatal(err)
	}
	got, err := v.Get(ctx, "cloudflare.token")
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("%q %v", got, err)
	}
	// The database holds no plaintext.
	db, _ := os.ReadFile(filepath.Join(dir, "brine.db"))
	wal, _ := os.ReadFile(filepath.Join(dir, "brine.db-wal"))
	if bytes.Contains(db, []byte("CANARY")) || bytes.Contains(wal, []byte("CANARY")) {
		t.Fatal("plaintext in the database")
	}
	if st, _ := os.Stat(filepath.Join(dir, "vault.key")); st.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %o", st.Mode().Perm())
	}
	// A ciphertext moved to another name does not open (AAD binds the name).
	x, _ := st.Secret(ctx, "cloudflare.token")
	x.Name = "other"
	_ = st.PutSecret(ctx, x)
	if _, err := v.Get(ctx, "other"); err == nil {
		t.Fatal("ciphertext opened under another name")
	}
	// The same key file reopens the same secrets.
	v2, err := Open(ctx, st, KeySource{Mode: "file", File: filepath.Join(dir, "vault.key")})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := v2.Get(ctx, "cloudflare.token"); !bytes.Equal(got, secret) {
		t.Fatal("reopen failed")
	}
	if err := v.Delete(ctx, "cloudflare.token"); err != nil || v.Has(ctx, "cloudflare.token") {
		t.Fatal("delete failed")
	}
}
