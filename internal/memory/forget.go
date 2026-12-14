package memory

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strconv"
)

// Forgetting must leave no trace in the file (docs/memory-design.md,
// "Forgetting"): the rows and their index entries go, secure_delete zeroes
// the freed content, the FTS index is rebuilt so no segment keeps old terms,
// the log is checkpointed and emptied, and VACUUM rewrites the file without
// free pages.

// scrub rebuilds the index, empties the log and rewrites the file.
func (s *Store) scrub(ctx context.Context, db *sql.DB) error {
	for _, q := range []string{
		`INSERT INTO memory_fts(memory_fts) VALUES('delete-all')`,
		`INSERT INTO memory_fts(memory_fts) VALUES('rebuild')`,
		`PRAGMA wal_checkpoint(TRUNCATE)`,
		`VACUUM`,
		`PRAGMA wal_checkpoint(TRUNCATE)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) forgetWhere(ctx context.Context, actor, scope, target, where string, args ...any) (int, error) {
	db, done, err := s.conn()
	if err != nil {
		return 0, err
	}
	defer done()
	var projects []string
	if rows, err := db.QueryContext(ctx, `SELECT DISTINCT project_id FROM memories WHERE `+where, args...); err == nil {
		for rows.Next() {
			var p string
			if rows.Scan(&p) == nil {
				projects = append(projects, p)
			}
		}
		rows.Close()
	}
	res, err := db.ExecContext(ctx, `DELETE FROM memories WHERE `+where, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if err := s.scrub(ctx, db); err != nil {
		return int(n), err
	}
	s.audit(ctx, AuditEntry{Actor: actor, Action: "memory.forget", Target: target, Detail: scope + ", " + strconv.Itoa(int(n)) + " forgotten"})
	for _, p := range projects {
		s.publish(Change{ProjectID: p, Change: "forgotten", Count: int(n)})
	}
	return int(n), nil
}

// ForgetID forgets one memory.
func (s *Store) ForgetID(ctx context.Context, id, actor string) error {
	n, err := s.forgetWhere(ctx, actor, "id", id, `id=?`, id)
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// ForgetProject forgets every memory of a project.
func (s *Store) ForgetProject(ctx context.Context, projectID, actor string) (int, error) {
	return s.forgetWhere(ctx, actor, "project", projectID, `project_id=?`, projectID)
}

// ForgetTask forgets the memories written from a task (it was discarded).
func (s *Store) ForgetTask(ctx context.Context, taskID, actor string) (int, error) {
	if taskID == "" {
		return 0, nil
	}
	return s.forgetWhere(ctx, actor, "task", taskID, `task_id=?`, taskID)
}

// ForgetAll forgets everything: the database is closed, its files deleted
// and a fresh empty one created. This is the only way to be sure.
func (s *Store) ForgetAll(ctx context.Context, actor string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return 0, errors.New("memory is closed")
	}
	var n int
	_ = s.db.QueryRowContext(ctx, `SELECT count(*) FROM memories`).Scan(&n)
	if err := s.db.Close(); err != nil {
		return 0, err
	}
	s.db = nil
	for _, p := range []string{s.path, s.path + "-wal", s.path + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return n, err
		}
	}
	db, err := openDB(s.path)
	if err != nil {
		return n, err
	}
	s.db = db
	_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	s.audit(ctx, AuditEntry{Actor: actor, Action: "memory.forget", Target: "all", Detail: "all, " + strconv.Itoa(n) + " forgotten"})
	s.publish(Change{Change: "forgotten", Count: n})
	return n, nil
}
