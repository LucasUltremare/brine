package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Approval statuses.
const (
	ApprovalPending  = "pending"
	ApprovalApproved = "approved"
	ApprovalDenied   = "denied"
	ApprovalExpired  = "expired"
)

// Approval is one action the orchestrator asked the user to allow.
type Approval struct {
	ID        string     `json:"id"`
	Actor     string     `json:"actor"`
	Action    string     `json:"action"`
	Target    string     `json:"target"`
	Summary   string     `json:"summary"`
	ArgsHash  string     `json:"-"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	DecidedAt *time.Time `json:"decided_at,omitempty"`
	DecidedBy string     `json:"decided_by,omitempty"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
}

func ms(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

func fromMs(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64)
	return &t
}

const approvalCols = `id,actor,action,target,summary,args_hash,status,created_at,decided_at,decided_by,used_at`

func scanApproval(sc interface{ Scan(...any) error }) (Approval, error) {
	var a Approval
	var created int64
	var decided, used sql.NullInt64
	err := sc.Scan(&a.ID, &a.Actor, &a.Action, &a.Target, &a.Summary, &a.ArgsHash, &a.Status, &created, &decided, &a.DecidedBy, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.CreatedAt, a.DecidedAt, a.UsedAt = time.UnixMilli(created), fromMs(decided), fromMs(used)
	return a, err
}

// AddApproval inserts a pending approval.
func (s *Store) AddApproval(ctx context.Context, a Approval) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO approvals(`+approvalCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Actor, a.Action, a.Target, a.Summary, a.ArgsHash, a.Status, a.CreatedAt.UnixMilli(), ms(a.DecidedAt), a.DecidedBy, ms(a.UsedAt))
	return err
}

// Approval reads one approval.
func (s *Store) Approval(ctx context.Context, id string) (Approval, error) {
	return scanApproval(s.db.QueryRowContext(ctx, `SELECT `+approvalCols+` FROM approvals WHERE id=?`, id))
}

// OpenApproval finds the newest approval for these exact arguments that is
// pending, or approved and not used yet.
func (s *Store) OpenApproval(ctx context.Context, argsHash string) (Approval, error) {
	return scanApproval(s.db.QueryRowContext(ctx, `SELECT `+approvalCols+` FROM approvals
		WHERE args_hash=? AND (status='pending' OR (status='approved' AND used_at IS NULL))
		ORDER BY created_at DESC LIMIT 1`, argsHash))
}

// LastApproval finds the newest approval for these arguments, any status.
func (s *Store) LastApproval(ctx context.Context, argsHash string) (Approval, error) {
	return scanApproval(s.db.QueryRowContext(ctx, `SELECT `+approvalCols+` FROM approvals
		WHERE args_hash=? ORDER BY created_at DESC LIMIT 1`, argsHash))
}

// Approvals lists approvals, newest first; status "" means all.
func (s *Store) Approvals(ctx context.Context, status string, limit int) ([]Approval, error) {
	q := `SELECT ` + approvalCols + ` FROM approvals`
	args := []any{}
	if status != "" {
		q += ` WHERE status=?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Approval{}
	for rows.Next() {
		a, err := scanApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DecideApproval approves or denies a pending approval.
func (s *Store) DecideApproval(ctx context.Context, id, status, by string, at time.Time) error {
	return affected(s.db.ExecContext(ctx, `UPDATE approvals SET status=?, decided_at=?, decided_by=? WHERE id=? AND status='pending'`,
		status, at.UnixMilli(), by, id))
}

// UseApproval marks an approved approval as spent (each allows one action).
func (s *Store) UseApproval(ctx context.Context, id string, at time.Time) error {
	return affected(s.db.ExecContext(ctx, `UPDATE approvals SET used_at=? WHERE id=? AND status='approved' AND used_at IS NULL`,
		at.UnixMilli(), id))
}

// ExpireApprovals expires pending approvals created before cutoff and
// returns how many.
func (s *Store) ExpireApprovals(ctx context.Context, cutoff time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `UPDATE approvals SET status='expired', decided_at=? WHERE status='pending' AND created_at<?`,
		time.Now().UnixMilli(), cutoff.UnixMilli())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// AuditEntry is one line of the audit log.
type AuditEntry struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	Actor   string    `json:"actor"`
	Action  string    `json:"action"`
	Target  string    `json:"target"`
	Detail  string    `json:"detail"`
	Outcome string    `json:"outcome"`
}

// AddAudit appends to the audit log.
func (s *Store) AddAudit(ctx context.Context, e AuditEntry) (int64, error) {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	r, err := s.db.ExecContext(ctx, `INSERT INTO audit(at,actor,action,target,detail,outcome) VALUES(?,?,?,?,?,?)`,
		e.At.UnixMilli(), e.Actor, e.Action, e.Target, e.Detail, e.Outcome)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// Audit lists the log, newest first, before id (0: from the newest).
func (s *Store) Audit(ctx context.Context, before int64, limit int) ([]AuditEntry, error) {
	if before <= 0 {
		before = 1 << 62
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,at,actor,action,target,detail,outcome FROM audit WHERE id<? ORDER BY id DESC LIMIT ?`, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var at int64
		if err := rows.Scan(&e.ID, &at, &e.Actor, &e.Action, &e.Target, &e.Detail, &e.Outcome); err != nil {
			return nil, err
		}
		e.At = time.UnixMilli(at)
		out = append(out, e)
	}
	return out, rows.Err()
}
