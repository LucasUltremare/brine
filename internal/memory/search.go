package memory

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Query is a search.
type Query struct {
	Text string
	// ProjectID limits to one project ("" = every project). Memories with
	// the same error signature come from any project, flagged.
	ProjectID string
	// CallerProject ranks the caller's own project first.
	CallerProject string
	Kind          string
	Limit         int
}

// Hit is a search result.
type Hit struct {
	Memory
	Score float64 `json:"score"`
	// Why it matched: "words", "same error", "same file: x.go", "linked",
	// "same time".
	Why []string `json:"why"`
	// OtherProject: it is from another project than the one asked about
	// (it came through an error signature).
	OtherProject bool `json:"other_project,omitempty"`
}

var words = regexp.MustCompile(`[\p{L}\p{N}_]+`)

// ftsQuery makes an FTS5 query from free text: each word, as a prefix,
// any of them.
func ftsQuery(text string) string {
	var terms []string
	seen := map[string]bool{}
	for _, w := range words.FindAllString(strings.ToLower(text), -1) {
		if len(w) < 2 || seen[w] || stopWords[w] {
			continue
		}
		seen[w] = true
		terms = append(terms, `"`+w+`"*`)
		if len(terms) == 24 {
			break
		}
	}
	return strings.Join(terms, " OR ")
}

var stopWords = map[string]bool{"the": true, "a": true, "an": true, "and": true, "or": true, "of": true, "to": true, "in": true,
	"on": true, "for": true, "is": true, "was": true, "we": true, "what": true, "did": true, "do": true, "about": true, "it": true,
	"with": true, "how": true, "why": true}

// strength is an edge's (or a memory's) weight, decayed by age.
func strength(w float64, at, now time.Time, pinned bool) float64 {
	if pinned {
		return w
	}
	age := now.Sub(at)
	if age < 0 {
		age = 0
	}
	return w * math.Pow(0.5, float64(age)/float64(halfLife))
}

func useScore(n int) float64 { return math.Min(1, math.Log1p(float64(n))/math.Log1p(20)) }

func lastTouch(m Memory) time.Time {
	t := m.UpdatedAt
	if m.LastUsedAt.After(t) {
		t = m.LastUsedAt
	}
	return t
}

type cand struct {
	m     Memory
	text  float64
	edge  float64
	why   []string
	other bool
}

// Search finds memories by words and by error, then one step along the
// edges (docs/memory-design.md, "Search"). Results are redacted again.
func (s *Store) Search(ctx context.Context, q Query) ([]Hit, error) {
	if q.Limit <= 0 {
		q.Limit = SearchDefault
	}
	q.Limit = min(q.Limit, SearchMax)
	if q.Kind != "" && !ValidKind(q.Kind) {
		return nil, fmt.Errorf("%w: unknown kind %q", ErrBadInput, q.Kind)
	}
	db, done, err := s.conn()
	if err != nil {
		return nil, err
	}
	defer done()
	now := s.now()
	cands := map[string]*cand{}
	get := func(m Memory) *cand {
		c := cands[m.ID]
		if c == nil {
			c = &cand{m: m}
			cands[m.ID] = c
		}
		return c
	}
	why := func(c *cand, w string) {
		for _, x := range c.why {
			if x == w {
				return
			}
		}
		c.why = append(c.why, w)
	}

	// 1. Words.
	if fq := ftsQuery(q.Text); fq != "" {
		where, args := "memory_fts MATCH ?", []any{fq}
		if q.ProjectID != "" {
			where += " AND m.project_id=?"
			args = append(args, q.ProjectID)
		}
		if q.Kind != "" {
			where += " AND m.kind=?"
			args = append(args, q.Kind)
		}
		rows, err := db.QueryContext(ctx, `SELECT `+prefixed("m.")+`, bm25(memory_fts) FROM memory_fts JOIN memories m ON m.seq=memory_fts.rowid
			WHERE `+where+` ORDER BY bm25(memory_fts) LIMIT 50`, args...)
		if err != nil {
			return nil, err
		}
		type scored struct {
			m Memory
			b float64
		}
		var hits []scored
		best := 0.0
		for rows.Next() {
			var x scored
			m, err := scanMemory(rows, &x.b)
			if err != nil {
				rows.Close()
				return nil, err
			}
			x.m = m
			hits = append(hits, x)
			best = math.Min(best, x.b) // bm25 is negative: lower is better
		}
		rows.Close()
		for _, h := range hits {
			c := get(h.m)
			if best < 0 {
				c.text = h.b / best
			} else {
				c.text = 1
			}
			why(c, "words")
		}
	}

	// 2. The same error, from any project.
	if LooksLikeError(q.Text) {
		if sig := ErrorSig(q.Text); sig != "" {
			where, args := "error_sig=?", []any{sig}
			if q.Kind != "" {
				where += " AND kind=?"
				args = append(args, q.Kind)
			}
			ms, err := s.queryMemories(ctx, db, `SELECT `+cols+` FROM memories WHERE `+where+` LIMIT 50`, args...)
			if err != nil {
				return nil, err
			}
			for _, m := range ms {
				c := get(m)
				c.edge = math.Max(c.edge, weightError)
				why(c, "same error")
			}
		}
	}

	// 3. One step along the edges from the best ten.
	top := sortedCands(cands, q, now)
	if len(top) > 10 {
		top = top[:10]
	}
	for _, from := range top {
		es, err := s.edgesOf(ctx, db, from.m.ID)
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			if _, ok := cands[e.Other]; ok && e.Kind != EdgeError {
				// Already found: the edge only strengthens it.
				c := cands[e.Other]
				c.edge = math.Max(c.edge, strength(e.Weight, e.UpdatedAt, now, false))
				continue
			}
			m, err := s.getLocked(ctx, db, e.Other)
			if err != nil {
				continue
			}
			if q.Kind != "" && m.Kind != q.Kind {
				continue
			}
			if q.ProjectID != "" && m.ProjectID != q.ProjectID && e.Kind != EdgeError {
				continue
			}
			c := get(m)
			c.edge = math.Max(c.edge, strength(e.Weight, e.UpdatedAt, now, false))
			why(c, edgeWhy(e, from.m, m))
		}
	}

	// 4. Rank, 5. cut.
	out := []Hit{}
	for _, c := range sortedCands(cands, q, now) {
		m := s.Clean(c.m)
		m.Body = cut(m.Body, ListCut)
		other := q.ProjectID != "" && m.ProjectID != q.ProjectID ||
			q.ProjectID == "" && q.CallerProject != "" && m.ProjectID != q.CallerProject && m.ProjectID != ""
		out = append(out, Hit{Memory: m, Score: round(score(c, q, now)), Why: c.why, OtherProject: other})
		if len(out) == q.Limit {
			break
		}
	}
	return out, nil
}

func round(f float64) float64 { return math.Round(f*1000) / 1000 }

func score(c *cand, q Query, now time.Time) float64 {
	rec := strength(1, lastTouch(c.m), now, c.m.Pinned)
	sc := c.text*scoreText + rec*scoreRecency + c.edge*scoreEdge + useScore(c.m.UseCount)*scoreUse
	if q.CallerProject != "" && c.m.ProjectID == q.CallerProject {
		sc += bonusProject
	}
	if c.m.Kind == KindDecision || c.m.Kind == KindFix {
		sc += bonusKind
	}
	return sc
}

func sortedCands(cands map[string]*cand, q Query, now time.Time) []*cand {
	out := make([]*cand, 0, len(cands))
	for _, c := range cands {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := score(out[i], q, now), score(out[j], q, now)
		if a != b {
			return a > b
		}
		return out[i].m.ID < out[j].m.ID
	})
	return out
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func prefixed(p string) string {
	parts := strings.Split(cols, ", ")
	for i := range parts {
		parts[i] = p + parts[i]
	}
	return strings.Join(parts, ", ")
}

func (s *Store) queryMemories(ctx context.Context, db querier, q string, args ...any) ([]Memory, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Memory
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Edge is one connection, seen from one memory.
type Edge struct {
	Other     string    `json:"other"`
	Kind      string    `json:"kind"`
	Weight    float64   `json:"weight"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (s *Store) edgesOf(ctx context.Context, db querier, id string) ([]Edge, error) {
	rows, err := db.QueryContext(ctx, `SELECT CASE WHEN a=? THEN b ELSE a END, kind, weight, updated_at FROM edges WHERE a=? OR b=?`, id, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Edge
	for rows.Next() {
		var e Edge
		var at int64
		if err := rows.Scan(&e.Other, &e.Kind, &e.Weight, &at); err != nil {
			return nil, err
		}
		e.UpdatedAt = time.UnixMilli(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

func edgeWhy(e Edge, from, to Memory) string {
	switch e.Kind {
	case EdgeError:
		return "same error"
	case EdgeLink:
		return "linked"
	case EdgeTime:
		return "same time"
	case EdgeFile:
		for _, f := range from.Files {
			for _, g := range to.Files {
				if f == g {
					return "same file: " + f
				}
			}
		}
		return "same file"
	}
	return e.Kind
}

// Connected is a memory with the reason it is connected.
type Connected struct {
	Memory
	Why          string  `json:"why"`
	Strength     float64 `json:"strength"`
	OtherProject bool    `json:"other_project,omitempty"`
}

// Detail is a memory with its connections.
type Detail struct {
	Memory    Memory      `json:"memory"`
	Connected []Connected `json:"connected"`
}

// Related reads a memory in full with up to 10 connected ones, strongest
// first. use marks it used (memory_related; opening it in the UI does
// not). callerProject, when set, refuses memories of other projects unless
// an error edge reaches them from the caller's project, and hides other
// projects' neighbors that are not connected by an error.
func (s *Store) Related(ctx context.Context, id, callerProject string, use bool) (Detail, error) {
	db, done, err := s.conn()
	if err != nil {
		return Detail{}, err
	}
	defer done()
	m, err := s.getLocked(ctx, db, id)
	if err != nil {
		return Detail{}, err
	}
	es, err := s.edgesOf(ctx, db, id)
	if err != nil {
		return Detail{}, err
	}
	now := s.now()
	if callerProject != "" && m.ProjectID != callerProject && m.ProjectID != "" {
		reach := false
		for _, e := range es {
			if e.Kind != EdgeError {
				continue
			}
			if o, err := s.getLocked(ctx, db, e.Other); err == nil && o.ProjectID == callerProject {
				reach = true
				break
			}
		}
		if !reach {
			return Detail{}, ErrNotFound
		}
	}
	var conn []Connected
	for _, e := range es {
		o, err := s.getLocked(ctx, db, e.Other)
		if err != nil {
			continue
		}
		other := o.ProjectID != m.ProjectID
		if callerProject != "" && o.ProjectID != callerProject && e.Kind != EdgeError && o.ProjectID != "" {
			continue
		}
		st := strength(e.Weight, e.UpdatedAt, now, m.Pinned && o.Pinned)
		conn = append(conn, Connected{Memory: o, Why: edgeWhy(e, m, o), Strength: st, OtherProject: other})
	}
	// One entry per neighbor: its strongest edge.
	sort.SliceStable(conn, func(i, j int) bool { return conn[i].Strength > conn[j].Strength })
	seen := map[string]bool{}
	var out []Connected
	for _, c := range conn {
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		c.Memory = s.Clean(c.Memory)
		c.Body = cut(c.Body, ListCut)
		c.Strength = round(c.Strength)
		out = append(out, c)
		if len(out) == RelatedMax {
			break
		}
	}
	if use {
		ids := make([]string, 0, len(out))
		for _, c := range out {
			ids = append(ids, c.ID)
		}
		if err := s.markUsed(ctx, db, id, ids, now); err != nil {
			return Detail{}, err
		}
		m.UseCount++
		m.LastUsedAt = now
	}
	if out == nil {
		out = []Connected{}
	}
	return Detail{Memory: s.Clean(m), Connected: out}, nil
}

// markUsed records a use: the memory's last use and count, and the edges to
// the given neighbors move a fifth of the way to 1.0 and are renewed.
func (s *Store) markUsed(ctx context.Context, db *sql.DB, id string, neighbors []string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE memories SET last_used_at=?, use_count=use_count+1 WHERE id=?`, now.UnixMilli(), id); err != nil {
		return err
	}
	for _, n := range neighbors {
		a, b := id, n
		if b < a {
			a, b = b, a
		}
		if _, err := tx.ExecContext(ctx, `UPDATE edges SET weight=weight+(1.0-weight)/5.0, updated_at=? WHERE a=? AND b=?`,
			now.UnixMilli(), a, b); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MarkUsed records that memories were used (a brief, the user keeping one).
func (s *Store) MarkUsed(ctx context.Context, ids ...string) error {
	db, done, err := s.conn()
	if err != nil {
		return err
	}
	defer done()
	now := s.now()
	for _, id := range ids {
		if err := s.markUsed(ctx, db, id, nil, now); err != nil {
			return err
		}
	}
	return nil
}

// ListQuery lists memories for the UI and the timeline.
type ListQuery struct {
	ProjectID string // "" = all
	Kind      string
	Limit     int       // default 50, max 200
	Before    time.Time // only older than this (paging)
	Since     time.Time // only newer than this
}

// List lists memories newest first, redacted again.
func (s *Store) List(ctx context.Context, q ListQuery) ([]Memory, error) {
	if q.Limit <= 0 {
		q.Limit = 50
	}
	q.Limit = min(q.Limit, 200)
	if q.Kind != "" && !ValidKind(q.Kind) {
		return nil, fmt.Errorf("%w: unknown kind %q", ErrBadInput, q.Kind)
	}
	db, done, err := s.conn()
	if err != nil {
		return nil, err
	}
	defer done()
	where, args := []string{"1=1"}, []any{}
	if q.ProjectID != "" {
		where, args = append(where, "project_id=?"), append(args, q.ProjectID)
	}
	if q.Kind != "" {
		where, args = append(where, "kind=?"), append(args, q.Kind)
	}
	if !q.Before.IsZero() {
		where, args = append(where, "created_at<?"), append(args, q.Before.UnixMilli())
	}
	if !q.Since.IsZero() {
		where, args = append(where, "created_at>=?"), append(args, q.Since.UnixMilli())
	}
	ms, err := s.queryMemories(ctx, db, `SELECT `+cols+` FROM memories WHERE `+strings.Join(where, " AND ")+
		` ORDER BY created_at DESC, seq DESC LIMIT ?`, append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	out := make([]Memory, 0, len(ms))
	for _, m := range ms {
		out = append(out, s.Clean(m))
	}
	return out, nil
}

// Timeline is a project's memories, newest first, at most 50.
func (s *Store) Timeline(ctx context.Context, projectID string, limit int, since time.Time) ([]Memory, error) {
	if limit <= 0 || limit > TimelineMax {
		limit = TimelineMax
	}
	return s.List(ctx, ListQuery{ProjectID: projectID, Limit: limit, Since: since})
}

// Patch edits a memory (the user's way).
type Patch struct {
	Body   *string
	Kind   *string
	Pinned *bool
	Links  []string // added links
}

// Update edits a memory. The body is redacted again; the author becomes
// the editor.
func (s *Store) Update(ctx context.Context, id string, p Patch, author string) (Memory, error) {
	db, done, err := s.conn()
	if err != nil {
		return Memory{}, err
	}
	defer done()
	m, err := s.getLocked(ctx, db, id)
	if err != nil {
		return m, err
	}
	now := s.now()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	if p.Kind != nil {
		if !ValidKind(*p.Kind) || m.ProjectID == "" && *p.Kind != KindNote {
			return m, fmt.Errorf("%w: bad kind %q", ErrBadInput, *p.Kind)
		}
		m.Kind = *p.Kind
	}
	if p.Pinned != nil {
		m.Pinned = *p.Pinned
	}
	relink := false
	if p.Body != nil {
		body := strings.TrimSpace(*p.Body)
		if body == "" {
			return m, fmt.Errorf("%w: empty note", ErrBadInput)
		}
		if n := len([]rune(body)); n > s.lim.Body {
			return m, fmt.Errorf("%w: %d characters, the limit is %d", ErrTooLong, n, s.lim.Body)
		}
		sc := s.opt.Redactor.Scan(body)
		if sc.Removed*2 > len(body) {
			return m, ErrSecretDump
		}
		m.Body = strings.TrimSpace(sc.Text)
		var files []string
		for _, f := range extractFiles(m.Body) {
			if f, _ = s.opt.Redactor.Redact(f); !strings.Contains(f, "[redacted") {
				files = append(files, f)
			}
		}
		m.Files = dedupe(files, maxFiles)
		relink = true
	}
	if author != "" {
		m.Author = author
	}
	m.UpdatedAt = now
	if _, err := tx.ExecContext(ctx, `UPDATE memories SET kind=?, pinned=?, body=?, norm=?, files=?, author=?, updated_at=? WHERE id=?`,
		m.Kind, boolInt(m.Pinned), m.Body, normalize(m.Body), strings.Join(m.Files, "\n"), m.Author, now.UnixMilli(), id); err != nil {
		return m, err
	}
	if relink {
		if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE (a=? OR b=?) AND kind=?`, id, id, EdgeFile); err != nil {
			return m, err
		}
	}
	if relink || len(p.Links) > 0 {
		// connect also redoes the time and error edges; they are upserts.
		saved := m.CreatedAt
		if err := s.connect(ctx, tx, m, p.Links, now); err != nil {
			return m, err
		}
		m.CreatedAt = saved
	}
	if err := tx.Commit(); err != nil {
		return m, err
	}
	if relink {
		// The old text must not stay in the index or the log.
		_ = s.scrub(ctx, db)
	}
	s.audit(ctx, AuditEntry{Actor: m.Author, Action: "memory.update", Target: m.ProjectName, Detail: m.ID})
	s.publish(Change{ProjectID: m.ProjectID, Change: "updated", ID: m.ID})
	return s.Clean(m), nil
}
