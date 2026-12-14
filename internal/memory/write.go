package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// WriteRequest is a new memory. Author is user, orchestrator, task or
// agent:<cli>.
type WriteRequest struct {
	ProjectID   string
	ProjectName string
	Kind        string // default note
	Body        string
	Author      string
	SessionID   string
	SessionName string
	TaskID      string
	// Error is an error text the signature is computed from (after
	// redaction). Empty: a fix whose body reads like an error uses the body.
	Error string
	Files []string
	// Links are memory ids the writer connects this one to.
	Links  []string
	Pinned bool
	// Cut shortens an overlong body instead of refusing it (the task hook).
	Cut bool
}

// WriteResult says what Write did.
type WriteResult struct {
	Memory Memory `json:"memory"`
	// Duplicate: the same note already existed and was touched instead.
	Duplicate bool `json:"duplicate,omitempty"`
	// Updated: a task's memory was rewritten (the task came back again).
	Updated bool `json:"updated,omitempty"`
	// Redacted is how many secrets were removed.
	Redacted int `json:"redacted,omitempty"`
	// Dropped is how many old memories were dropped to make room.
	Dropped int `json:"dropped,omitempty"`
}

func rateLimited(author string) bool {
	return author != AuthorUser && author != AuthorTask
}

// Write stores a memory: redacts it, computes its error signature and files,
// connects it and records it, in one transaction. It is the only way into
// the file.
func (s *Store) Write(ctx context.Context, req WriteRequest) (WriteResult, error) {
	var res WriteResult
	if req.Kind == "" {
		req.Kind = KindNote
	}
	if !ValidKind(req.Kind) {
		return res, fmt.Errorf("%w: kind must be one of %s", ErrBadInput, strings.Join(Kinds, ", "))
	}
	if req.ProjectID == "" && req.Kind != KindNote {
		return res, fmt.Errorf("%w: a %s needs a project (only a note may be global)", ErrBadInput, req.Kind)
	}
	if req.Author == "" {
		return res, fmt.Errorf("%w: no author", ErrBadInput)
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		return res, fmt.Errorf("%w: empty note", ErrBadInput)
	}
	if n := utf8.RuneCountInString(body); n > s.lim.Body {
		if !req.Cut {
			return res, fmt.Errorf("%w: %d characters, the limit is %d; write a shorter note", ErrTooLong, n, s.lim.Body)
		}
		body = string([]rune(body)[:s.lim.Body])
	}
	if s.fileBytes() > s.lim.RefuseBytes {
		return res, ErrFull
	}
	if rateLimited(req.Author) && !s.allow(rateKey(req)) {
		return res, ErrRateLimit
	}

	// Redact everything that is stored, before anything else.
	r := s.opt.Redactor
	scan := r.Scan(body)
	if scan.Removed*2 > len(body) {
		return res, ErrSecretDump
	}
	body = strings.TrimSpace(scan.Text)
	res.Redacted = scan.N
	errText, n := r.Redact(req.Error)
	res.Redacted += n
	sessionName, _ := r.Redact(req.SessionName)
	projectName, _ := r.Redact(req.ProjectName)
	var files []string
	for _, f := range append(append([]string{}, req.Files...), extractFiles(body)...) {
		f, _ = r.Redact(strings.TrimSpace(f))
		if f != "" && !strings.Contains(f, "[redacted") {
			files = append(files, f)
		}
	}
	files = dedupe(files, maxFiles)
	sig := ErrorSig(errText)
	if sig == "" && req.Kind == KindFix && LooksLikeError(body) {
		sig = ErrorSig(body)
	}

	db, done, err := s.conn()
	if err != nil {
		return res, err
	}
	defer done()
	now := s.now()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()

	norm := normalize(body)
	m := Memory{ProjectID: req.ProjectID, ProjectName: projectName, Kind: req.Kind, Body: body, Author: req.Author,
		SessionID: req.SessionID, SessionName: sessionName, TaskID: req.TaskID, ErrorSig: sig, Files: files,
		Pinned: req.Pinned, CreatedAt: now, UpdatedAt: now, LastUsedAt: now}

	// A task that comes back for review again updates its memory.
	if req.TaskID != "" && req.Kind == KindTask {
		var id string
		err := tx.QueryRowContext(ctx, `SELECT id FROM memories WHERE task_id=? AND kind=?`, req.TaskID, KindTask).Scan(&id)
		if err == nil {
			if _, err := tx.ExecContext(ctx, `UPDATE memories SET body=?, norm=?, files=?, error_sig=?, session_name=?, updated_at=? WHERE id=?`,
				body, norm, strings.Join(files, "\n"), sig, sessionName, now.UnixMilli(), id); err != nil {
				return res, err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE (a=? OR b=?) AND kind!=?`, id, id, EdgeLink); err != nil {
				return res, err
			}
			m.ID = id
			if err := s.connect(ctx, tx, m, req.Links, now); err != nil {
				return res, err
			}
			if err := tx.Commit(); err != nil {
				return res, err
			}
			res.Updated = true
			res.Memory, _ = s.getLocked(ctx, db, id)
			s.audit(ctx, AuditEntry{Actor: req.Author, Action: "memory.write", Target: projectName, Detail: "updated " + id})
			s.publish(Change{ProjectID: req.ProjectID, Change: "updated", ID: id})
			return res, nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return res, err
		}
	}

	// The same note again: touch the one there is.
	if req.Author != AuthorUser {
		var id string
		err := tx.QueryRowContext(ctx, `SELECT id FROM memories WHERE project_id=? AND norm=? LIMIT 1`, req.ProjectID, norm).Scan(&id)
		if err == nil {
			if _, err := tx.ExecContext(ctx, `UPDATE memories SET updated_at=?, use_count=use_count+1 WHERE id=?`, now.UnixMilli(), id); err != nil {
				return res, err
			}
			if err := tx.Commit(); err != nil {
				return res, err
			}
			res.Duplicate = true
			res.Memory, err = s.getLocked(ctx, db, id)
			return res, err
		} else if !errors.Is(err, sql.ErrNoRows) {
			return res, err
		}
	}

	// Make room.
	dropped, err := s.makeRoom(ctx, tx, req.ProjectID)
	if err != nil {
		return res, err
	}
	res.Dropped = dropped

	m.ID = newID()
	if _, err := tx.ExecContext(ctx, `INSERT INTO memories(id, project_id, project_name, kind, body, norm, author, session_id, session_name,
		task_id, error_sig, files, pinned, created_at, updated_at, last_used_at, use_count) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0)`,
		m.ID, m.ProjectID, m.ProjectName, m.Kind, m.Body, norm, m.Author, m.SessionID, m.SessionName, m.TaskID, m.ErrorSig,
		strings.Join(m.Files, "\n"), boolInt(m.Pinned), now.UnixMilli(), now.UnixMilli(), now.UnixMilli()); err != nil {
		return res, err
	}
	if err := s.connect(ctx, tx, m, req.Links, now); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	if dropped > 0 {
		_ = s.scrub(ctx, db)
		s.publish(Change{ProjectID: req.ProjectID, Change: "dropped", Count: dropped})
	}
	res.Memory = m
	s.audit(ctx, AuditEntry{Actor: req.Author, Action: "memory.write", Target: projectName, Detail: m.Kind + " " + m.ID})
	s.publish(Change{ProjectID: req.ProjectID, Change: "written", ID: m.ID})
	return res, nil
}

func rateKey(req WriteRequest) string {
	if req.SessionID != "" {
		return req.SessionID
	}
	return req.Author
}

// allow counts a write against the session's hourly budget.
func (s *Store) allow(key string) bool {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	now := s.now()
	keep := s.rate[key][:0]
	for _, t := range s.rate[key] {
		if now.Sub(t) < time.Hour {
			keep = append(keep, t)
		}
	}
	if len(keep) >= s.lim.WritesPerHr {
		s.rate[key] = keep
		return false
	}
	s.rate[key] = append(keep, now)
	return true
}

// makeRoom drops the least valuable memories when the project or the whole
// file is full: not pinned, not a decision, least used and oldest.
func (s *Store) makeRoom(ctx context.Context, tx *sql.Tx, project string) (int, error) {
	dropped := 0
	drop := func(where string, args []any, over int) error {
		if over <= 0 {
			return nil
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM memories WHERE seq IN (SELECT seq FROM memories WHERE pinned=0 AND kind!='decision' `+where+`
			ORDER BY use_count ASC, max(updated_at, last_used_at) ASC LIMIT ?)`, append(args, over)...)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		dropped += int(n)
		return nil
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM memories WHERE project_id=?`, project).Scan(&n); err != nil {
		return 0, err
	}
	if err := drop("AND project_id=?", []any{project}, n-s.lim.PerProject+1); err != nil {
		return 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM memories`).Scan(&n); err != nil {
		return 0, err
	}
	if err := drop("", nil, n-s.lim.Total+1); err != nil {
		return 0, err
	}
	return dropped, nil
}

// connect builds a new memory's edges (docs/memory-design.md, "Edges").
func (s *Store) connect(ctx context.Context, tx *sql.Tx, m Memory, links []string, now time.Time) error {
	touched := map[string]bool{}
	add := func(other, kind string, w float64) error {
		if other == m.ID || other == "" {
			return nil
		}
		touched[other] = true
		a, b := m.ID, other
		if b < a {
			a, b = b, a
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO edges(a, b, kind, weight, updated_at) VALUES (?,?,?,?,?)
			ON CONFLICT(a, b, kind) DO UPDATE SET weight=max(weight, excluded.weight), updated_at=excluded.updated_at`,
			a, b, kind, w, now.UnixMilli())
		return err
	}
	// Same file, same project.
	if len(m.Files) > 0 {
		mine := map[string]bool{}
		for _, f := range m.Files {
			mine[f] = true
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, files FROM memories WHERE project_id=? AND id!=? AND files!=''`, m.ProjectID, m.ID)
		if err != nil {
			return err
		}
		var hits []string
		for rows.Next() {
			var id, files string
			if err := rows.Scan(&id, &files); err != nil {
				rows.Close()
				return err
			}
			for _, f := range splitFiles(files) {
				if mine[f] {
					hits = append(hits, id)
					break
				}
			}
		}
		rows.Close()
		for _, id := range hits {
			if err := add(id, EdgeFile, weightFile); err != nil {
				return err
			}
		}
	}
	// Same error, any project.
	if m.ErrorSig != "" {
		ids, err := queryIDs(ctx, tx, `SELECT id FROM memories WHERE error_sig=? AND id!=?`, m.ErrorSig, m.ID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := add(id, EdgeError, weightError); err != nil {
				return err
			}
		}
	}
	// Written around the same time, same project: the nearest few.
	at := m.CreatedAt.UnixMilli()
	ids, err := queryIDs(ctx, tx, `SELECT id FROM memories WHERE project_id=? AND id!=? AND abs(created_at-?)<=?
		ORDER BY abs(created_at-?) LIMIT ?`, m.ProjectID, m.ID, at, timeWindow.Milliseconds(), at, timeNearest)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := add(id, EdgeTime, weightTime); err != nil {
			return err
		}
	}
	// Named by the writer.
	for _, l := range dedupe(links, 50) {
		var ok int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM memories WHERE id=?`, l).Scan(&ok); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: no memory %q to link to", ErrBadInput, l)
			}
			return err
		}
		if err := add(l, EdgeLink, weightLink); err != nil {
			return err
		}
	}
	touched[m.ID] = true
	for id := range touched {
		if err := s.prune(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// prune keeps a memory's strongest edges (links first).
func (s *Store) prune(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE rowid IN (
		SELECT rowid FROM edges WHERE a=? OR b=? ORDER BY kind='link' DESC, weight DESC, updated_at DESC LIMIT -1 OFFSET ?)`,
		id, id, s.lim.EdgesPerItem)
	return err
}

type querier interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func queryIDs(ctx context.Context, q querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) getLocked(ctx context.Context, db *sql.DB, id string) (Memory, error) {
	m, err := scanMemory(db.QueryRowContext(ctx, `SELECT `+cols+` FROM memories WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

var spaces = regexp.MustCompile(`\s+`)

// normalize is how duplicates are told: lowercase, whitespace collapsed,
// trailing punctuation dropped.
func normalize(s string) string {
	return strings.TrimRight(spaces.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), " "), ".!;, ")
}

func dedupe(xs []string, max int) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		x = strings.TrimSpace(x)
		if x == "" || seen[x] {
			continue
		}
		seen[x] = true
		out = append(out, x)
		if len(out) == max {
			break
		}
	}
	return out
}

// filePath: a/b/c.ext or name.ext with a code-like extension, optionally
// followed by :line:col.
var filePath = regexp.MustCompile("(?:^|[\\s(\"'`])((?:\\.{0,2}/)?(?:[\\w@.+-]+/)*[\\w@+-][\\w@.+-]*\\.(?:go|ts|tsx|js|jsx|mjs|cjs|py|rb|rs|java|kt|swift|c|h|cc|cpp|hpp|cs|php|sh|bash|zsh|sql|json|yaml|yml|toml|md|html|css|scss|vue|svelte|proto|tf|lock|mod|sum|txt|ini|cfg|conf|env|gradle|xml))(?::\\d+(?::\\d+)?)?\\b")

// extractFiles finds the project-relative file paths a note mentions.
func extractFiles(text string) []string {
	var out []string
	for _, m := range filePath.FindAllStringSubmatch(text, -1) {
		p := strings.TrimPrefix(m[1], "./")
		if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") {
			continue
		}
		out = append(out, p)
	}
	return out
}
