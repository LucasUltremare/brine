// Package memory keeps short notes about what sessions did, decided and
// fixed, per project, connected to each other and searchable
// (docs/memory-design.md). It lives in its own SQLite file, memory.db, next
// to brine.db, and is opened only when memory is turned on.
//
// The daemon never summarizes anything: notes are written by an agent, the
// user, or from a finished task's own summary. Every write goes through
// Write, which redacts secrets before anything reaches the disk.
package memory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/LucasUltremare/brine/internal/redact"
	_ "modernc.org/sqlite"
)

// Kinds of memory (a closed list).
const (
	KindDecision = "decision"
	KindFix      = "fix"
	KindFact     = "fact"
	KindTask     = "task"
	KindNote     = "note"
)

// Kinds lists every kind.
var Kinds = []string{KindDecision, KindFix, KindFact, KindTask, KindNote}

// ValidKind reports whether k is a kind.
func ValidKind(k string) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// Authors that are not agents.
const (
	AuthorUser         = "user"
	AuthorOrchestrator = "orchestrator"
	AuthorTask         = "task"
)

// Edge kinds.
const (
	EdgeFile  = "file"
	EdgeError = "error"
	EdgeTime  = "time"
	EdgeLink  = "link"
)

// Tuning: guesses, kept in one place (docs/memory-design.md, open questions).
const (
	weightFile  = 0.6
	weightError = 0.9
	weightTime  = 0.3
	weightLink  = 1.0
	halfLife    = 90 * 24 * time.Hour
	timeWindow  = 30 * time.Minute
	timeNearest = 3

	scoreText    = 0.5
	scoreRecency = 0.2
	scoreEdge    = 0.2
	scoreUse     = 0.1
	bonusProject = 0.1
	bonusKind    = 0.05
)

// Limits are the size limits; the zero value of a field means its default.
type Limits struct {
	Body         int   // characters in one body (2000)
	PerProject   int   // memories per project (2000)
	Total        int   // memories in total (20000)
	WarnBytes    int64 // the UI warns above this file size (200 MiB)
	RefuseBytes  int64 // writes are refused above this file size (500 MiB)
	WritesPerHr  int   // writes per session per hour (30)
	EdgesPerItem int   // edges per memory, the strongest kept (30)
}

// DefaultLimits are the design's limits.
var DefaultLimits = Limits{Body: 2000, PerProject: 2000, Total: 20000, WarnBytes: 200 << 20, RefuseBytes: 500 << 20,
	WritesPerHr: 30, EdgesPerItem: 30}

func (l Limits) withDefaults() Limits {
	d := DefaultLimits
	if l.Body > 0 {
		d.Body = l.Body
	}
	if l.PerProject > 0 {
		d.PerProject = l.PerProject
	}
	if l.Total > 0 {
		d.Total = l.Total
	}
	if l.WarnBytes > 0 {
		d.WarnBytes = l.WarnBytes
	}
	if l.RefuseBytes > 0 {
		d.RefuseBytes = l.RefuseBytes
	}
	if l.WritesPerHr > 0 {
		d.WritesPerHr = l.WritesPerHr
	}
	if l.EdgesPerItem > 0 {
		d.EdgesPerItem = l.EdgesPerItem
	}
	return d
}

// Fixed result sizes.
const (
	SearchDefault  = 8
	SearchMax      = 20
	ListCut        = 600 // characters of a body in a list
	RelatedMax     = 10
	TimelineMax    = 50
	BriefMaxChars  = 1500
	BriefMaxItems  = 12
	briefLineChars = 160
	maxFiles       = 20
)

// Errors.
var (
	ErrNotFound   = errors.New("no such memory")
	ErrBadInput   = errors.New("bad memory input")
	ErrTooLong    = errors.New("the note is too long")
	ErrRateLimit  = errors.New("too many memory writes from this session in the last hour; write fewer, better notes")
	ErrFull       = errors.New("the memory file is too large; forget some memories first")
	ErrSecretDump = errors.New("this looks like a secret dump: most of it would be redacted, so it was not stored")
	ErrNewer      = errors.New("memory.db was written by a newer Brine; update Brine to open it")
)

// Memory is one note.
type Memory struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	ProjectName string    `json:"project_name"`
	Kind        string    `json:"kind"`
	Body        string    `json:"body"`
	Author      string    `json:"author"`
	SessionID   string    `json:"session_id,omitempty"`
	SessionName string    `json:"session_name,omitempty"`
	TaskID      string    `json:"task_id,omitempty"`
	ErrorSig    string    `json:"error_sig,omitempty"`
	Files       []string  `json:"files,omitempty"`
	Pinned      bool      `json:"pinned"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	LastUsedAt  time.Time `json:"last_used_at"`
	UseCount    int       `json:"use_count"`
}

// AuditEntry is what memory asks the audit log to record. It never holds
// note text.
type AuditEntry struct {
	Actor, Action, Target, Detail string
}

// EventChanged is published on every change; its data never holds text.
const EventChanged = "memory.changed"

// Change is EventChanged's data.
type Change struct {
	ProjectID string `json:"project_id"`
	Change    string `json:"change"` // written, updated, forgotten, dropped
	ID        string `json:"id,omitempty"`
	Count     int    `json:"count,omitempty"`
}

// Options configures a Store.
type Options struct {
	// Redactor removes secrets; nil uses one with no known values.
	Redactor *redact.Redactor
	// Audit records writes and forgets (nil: not recorded).
	Audit func(ctx context.Context, e AuditEntry)
	// Publish sends EventChanged (nil: not sent).
	Publish func(typ string, data any)
	// Now is the clock (tests); nil is time.Now.
	Now    func() time.Time
	Limits Limits
}

// Store is the memory database. It is safe for concurrent use.
type Store struct {
	path string
	opt  Options
	lim  Limits

	mu sync.RWMutex // held for writing only to swap the database (ForgetAll)
	db *sql.DB

	rateMu sync.Mutex
	rate   map[string][]time.Time
}

var migrations = []string{
	`CREATE TABLE memories (
		seq          INTEGER PRIMARY KEY,
		id           TEXT NOT NULL UNIQUE,
		project_id   TEXT NOT NULL,
		project_name TEXT NOT NULL,
		kind         TEXT NOT NULL,
		body         TEXT NOT NULL,
		norm         TEXT NOT NULL,
		author       TEXT NOT NULL,
		session_id   TEXT NOT NULL DEFAULT '',
		session_name TEXT NOT NULL DEFAULT '',
		task_id      TEXT NOT NULL DEFAULT '',
		error_sig    TEXT NOT NULL DEFAULT '',
		files        TEXT NOT NULL DEFAULT '',
		pinned       INTEGER NOT NULL DEFAULT 0,
		embedding    BLOB,
		created_at   INTEGER NOT NULL,
		updated_at   INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL,
		use_count    INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX memories_project ON memories(project_id, created_at);
	CREATE INDEX memories_norm ON memories(project_id, norm);
	CREATE INDEX memories_error ON memories(error_sig) WHERE error_sig != '';
	CREATE INDEX memories_task ON memories(task_id) WHERE task_id != '';
	CREATE VIRTUAL TABLE memory_fts USING fts5(body, files, session_name,
		content='memories', content_rowid='seq', tokenize='porter unicode61');
	CREATE TRIGGER memories_ai AFTER INSERT ON memories BEGIN
		INSERT INTO memory_fts(rowid, body, files, session_name) VALUES (new.seq, new.body, new.files, new.session_name);
	END;
	CREATE TRIGGER memories_ad AFTER DELETE ON memories BEGIN
		INSERT INTO memory_fts(memory_fts, rowid, body, files, session_name) VALUES ('delete', old.seq, old.body, old.files, old.session_name);
	END;
	CREATE TRIGGER memories_au AFTER UPDATE OF body, files, session_name ON memories BEGIN
		INSERT INTO memory_fts(memory_fts, rowid, body, files, session_name) VALUES ('delete', old.seq, old.body, old.files, old.session_name);
		INSERT INTO memory_fts(rowid, body, files, session_name) VALUES (new.seq, new.body, new.files, new.session_name);
	END;
	CREATE TABLE edges (
		a          TEXT NOT NULL REFERENCES memories(id) ON DELETE CASCADE,
		b          TEXT NOT NULL REFERENCES memories(id) ON DELETE CASCADE,
		kind       TEXT NOT NULL,
		weight     REAL NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (a, b, kind)
	);
	CREATE INDEX edges_b ON edges(b);`,
}

// SchemaVersion is the newest migration.
var SchemaVersion = len(migrations)

// Open opens (or creates, mode 0600) the memory file at path.
func Open(path string, opt Options) (*Store, error) {
	if opt.Redactor == nil {
		opt.Redactor = redact.New()
	}
	s := &Store{path: path, opt: opt, lim: opt.Limits.withDefaults(), rate: map[string][]time.Time{}}
	db, err := openDB(path)
	if err != nil {
		return nil, err
	}
	s.db = db
	return s, nil
}

func openDB(path string) (*sql.DB, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=secure_delete(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("%w (schema %d, this Brine knows %d)", ErrNewer, v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("memory migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// Path is the memory file.
func (s *Store) Path() string { return s.path }

// Limits are the limits in force.
func (s *Store) Limits() Limits { return s.lim }

// Redactor is the redactor the store uses.
func (s *Store) Redactor() *redact.Redactor { return s.opt.Redactor }

func (s *Store) now() time.Time {
	if s.opt.Now != nil {
		return s.opt.Now()
	}
	return time.Now()
}

func (s *Store) audit(ctx context.Context, e AuditEntry) {
	if s.opt.Audit != nil {
		s.opt.Audit(ctx, e)
	}
}

func (s *Store) publish(c Change) {
	if s.opt.Publish != nil {
		s.opt.Publish(EventChanged, c)
	}
}

// conn returns the database under the read lock; call the release func.
func (s *Store) conn() (*sql.DB, func(), error) {
	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return nil, func() {}, errors.New("memory is closed")
	}
	return s.db, s.mu.RUnlock, nil
}

func newID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "m-" + hex.EncodeToString(b)
}

const cols = `id, project_id, project_name, kind, body, author, session_id, session_name, task_id, error_sig, files, pinned, created_at, updated_at, last_used_at, use_count`

type scanner interface{ Scan(dest ...any) error }

func scanMemory(r scanner, extra ...any) (Memory, error) {
	var m Memory
	var files string
	var pinned int
	var c, u, l int64
	dest := append([]any{&m.ID, &m.ProjectID, &m.ProjectName, &m.Kind, &m.Body, &m.Author, &m.SessionID, &m.SessionName,
		&m.TaskID, &m.ErrorSig, &files, &pinned, &c, &u, &l, &m.UseCount}, extra...)
	if err := r.Scan(dest...); err != nil {
		return m, err
	}
	m.Files = splitFiles(files)
	m.Pinned = pinned != 0
	m.CreatedAt, m.UpdatedAt, m.LastUsedAt = time.UnixMilli(c), time.UnixMilli(u), time.UnixMilli(l)
	return m, nil
}

func splitFiles(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// Get reads one memory (not redacted again: see Clean).
func (s *Store) Get(ctx context.Context, id string) (Memory, error) {
	db, done, err := s.conn()
	if err != nil {
		return Memory{}, err
	}
	defer done()
	m, err := scanMemory(db.QueryRowContext(ctx, `SELECT `+cols+` FROM memories WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// Clean redacts a memory again on its way out (a secret added to the vault
// after the memory was written is still hidden). The file is not changed.
func (s *Store) Clean(m Memory) Memory {
	r := s.opt.Redactor
	m.Body, _ = r.Redact(m.Body)
	m.SessionName, _ = r.Redact(m.SessionName)
	m.ProjectName, _ = r.Redact(m.ProjectName)
	for i, f := range m.Files {
		m.Files[i], _ = r.Redact(f)
	}
	return m
}

// Status is the memory's size, for Settings and GET /memory/status.
type Status struct {
	Total      int            `json:"total"`
	PerProject map[string]int `json:"per_project"`
	FileBytes  int64          `json:"file_bytes"`
	Warn       bool           `json:"warn"`
	Limits     Limits         `json:"limits"`
}

// Status counts memories and measures the file.
func (s *Store) Status(ctx context.Context) (Status, error) {
	db, done, err := s.conn()
	if err != nil {
		return Status{}, err
	}
	defer done()
	st := Status{PerProject: map[string]int{}, Limits: s.lim}
	rows, err := db.QueryContext(ctx, `SELECT project_id, count(*) FROM memories GROUP BY project_id`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var n int
		if err := rows.Scan(&p, &n); err != nil {
			return st, err
		}
		st.PerProject[p] = n
		st.Total += n
	}
	st.FileBytes = s.fileBytes()
	st.Warn = st.FileBytes > s.lim.WarnBytes
	return st, rows.Err()
}

func (s *Store) fileBytes() int64 {
	var n int64
	for _, p := range []string{s.path, s.path + "-wal"} {
		if fi, err := os.Stat(p); err == nil {
			n += fi.Size()
		}
	}
	return n
}
