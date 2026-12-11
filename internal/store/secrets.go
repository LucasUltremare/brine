package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SealedSecret is an encrypted value; the store never sees plaintext.
type SealedSecret struct {
	Name       string
	KeyVersion int
	Nonce      []byte
	Ciphertext []byte
	UpdatedAt  time.Time
}

// PutSecret inserts or replaces a sealed secret.
func (s *Store) PutSecret(ctx context.Context, x SealedSecret) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO secrets(name,key_version,nonce,ciphertext,updated_at) VALUES(?,?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET key_version=excluded.key_version, nonce=excluded.nonce, ciphertext=excluded.ciphertext, updated_at=excluded.updated_at`,
		x.Name, x.KeyVersion, x.Nonce, x.Ciphertext, x.UpdatedAt.UnixMilli())
	return err
}

// Secret reads a sealed secret.
func (s *Store) Secret(ctx context.Context, name string) (SealedSecret, error) {
	x := SealedSecret{Name: name}
	var ms int64
	err := s.db.QueryRowContext(ctx, `SELECT key_version,nonce,ciphertext,updated_at FROM secrets WHERE name=?`, name).
		Scan(&x.KeyVersion, &x.Nonce, &x.Ciphertext, &ms)
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	x.UpdatedAt = time.UnixMilli(ms)
	return x, err
}

// DeleteSecret removes a secret. Missing is not an error.
func (s *Store) DeleteSecret(ctx context.Context, name string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM secrets WHERE name=?`, name)
	return err
}
