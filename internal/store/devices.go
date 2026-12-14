package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Device is a paired browser or app. Only the SHA-256 of its token is stored.
type Device struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	// Role is "full" or "view" (can watch sessions, cannot type or change anything).
	Role string `json:"role"`
}

// Device roles.
const (
	RoleFull = "full"
	RoleView = "view"
)

// AddDevice stores a new device.
func (s *Store) AddDevice(ctx context.Context, d Device, tokenHash []byte) error {
	if d.Role == "" {
		d.Role = RoleFull
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO devices(id,name,token_sha256,created_at,last_seen_at,role) VALUES(?,?,?,?,?,?)`,
		d.ID, d.Name, tokenHash, d.CreatedAt.UnixMilli(), d.CreatedAt.UnixMilli(), d.Role)
	return err
}

const deviceCols = `id,name,created_at,last_seen_at,revoked_at,role`

func scanDevice(sc interface{ Scan(...any) error }) (Device, error) {
	var d Device
	var c, l int64
	var rev sql.NullInt64
	err := sc.Scan(&d.ID, &d.Name, &c, &l, &rev, &d.Role)
	d.CreatedAt, d.LastSeenAt = time.UnixMilli(c), time.UnixMilli(l)
	if rev.Valid {
		t := time.UnixMilli(rev.Int64)
		d.RevokedAt = &t
	}
	return d, err
}

// DeviceByToken finds an active (not revoked) device by its token hash.
func (s *Store) DeviceByToken(ctx context.Context, tokenHash []byte) (Device, error) {
	d, err := scanDevice(s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE token_sha256=? AND revoked_at IS NULL`, tokenHash))
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// Devices lists active devices, most recently seen first.
func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE revoked_at IS NULL ORDER BY last_seen_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TouchDevice records that a device was just used.
func (s *Store) TouchDevice(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET last_seen_at=? WHERE id=?`, at.UnixMilli(), id)
	return err
}

// RevokeDevice disables a device for good.
func (s *Store) RevokeDevice(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE devices SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, time.Now().UnixMilli(), id))
}

// ErrLastFull is returned when a change would leave no device with full access.
var ErrLastFull = errors.New("this is the last device with full access")

// DeviceRole returns an active device's role.
func (s *Store) DeviceRole(ctx context.Context, id string) (string, error) {
	var role string
	err := s.db.QueryRowContext(ctx, `SELECT role FROM devices WHERE id=? AND revoked_at IS NULL`, id).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return role, err
}

// SetDeviceRole changes an active device's role and returns the previous one.
// With keepFull, demoting the device is refused (ErrLastFull) when no other
// active device has full access. The check and the update are one statement,
// so two devices cannot demote each other at the same time.
func (s *Store) SetDeviceRole(ctx context.Context, id, role string, keepFull bool) (prev string, err error) {
	if role != RoleFull && role != RoleView {
		return "", errors.New("unknown role")
	}
	prev, err = s.DeviceRole(ctx, id)
	if err != nil {
		return "", err
	}
	guard := 0
	if keepFull && role == RoleView {
		guard = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE devices SET role=? WHERE id=? AND revoked_at IS NULL
		AND (?=0 OR EXISTS(SELECT 1 FROM devices WHERE id<>? AND revoked_at IS NULL AND role=?))`,
		role, id, guard, id, RoleFull)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.DeviceRole(ctx, id); err != nil {
			return "", err // revoked meanwhile
		}
		return "", ErrLastFull
	}
	return prev, nil
}

// AddPairingCode stores a code's HMAC with its expiry and the role the
// device will get, and prunes old codes.
func (s *Store) AddPairingCode(ctx context.Context, codeHMAC []byte, expires time.Time, role string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM pairing_codes WHERE expires_at < ?`, time.Now().Add(-time.Hour).UnixMilli()); err != nil {
		return err
	}
	if role != RoleView {
		role = RoleFull
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO pairing_codes(code_hmac,expires_at,role) VALUES(?,?,?)`, codeHMAC, expires.UnixMilli(), role)
	return err
}

// UsePairingCode consumes a code and returns its role. It succeeds once,
// and only before expiry.
func (s *Store) UsePairingCode(ctx context.Context, codeHMAC []byte, now time.Time) (string, error) {
	if err := affected(s.db.ExecContext(ctx, `UPDATE pairing_codes SET used_at=? WHERE code_hmac=? AND used_at IS NULL AND expires_at > ?`,
		now.UnixMilli(), codeHMAC, now.UnixMilli())); err != nil {
		return "", err
	}
	var role string
	err := s.db.QueryRowContext(ctx, `SELECT role FROM pairing_codes WHERE code_hmac=?`, codeHMAC).Scan(&role)
	return role, err
}
