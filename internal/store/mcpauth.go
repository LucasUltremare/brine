package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// MCPClient is a CLI that registered itself for OAuth (RFC 7591).
type MCPClient struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	RedirectURIs []string  `json:"redirect_uris"`
	CreatedAt    time.Time `json:"created_at"`
}

// MCPGrant is a CLI on another computer that a device let in: what
// Settings → Agent lists as a connected computer.
type MCPGrant struct {
	ID         string     `json:"id"`
	ClientID   string     `json:"-"`
	Name       string     `json:"name"`
	ApprovedBy string     `json:"approved_by"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt time.Time  `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// MCP token kinds.
const (
	MCPAccess  = "access"
	MCPRefresh = "refresh"
)

// MCPToken is a stored token (only its SHA-256 is kept).
type MCPToken struct {
	GrantID   string
	Kind      string
	ExpiresAt time.Time
	UsedAt    *time.Time
}

// ErrTokenUsed is returned when a refresh token is presented a second time.
var ErrTokenUsed = errors.New("token already used")

// AddMCPClient stores a registered client.
func (s *Store) AddMCPClient(ctx context.Context, c MCPClient) error {
	u, _ := json.Marshal(nonNil(c.RedirectURIs))
	_, err := s.db.ExecContext(ctx, `INSERT INTO mcp_clients(id,name,redirect_uris,created_at) VALUES(?,?,?,?)`,
		c.ID, c.Name, string(u), c.CreatedAt.UnixMilli())
	return err
}

// MCPClient returns a registered client.
func (s *Store) MCPClient(ctx context.Context, id string) (MCPClient, error) {
	var c MCPClient
	var u string
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT id,name,redirect_uris,created_at FROM mcp_clients WHERE id=?`, id).Scan(&c.ID, &c.Name, &u, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.CreatedAt = time.UnixMilli(at)
	_ = json.Unmarshal([]byte(u), &c.RedirectURIs)
	return c, nil
}

// PruneMCPClients forgets clients registered before cutoff that no live
// connection uses, and returns how many unused clients remain.
func (s *Store) PruneMCPClients(ctx context.Context, cutoff time.Time) (int, error) {
	unused := `NOT EXISTS(SELECT 1 FROM mcp_grants g WHERE g.client_id=mcp_clients.id AND g.revoked_at IS NULL)`
	if _, err := s.db.ExecContext(ctx, `DELETE FROM mcp_clients WHERE created_at < ? AND `+unused, cutoff.UnixMilli()); err != nil {
		return 0, err
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mcp_clients WHERE `+unused).Scan(&n)
	return n, err
}

// AddMCPGrant stores a new connection with its first tokens.
func (s *Store) AddMCPGrant(ctx context.Context, g MCPGrant, tokens map[string]MCPToken) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO mcp_grants(id,client_id,name,approved_by,created_at,last_used_at) VALUES(?,?,?,?,?,?)`,
		g.ID, g.ClientID, g.Name, g.ApprovedBy, g.CreatedAt.UnixMilli(), g.CreatedAt.UnixMilli()); err != nil {
		return err
	}
	if err := addMCPTokens(ctx, tx, tokens); err != nil {
		return err
	}
	return tx.Commit()
}

func addMCPTokens(ctx context.Context, tx *sql.Tx, tokens map[string]MCPToken) error {
	for hash, t := range tokens {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mcp_tokens(token_sha256,grant_id,kind,expires_at) VALUES(?,?,?,?)`,
			[]byte(hash), t.GrantID, t.Kind, t.ExpiresAt.UnixMilli()); err != nil {
			return err
		}
	}
	return nil
}

const grantCols = `g.id,g.client_id,g.name,g.approved_by,g.created_at,g.last_used_at,g.revoked_at`

func scanGrant(sc interface{ Scan(...any) error }) (MCPGrant, error) {
	var g MCPGrant
	var c, l int64
	var rev sql.NullInt64
	err := sc.Scan(&g.ID, &g.ClientID, &g.Name, &g.ApprovedBy, &c, &l, &rev)
	g.CreatedAt, g.LastUsedAt = time.UnixMilli(c), time.UnixMilli(l)
	if rev.Valid {
		t := time.UnixMilli(rev.Int64)
		g.RevokedAt = &t
	}
	return g, err
}

// MCPTokenGrant finds the live connection a token of this kind belongs to.
// Expired tokens and revoked connections are not found.
func (s *Store) MCPTokenGrant(ctx context.Context, hash []byte, kind string, now time.Time) (MCPGrant, MCPToken, error) {
	var t MCPToken
	var exp int64
	var used sql.NullInt64
	row := s.db.QueryRowContext(ctx, `SELECT `+grantCols+`,t.kind,t.expires_at,t.used_at FROM mcp_tokens t
		JOIN mcp_grants g ON g.id=t.grant_id WHERE t.token_sha256=? AND t.kind=? AND g.revoked_at IS NULL`, hash, kind)
	var g MCPGrant
	var c, l int64
	var rev sql.NullInt64
	err := row.Scan(&g.ID, &g.ClientID, &g.Name, &g.ApprovedBy, &c, &l, &rev, &t.Kind, &exp, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return g, t, ErrNotFound
	}
	if err != nil {
		return g, t, err
	}
	g.CreatedAt, g.LastUsedAt = time.UnixMilli(c), time.UnixMilli(l)
	t.GrantID, t.ExpiresAt = g.ID, time.UnixMilli(exp)
	if used.Valid {
		u := time.UnixMilli(used.Int64)
		t.UsedAt = &u
	}
	if !now.Before(t.ExpiresAt) {
		return g, t, ErrNotFound
	}
	return g, t, nil
}

// RotateMCPRefresh marks a refresh token used and stores the tokens that
// replace it, at once. A token already used gives ErrTokenUsed (the caller
// revokes the connection: someone else holds a copy).
func (s *Store) RotateMCPRefresh(ctx context.Context, old []byte, now time.Time, tokens map[string]MCPToken) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE mcp_tokens SET used_at=? WHERE token_sha256=? AND kind=? AND used_at IS NULL`,
		now.UnixMilli(), old, MCPRefresh)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTokenUsed
	}
	if err := addMCPTokens(ctx, tx, tokens); err != nil {
		return err
	}
	// Drop what can no longer be used, keeping used refresh tokens until
	// they expire so a replay is still recognised.
	if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_tokens WHERE expires_at < ?`, now.UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// TouchMCPGrant records that a connection was just used.
func (s *Store) TouchMCPGrant(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mcp_grants SET last_used_at=? WHERE id=?`, at.UnixMilli(), id)
	return err
}

// MCPGrants lists live connections, most recently used first.
func (s *Store) MCPGrants(ctx context.Context) ([]MCPGrant, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+grantCols+` FROM mcp_grants g WHERE g.revoked_at IS NULL ORDER BY g.last_used_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPGrant{}
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// MCPGrant returns a connection, revoked or not.
func (s *Store) MCPGrant(ctx context.Context, id string) (MCPGrant, error) {
	g, err := scanGrant(s.db.QueryRowContext(ctx, `SELECT `+grantCols+` FROM mcp_grants g WHERE g.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	return g, err
}

// RevokeMCPGrant cuts a connection off for good and deletes its tokens.
func (s *Store) RevokeMCPGrant(ctx context.Context, id string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := affected(tx.ExecContext(ctx, `UPDATE mcp_grants SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, now.UnixMilli(), id)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_tokens WHERE grant_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
