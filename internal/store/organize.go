package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrInvalid is returned for requests the schema's rules forbid.
var ErrInvalid = errors.New("invalid")

// Folder groups projects and sessions. Folders nest one level deep and only
// organize the UI: they never move anything on disk.
type Folder struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	ParentID  string    `json:"parent_id"`
	Position  int       `json:"position"`
	CreatedAt time.Time `json:"created_at"`
}

// AddFolder inserts a folder. A parent must itself be top-level.
func (s *Store) AddFolder(ctx context.Context, f Folder) error {
	if f.ParentID != "" {
		parent, err := s.Folder(ctx, f.ParentID)
		if err != nil {
			return err
		}
		if parent.ParentID != "" {
			return fmt.Errorf("%w: folders nest one level deep", ErrInvalid)
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO folders(id,name,parent_id,position,created_at) VALUES(?,?,NULLIF(?,''),?,?)`,
		f.ID, f.Name, f.ParentID, f.Position, f.CreatedAt.UnixMilli())
	return err
}

// Folder finds a folder by id.
func (s *Store) Folder(ctx context.Context, id string) (Folder, error) {
	var f Folder
	var ms int64
	err := s.db.QueryRowContext(ctx, `SELECT id,name,IFNULL(parent_id,''),position,created_at FROM folders WHERE id=?`, id).
		Scan(&f.ID, &f.Name, &f.ParentID, &f.Position, &ms)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	f.CreatedAt = time.UnixMilli(ms)
	return f, err
}

// Folders lists all folders, parents before children, then by position and name.
func (s *Store) Folders(ctx context.Context) ([]Folder, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,IFNULL(parent_id,''),position,created_at FROM folders
		ORDER BY parent_id IS NOT NULL, position, name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Folder{}
	for rows.Next() {
		var f Folder
		var ms int64
		if err := rows.Scan(&f.ID, &f.Name, &f.ParentID, &f.Position, &ms); err != nil {
			return nil, err
		}
		f.CreatedAt = time.UnixMilli(ms)
		out = append(out, f)
	}
	return out, rows.Err()
}

// UpdateFolder renames or reorders a folder.
func (s *Store) UpdateFolder(ctx context.Context, id, name string, position int) error {
	return affected(s.db.ExecContext(ctx, `UPDATE folders SET name=?, position=? WHERE id=?`, name, position, id))
}

// DeleteFolder removes a folder and its subfolders; what they held moves to
// the top level.
func (s *Store) DeleteFolder(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM folders WHERE id=?`, id))
}

// SetProjectFolder files a project under a folder ("" for none).
func (s *Store) SetProjectFolder(ctx context.Context, projectID, folderID string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE projects SET folder_id=NULLIF(?,'') WHERE id=?`, folderID, projectID))
}

// SetSessionFolder files a session under a folder ("" for none).
func (s *Store) SetSessionFolder(ctx context.Context, sessionID, folderID string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE sessions SET folder_id=NULLIF(?,''), updated_at=? WHERE id=? AND status != 'deleted'`,
		folderID, time.Now().UnixMilli(), sessionID))
}

// MarkTrashed moves a session to the trash.
func (s *Store) MarkTrashed(ctx context.Context, id string, at time.Time) error {
	return affected(s.db.ExecContext(ctx, `UPDATE sessions SET status='trashed', trashed_at=?, error='', updated_at=? WHERE id=?`,
		at.UnixMilli(), at.UnixMilli(), id))
}

// ClearTrashed takes a session out of the trash with the given status.
func (s *Store) ClearTrashed(ctx context.Context, id, status string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE sessions SET status=?, trashed_at=NULL, error='', updated_at=? WHERE id=? AND status='trashed'`,
		status, time.Now().UnixMilli(), id))
}

// Setting reads a setting; ok is false when it was never set.
func (s *Store) Setting(ctx context.Context, key string) (value string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

// SetSetting writes a setting.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func affected(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RenameProject changes a project's name.
func (s *Store) RenameProject(ctx context.Context, id, name string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE projects SET name=? WHERE id=?`, name, id))
}

// ProjectSessions counts a project's sessions that still exist (trash
// included; deleted ones are only records).
func (s *Store) ProjectSessions(ctx context.Context, id string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE project_id=? AND status != 'deleted'`, id).Scan(&n)
	return n, err
}

// DeleteProject forgets a project, the records of its deleted sessions and
// its tasks.
// It fails while other sessions still use the project.
func (s *Store) DeleteProject(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE project_id=? AND status = 'deleted'`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE project_id=?`, id); err != nil {
		return err
	}
	if err := affected(tx.ExecContext(ctx, `DELETE FROM projects WHERE id=?`, id)); err != nil {
		return err
	}
	return tx.Commit()
}
