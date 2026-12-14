package memory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/redact"
	fs "github.com/LucasUltremare/brine/internal/redact/fakesecret"
)

type recorder struct {
	mu     sync.Mutex
	audit  []AuditEntry
	events []string
}

func (r *recorder) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return fmt.Sprintf("%+v %v", r.audit, r.events)
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }

func openTest(t *testing.T, lim Limits, known ...string) (*Store, *recorder, *clock) {
	t.Helper()
	rec := &recorder{}
	clk := &clock{t: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	s, err := Open(filepath.Join(t.TempDir(), "memory.db"), Options{
		Redactor: redact.New(known...),
		Audit: func(_ context.Context, e AuditEntry) {
			rec.mu.Lock()
			rec.audit = append(rec.audit, e)
			rec.mu.Unlock()
		},
		Publish: func(typ string, d any) {
			rec.mu.Lock()
			rec.events = append(rec.events, fmt.Sprintf("%s %+v", typ, d))
			rec.mu.Unlock()
		},
		Now:    clk.now,
		Limits: lim,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, rec, clk
}

func write(t *testing.T, s *Store, req WriteRequest) Memory {
	t.Helper()
	if req.Author == "" {
		req.Author = "agent:claude"
	}
	if req.ProjectName == "" {
		req.ProjectName = req.ProjectID
	}
	res, err := s.Write(context.Background(), req)
	if err != nil {
		t.Fatalf("write %q: %v", req.Body, err)
	}
	return res.Memory
}

// raw is every byte of the memory file and its log.
func raw(t *testing.T, s *Store) []byte {
	t.Helper()
	var all []byte
	for _, p := range []string{s.path, s.path + "-wal"} {
		b, err := os.ReadFile(p)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		all = append(all, b...)
	}
	return all
}

func TestMigrations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "memory.db")
	s, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != SchemaVersion {
		t.Fatalf("user_version %d, %v", v, err)
	}
	var sd int
	if err := s.db.QueryRow(`PRAGMA secure_delete`).Scan(&sd); err != nil || sd != 1 {
		t.Fatalf("secure_delete = %d, %v", sd, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", fi.Mode(), err)
	}
	s.Close()
	// Again: nothing to do.
	s, err = Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	// A newer file is refused.
	if _, err := s.db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(path, Options{}); !errors.Is(err, ErrNewer) {
		t.Fatalf("newer file: %v", err)
	}
	// Nothing else was created next to it.
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), "memory.db") {
			t.Fatalf("unexpected file %s", e.Name())
		}
	}
}

func TestWriteValidates(t *testing.T) {
	s, _, _ := openTest(t, Limits{Body: 50})
	ctx := context.Background()
	for _, req := range []WriteRequest{
		{ProjectID: "p1", Kind: "rumor", Body: "x", Author: "user"},
		{Kind: KindFix, Body: "a fix needs a project", Author: "user"},
		{ProjectID: "p1", Body: "   ", Author: "user"},
		{ProjectID: "p1", Body: "no author"},
	} {
		if _, err := s.Write(ctx, req); !errors.Is(err, ErrBadInput) {
			t.Errorf("%+v: %v", req, err)
		}
	}
	long := strings.Repeat("word ", 20)
	if _, err := s.Write(ctx, WriteRequest{ProjectID: "p1", Body: long, Author: "agent:codex"}); !errors.Is(err, ErrTooLong) {
		t.Fatalf("too long: %v", err)
	}
	res, err := s.Write(ctx, WriteRequest{ProjectID: "p1", Kind: KindTask, Body: long, Author: AuthorTask, Cut: true})
	if err != nil || len([]rune(res.Memory.Body)) > 50 {
		t.Fatalf("cut: %v %q", err, res.Memory.Body)
	}
	// A global note is fine.
	if _, err := s.Write(ctx, WriteRequest{Body: "Ask Sam before touching the billing export.", Author: "user"}); err != nil {
		t.Fatal(err)
	}
}

// A secret seen in a terminal and copied into a note is not in the file,
// its log, its index, the audit log or any event.
func TestSecretsNeverStored(t *testing.T) {
	vaultValue := fs.Body(100, 24)
	s, rec, _ := openTest(t, Limits{}, vaultValue)
	var secrets []string
	for _, v := range fs.Tokens() {
		secrets = append(secrets, v)
	}
	envVal := fs.Body(101, 16)
	pass := fs.Body(102, 12)
	bearer := fs.Body(103, 40)
	secrets = append(secrets, vaultValue, envVal, pass, bearer, fs.Body(16, 64))

	var notes []string
	for name, v := range fs.Tokens() {
		notes = append(notes, "The "+name+" key "+v+" was printed by the deploy script in the terminal output of the staging job; rotate it today and tell the team in the channel so nobody keeps using it.")
	}
	notes = append(notes,
		"Copied from .env, the build needs:\nDATABASE_URL="+envVal+"\nREGION=eu-west-1\nDEBUG=1\nand nothing else.",
		"The staging deploy uses vault value "+vaultValue+" in the header, see deploy/staging.sh.",
		"DB login fails unless "+fs.URLWithPassword(pass)+" is used in config/db.yaml.",
		"The API smoke test is "+fs.Curl(bearer)+" and it must return 200.",
		"Deploy key for the mirror, which the release job uses to push tags to the read-only mirror on the build host; "+
			"it was pasted in the terminal while debugging the release job, and the job now reads it from the vault instead of the repository. "+
			"Keep the mirror read-only and never commit the key again:\n"+fs.PrivateKey()+"\nthe mirror is read-only.",
	)
	for i, n := range notes {
		res, err := s.Write(context.Background(), WriteRequest{ProjectID: "p1", ProjectName: "api", Kind: KindFact, Body: n,
			Author: "agent:claude", SessionID: fmt.Sprintf("s%d", i), SessionName: "auth-fix", Error: "error: " + n})
		if err != nil {
			t.Fatalf("note %d: %v", i, err)
		}
		if res.Redacted == 0 {
			t.Fatalf("note %d: nothing redacted: %q", i, res.Memory.Body)
		}
	}
	// Search and list still work and show markers.
	hits, err := s.Search(context.Background(), Query{Text: "deploy", ProjectID: "p1"})
	if err != nil || len(hits) == 0 {
		t.Fatalf("search: %v %v", hits, err)
	}
	b := raw(t, s)
	lower := bytes.ToLower(b)
	logs := rec.text()
	for _, sec := range secrets {
		if bytes.Contains(b, []byte(sec)) || bytes.Contains(lower, []byte(strings.ToLower(sec))) {
			t.Errorf("secret %.6s… is in the memory file", sec)
		}
		if strings.Contains(logs, sec) {
			t.Errorf("secret %.6s… is in the audit log or events", sec)
		}
	}
	// Audit entries and events never carry note text.
	if strings.Contains(logs, "deploy") || strings.Contains(logs, "rotate") {
		t.Errorf("note text in the audit log or events: %s", logs)
	}
}

func TestSecretDumpRefused(t *testing.T) {
	s, _, _ := openTest(t, Limits{})
	dump := fs.GitHubToken() + "\n" + fs.StripeLive() + "\n" + fs.JWT() + " ok"
	if _, err := s.Write(context.Background(), WriteRequest{ProjectID: "p1", Body: dump, Author: "agent:codex"}); !errors.Is(err, ErrSecretDump) {
		t.Fatalf("got %v", err)
	}
}

func TestReadTimeRedaction(t *testing.T) {
	s, _, _ := openTest(t, Limits{})
	later := fs.Body(110, 20)
	m := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindFact, Body: "staging uses " + later + " for now"})
	// The value becomes a vault secret after the note was written.
	s.Redactor().SetKnown([]string{later})
	d, err := s.Related(context.Background(), m.ID, "", false)
	if err != nil || strings.Contains(d.Memory.Body, later) {
		t.Fatalf("related: %v %q", err, d.Memory.Body)
	}
	hits, _ := s.Search(context.Background(), Query{Text: "staging"})
	if len(hits) != 1 || strings.Contains(hits[0].Body, later) {
		t.Fatalf("search: %+v", hits)
	}
	ms, _ := s.List(context.Background(), ListQuery{})
	if len(ms) != 1 || strings.Contains(ms[0].Body, later) {
		t.Fatalf("list: %+v", ms)
	}
}

func TestErrorSig(t *testing.T) {
	same := []string{
		"/home/ana/src/api/internal/auth/login.go:42:7: undefined: sessionStore",
		"C:\\Users\\bo\\work\\api\\internal\\auth\\login.go:118:2: undefined: sessionStore",
		"# build\n./internal/auth/login.go:9:15: undefined: sessionStore\nmore",
	}
	want := ErrorSig(same[0])
	if want == "" || !strings.Contains(want, "undefined: sessionstore") {
		t.Fatalf("sig %q", want)
	}
	for _, e := range same[1:] {
		if got := ErrorSig(e); got != want {
			t.Errorf("ErrorSig(%q) = %q, want %q", e, got, want)
		}
	}
	a := ErrorSig("panic: runtime error: invalid memory address or nil pointer dereference [signal SIGSEGV: code=0x1 addr=0x0 pc=0x4a2b3c] after 12.5s in v1.4.2")
	b := ErrorSig("panic: runtime error: invalid memory address or nil pointer dereference [signal SIGSEGV: code=0x2 addr=0x18 pc=0x99ffe0] after 3ms in v1.5.0")
	if a != b {
		t.Errorf("hex, durations, versions: %q != %q", a, b)
	}
	if ErrorSig("undefined: sessionStore") == ErrorSig("undefined: userStore") {
		t.Error("two different errors gave one signature")
	}
	if ErrorSig("") != "" || LooksLikeError("what did we decide about auth") {
		t.Error("not an error")
	}
}

// Done when 1: a solved error is found again from another project.
func TestSameErrorAcrossProjects(t *testing.T) {
	s, _, clk := openTest(t, Limits{})
	fix := write(t, s, WriteRequest{ProjectID: "pA", ProjectName: "api", Kind: KindFix, SessionID: "sA", SessionName: "auth-fix",
		Body:  "Build failed with undefined: sessionStore after bumping authlib; pinned authlib to 1.4.",
		Error: "/home/ana/api/internal/auth/login.go:42:7: undefined: sessionStore"})
	write(t, s, WriteRequest{ProjectID: "pB", ProjectName: "web", Kind: KindNote, Body: "The web app has no auth yet."})
	clk.add(14 * 24 * time.Hour)
	hits, err := s.Search(context.Background(), Query{Text: "./internal/auth/login.go:9:3: undefined: sessionStore", ProjectID: "pB", CallerProject: "pB"})
	if err != nil {
		t.Fatal(err)
	}
	var got *Hit
	for i := range hits {
		if hits[i].ID == fix.ID {
			got = &hits[i]
		}
	}
	if got == nil {
		t.Fatalf("fix not found: %+v", hits)
	}
	if !got.OtherProject || !contains(got.Why, "same error") || got.SessionID != "sA" || got.SessionName != "auth-fix" {
		t.Fatalf("hit %+v", got)
	}
	// Two memories with the same error are connected, across projects.
	other := write(t, s, WriteRequest{ProjectID: "pB", Kind: KindFix, Body: "Same build error here, same pin fixed it.",
		Error: "login.go:1:1: undefined: sessionStore"})
	d, err := s.Related(context.Background(), other.ID, "", true)
	if err != nil || len(d.Connected) == 0 || d.Connected[0].ID != fix.ID || d.Connected[0].Why != "same error" {
		t.Fatalf("related %+v %v", d, err)
	}
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func TestEdges(t *testing.T) {
	s, _, clk := openTest(t, Limits{})
	ctx := context.Background()
	a := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindFact, Body: "internal/auth/login.go keeps sessions in cookies."})
	clk.add(2 * time.Hour)
	b := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindFix, Body: "Fixed the cookie flag in internal/auth/login.go:30."})
	if len(b.Files) != 1 || b.Files[0] != "internal/auth/login.go" {
		t.Fatalf("files %v", b.Files)
	}
	d, _ := s.Related(ctx, b.ID, "", false)
	if len(d.Connected) != 1 || d.Connected[0].ID != a.ID || d.Connected[0].Why != "same file: internal/auth/login.go" {
		t.Fatalf("file edge: %+v", d.Connected)
	}
	// Time edges: at most the 3 nearest within 30 minutes.
	clk.add(5 * time.Hour)
	var burst []Memory
	for i := range 5 {
		burst = append(burst, write(t, s, WriteRequest{ProjectID: "p1", Kind: KindNote, Body: fmt.Sprintf("step %d of the migration", i)}))
		clk.add(time.Minute)
	}
	es, _ := s.edgesOf(ctx, s.db, burst[4].ID)
	if len(es) != 3 {
		t.Fatalf("time edges %+v", es)
	}
	// Explicit links; unknown ids are refused.
	l := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindDecision, Body: "Keep cookies.", Links: []string{a.ID}})
	d, _ = s.Related(ctx, l.ID, "", false)
	if !hasConn(d, a.ID, "linked") {
		t.Fatalf("link: %+v", d.Connected)
	}
	if _, err := s.Write(ctx, WriteRequest{ProjectID: "p1", Body: "x y z", Author: "user", Links: []string{"m-nope"}}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("unknown link: %v", err)
	}
	// Another project's same file is not connected.
	c := write(t, s, WriteRequest{ProjectID: "p2", Kind: KindFact, Body: "internal/auth/login.go is generated here."})
	if es, _ := s.edgesOf(ctx, s.db, c.ID); len(es) != 0 {
		t.Fatalf("cross-project file edge: %+v", es)
	}
}

func hasConn(d Detail, id, why string) bool {
	for _, c := range d.Connected {
		if c.ID == id && c.Why == why {
			return true
		}
	}
	return false
}

func TestEdgeCap(t *testing.T) {
	s, _, clk := openTest(t, Limits{EdgesPerItem: 4})
	var ids []string
	for i := range 8 {
		ids = append(ids, write(t, s, WriteRequest{ProjectID: "p1", Kind: KindFact, Body: fmt.Sprintf("fact %d about cmd/app/main.go", i)}).ID)
		clk.add(time.Hour)
	}
	for _, id := range ids {
		if es, _ := s.edgesOf(context.Background(), s.db, id); len(es) > 4 {
			t.Fatalf("%s has %d edges", id, len(es))
		}
	}
}

func TestDecayAndUse(t *testing.T) {
	now := time.Now()
	if got := strength(0.6, now.Add(-90*24*time.Hour), now, false); got < 0.299 || got > 0.301 {
		t.Fatalf("half life: %v", got)
	}
	if got := strength(0.6, now.Add(-900*24*time.Hour), now, true); got != 0.6 {
		t.Fatalf("pinned decayed: %v", got)
	}
	s, _, clk := openTest(t, Limits{})
	a := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindFact, Body: "The db service must be up for integration tests."})
	b := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindFact, Body: "Integration tests run with make it."})
	clk.add(time.Hour)
	before, _ := s.edgesOf(context.Background(), s.db, a.ID)
	if _, err := s.Related(context.Background(), a.ID, "", true); err != nil {
		t.Fatal(err)
	}
	after, _ := s.edgesOf(context.Background(), s.db, a.ID)
	if len(before) != 1 || after[0].Weight <= before[0].Weight || !after[0].UpdatedAt.After(before[0].UpdatedAt) {
		t.Fatalf("use did not strengthen: %+v -> %+v", before, after)
	}
	m, _ := s.Get(context.Background(), a.ID)
	if m.UseCount != 1 || !m.LastUsedAt.Equal(clk.t.Truncate(time.Millisecond)) {
		t.Fatalf("use not recorded: %+v", m)
	}
	_ = b
}

// Done when 2: a decision is found with its source, above unrelated ones,
// and the caller's own project ranks first.
func TestRanking(t *testing.T) {
	s, _, clk := openTest(t, Limits{})
	ctx := context.Background()
	write(t, s, WriteRequest{ProjectID: "pX", Kind: KindNote, Body: "The logo uses the brand blue."})
	write(t, s, WriteRequest{ProjectID: "pY", Kind: KindDecision, Body: "Auth: tokens in headers for the mobile API."})
	clk.add(time.Hour)
	dec := write(t, s, WriteRequest{ProjectID: "pX", Kind: KindDecision, SessionID: "s9", SessionName: "auth-design",
		Body: "Auth: sessions in cookies, not JWT, because we need revocation."})
	clk.add(time.Hour)
	write(t, s, WriteRequest{ProjectID: "pX", Kind: KindNote, Body: "Release notes go in CHANGELOG.md."})
	hits, err := s.Search(ctx, Query{Text: "what did we decide about auth", CallerProject: "pX"})
	if err != nil || len(hits) < 2 {
		t.Fatalf("%+v %v", hits, err)
	}
	if hits[0].ID != dec.ID || hits[0].SessionName != "auth-design" || hits[0].SessionID != "s9" {
		t.Fatalf("first hit %+v", hits[0])
	}
	if !hits[1].OtherProject {
		t.Fatalf("other project not flagged: %+v", hits[1])
	}
	// Limited to one project.
	hits, _ = s.Search(ctx, Query{Text: "auth", ProjectID: "pY"})
	if len(hits) != 1 || hits[0].ProjectID != "pY" {
		t.Fatalf("project filter: %+v", hits)
	}
	// Kind filter.
	hits, _ = s.Search(ctx, Query{Text: "auth logo release", Kind: KindNote})
	for _, h := range hits {
		if h.Kind != KindNote {
			t.Fatalf("kind filter: %+v", h)
		}
	}
}

func TestDuplicates(t *testing.T) {
	s, _, _ := openTest(t, Limits{})
	ctx := context.Background()
	a := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindFact, Body: "Tests need the db service."})
	res, err := s.Write(ctx, WriteRequest{ProjectID: "p1", Kind: KindFact, Body: "  tests need the DB service ", Author: "agent:gemini"})
	if err != nil || !res.Duplicate || res.Memory.ID != a.ID || res.Memory.UseCount != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	st, _ := s.Status(ctx)
	if st.Total != 1 {
		t.Fatalf("total %d", st.Total)
	}
}

func TestLimits(t *testing.T) {
	ctx := context.Background()
	t.Run("rate", func(t *testing.T) {
		s, _, clk := openTest(t, Limits{WritesPerHr: 3})
		for i := range 3 {
			write(t, s, WriteRequest{ProjectID: "p1", SessionID: "s1", Body: fmt.Sprintf("note %d", i)})
		}
		if _, err := s.Write(ctx, WriteRequest{ProjectID: "p1", SessionID: "s1", Author: "agent:claude", Body: "one more"}); !errors.Is(err, ErrRateLimit) {
			t.Fatalf("got %v", err)
		}
		// Another session, the user and an hour later are fine.
		write(t, s, WriteRequest{ProjectID: "p1", SessionID: "s2", Body: "other session"})
		write(t, s, WriteRequest{ProjectID: "p1", Author: AuthorUser, Body: "the user"})
		clk.add(61 * time.Minute)
		write(t, s, WriteRequest{ProjectID: "p1", SessionID: "s1", Body: "later"})
	})
	t.Run("project cap", func(t *testing.T) {
		s, rec, clk := openTest(t, Limits{PerProject: 3})
		pinned := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindFact, Author: AuthorUser, Pinned: true, Body: "pinned, oldest"})
		clk.add(time.Minute)
		dec := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindDecision, Body: "a decision, old"})
		clk.add(time.Minute)
		old := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindNote, Body: "an old note"})
		clk.add(time.Minute)
		res, err := s.Write(ctx, WriteRequest{ProjectID: "p1", Kind: KindNote, Author: "agent:codex", Body: "a new note"})
		if err != nil || res.Dropped != 1 {
			t.Fatalf("%+v %v", res, err)
		}
		for _, keep := range []string{pinned.ID, dec.ID, res.Memory.ID} {
			if _, err := s.Get(ctx, keep); err != nil {
				t.Fatalf("%s dropped", keep)
			}
		}
		if _, err := s.Get(ctx, old.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("the old note was kept")
		}
		if !strings.Contains(rec.text(), "dropped") {
			t.Fatal("no dropped event")
		}
	})
	t.Run("file size", func(t *testing.T) {
		s, _, _ := openTest(t, Limits{RefuseBytes: 1})
		if _, err := s.Write(ctx, WriteRequest{ProjectID: "p1", Author: AuthorUser, Body: "x"}); !errors.Is(err, ErrFull) {
			t.Fatalf("got %v", err)
		}
	})
}

// Done when 4: forgetting leaves no trace in the file or its log.
func TestForgetLeavesNoTrace(t *testing.T) {
	ctx := context.Background()
	markA1, markA2, markB := "zebracornalpha", "quokkaspiral", "narwhalbeacon"
	check := func(t *testing.T, s *Store, gone []string, kept []string) {
		t.Helper()
		b := raw(t, s)
		for _, g := range gone {
			if bytes.Contains(bytes.ToLower(b), []byte(g)) {
				t.Errorf("%s is still in the file", g)
			}
			var n int
			if err := s.db.QueryRow(`SELECT count(*) FROM memory_fts WHERE memory_fts MATCH ?`, g).Scan(&n); err != nil || n != 0 {
				t.Errorf("fts finds %s: %d %v", g, n, err)
			}
		}
		for _, k := range kept {
			if !bytes.Contains(bytes.ToLower(b), []byte(k)) {
				t.Errorf("%s was lost", k)
			}
		}
		if fi, err := os.Stat(s.path + "-wal"); err == nil && fi.Size() != 0 {
			t.Errorf("wal has %d bytes", fi.Size())
		}
		var ok string
		if err := s.db.QueryRow(`PRAGMA integrity_check`).Scan(&ok); err != nil || ok != "ok" {
			t.Errorf("integrity: %s %v", ok, err)
		}
	}
	seed := func(t *testing.T, s *Store) (Memory, Memory) {
		a1 := write(t, s, WriteRequest{ProjectID: "pA", Kind: KindFact, Body: "Project A uses " + markA1 + " in its build."})
		// One before a checkpoint, one after: both places bytes can sit.
		if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
			t.Fatal(err)
		}
		a2 := write(t, s, WriteRequest{ProjectID: "pA", Kind: KindFix, Body: "Project A fixed " + markA2 + " today.", Links: []string{a1.ID}})
		write(t, s, WriteRequest{ProjectID: "pB", Kind: KindFact, Body: "Project B uses " + markB + " everywhere."})
		return a1, a2
	}

	t.Run("project", func(t *testing.T) {
		s, rec, _ := openTest(t, Limits{})
		seed(t, s)
		n, err := s.ForgetProject(ctx, "pA", "user")
		if err != nil || n != 2 {
			t.Fatalf("%d %v", n, err)
		}
		check(t, s, []string{markA1, markA2}, []string{markB})
		if !strings.Contains(rec.text(), "memory.forget") || strings.Contains(rec.text(), markA1) {
			t.Fatalf("audit: %s", rec.text())
		}
		// It keeps working.
		write(t, s, WriteRequest{ProjectID: "pA", Kind: KindNote, Body: "after forgetting"})
	})
	t.Run("id", func(t *testing.T) {
		s, _, _ := openTest(t, Limits{})
		_, a2 := seed(t, s)
		if err := s.ForgetID(ctx, a2.ID, "agent:claude"); err != nil {
			t.Fatal(err)
		}
		check(t, s, []string{markA2}, []string{markA1, markB})
		var edges int
		s.db.QueryRow(`SELECT count(*) FROM edges WHERE a=? OR b=?`, a2.ID, a2.ID).Scan(&edges)
		if edges != 0 {
			t.Fatal("edges kept")
		}
		if err := s.ForgetID(ctx, a2.ID, "user"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("again: %v", err)
		}
	})
	t.Run("all", func(t *testing.T) {
		s, _, _ := openTest(t, Limits{})
		seed(t, s)
		n, err := s.ForgetAll(ctx, "user")
		if err != nil || n != 3 {
			t.Fatalf("%d %v", n, err)
		}
		check(t, s, []string{markA1, markA2, markB}, nil)
		write(t, s, WriteRequest{ProjectID: "pA", Kind: KindNote, Body: "a fresh start"})
	})
	t.Run("task", func(t *testing.T) {
		s, _, _ := openTest(t, Limits{})
		write(t, s, WriteRequest{ProjectID: "pA", Kind: KindTask, TaskID: "t-1", Author: AuthorTask, Body: "Added " + markA1 + " to login."})
		if n, err := s.ForgetTask(ctx, "t-1", "task"); err != nil || n != 1 {
			t.Fatalf("%d %v", n, err)
		}
		check(t, s, []string{markA1}, nil)
	})
}

func TestUpdate(t *testing.T) {
	s, _, _ := openTest(t, Limits{})
	ctx := context.Background()
	m := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindNote, Body: "first wording with oldmarkerword"})
	tok := fs.GitHubToken()
	body := "second wording, token " + tok + " in web/app.ts"
	pin := true
	kind := KindFact
	u, err := s.Update(ctx, m.ID, Patch{Body: &body, Pinned: &pin, Kind: &kind}, AuthorUser)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(u.Body, tok) || !u.Pinned || u.Kind != KindFact || u.Author != AuthorUser || len(u.Files) != 1 {
		t.Fatalf("%+v", u)
	}
	if b := raw(t, s); bytes.Contains(b, []byte(tok)) || bytes.Contains(b, []byte("oldmarkerword")) {
		t.Fatal("old or secret text in the file")
	}
}

func TestTaskMemoryUpdates(t *testing.T) {
	s, _, _ := openTest(t, Limits{})
	ctx := context.Background()
	a, err := s.Write(ctx, WriteRequest{ProjectID: "p1", Kind: KindTask, TaskID: "t-9", Author: AuthorTask, Body: "Added rate limiting."})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Write(ctx, WriteRequest{ProjectID: "p1", Kind: KindTask, TaskID: "t-9", Author: AuthorTask, Body: "Added rate limiting and tests."})
	if err != nil || !b.Updated || b.Memory.ID != a.Memory.ID || b.Memory.Body != "Added rate limiting and tests." {
		t.Fatalf("%+v %v", b, err)
	}
}

func TestBrief(t *testing.T) {
	s, rec, clk := openTest(t, Limits{})
	ctx := context.Background()
	if b, _ := s.MakeBrief(ctx, "p1"); b.Text != "" {
		t.Fatalf("empty project: %q", b.Text)
	}
	pin := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindFact, Author: AuthorUser, Pinned: true, Body: "Never push on Fridays."})
	for i := range 30 {
		clk.add(time.Hour)
		write(t, s, WriteRequest{ProjectID: "p1", Kind: KindNote, Body: fmt.Sprintf("note %d %s", i, strings.Repeat("long text ", 20))})
	}
	dec := write(t, s, WriteRequest{ProjectID: "p1", Kind: KindDecision, Body: "Use Postgres, not SQLite, for the API."})
	other := write(t, s, WriteRequest{ProjectID: "p2", Kind: KindDecision, Body: "Other project's decision."})
	b, err := s.UseBrief(ctx, "p1", "new-session")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Text) > BriefMaxChars || len(b.IDs) > BriefMaxItems || len(b.IDs) < 3 {
		t.Fatalf("%d chars, %d ids", len(b.Text), len(b.IDs))
	}
	if b.IDs[0] != pin.ID || b.IDs[1] != dec.ID || strings.Contains(b.Text, other.ID) || !strings.HasSuffix(b.Text, BriefFooter) {
		t.Fatalf("brief:\n%s", b.Text)
	}
	if !strings.HasPrefix(b.Text, "fact: Never push on Fridays. ("+pin.ID+")") {
		t.Fatalf("line format:\n%s", b.Text)
	}
	logs := rec.text()
	if !strings.Contains(logs, "memory.brief") || !strings.Contains(logs, dec.ID) || strings.Contains(logs, "Postgres") {
		t.Fatalf("audit: %s", logs)
	}
}

func TestTimeline(t *testing.T) {
	s, _, clk := openTest(t, Limits{})
	for i := range 60 {
		write(t, s, WriteRequest{ProjectID: "p1", Kind: KindNote, Author: AuthorUser, Body: fmt.Sprintf("entry %d", i)})
		clk.add(time.Minute)
	}
	ms, err := s.Timeline(context.Background(), "p1", 0, time.Time{})
	if err != nil || len(ms) != TimelineMax || ms[0].Body != "entry 59" {
		t.Fatalf("%d %v", len(ms), err)
	}
}

type settings map[string]string

func (s settings) Setting(_ context.Context, k string) (string, bool, error) {
	v, ok := s[k]
	return v, ok, nil
}

func TestSwitch(t *testing.T) {
	dir := t.TempDir()
	set := settings{}
	w := &Switch{Settings: set, Path: filepath.Join(dir, "memory.db")}
	ctx := context.Background()
	if st, err := w.Store(ctx); st != nil || err != nil || w.Enabled(ctx) || w.BriefOn(ctx, "p1") {
		t.Fatal("on by default")
	}
	if _, err := os.Stat(w.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("memory.db created while off")
	}
	var nilSwitch *Switch
	if nilSwitch.Enabled(ctx) {
		t.Fatal("nil switch on")
	}
	set[SettingEnabled] = "true"
	known := fs.Body(120, 16)
	w.Known = func(context.Context) []string { return []string{known} }
	st, err := w.Store(ctx)
	if err != nil || st == nil {
		t.Fatal(err)
	}
	if out, _ := st.Redactor().Redact("x " + known); strings.Contains(out, known) {
		t.Fatal("known values not loaded")
	}
	set[SettingBrief] = "true"
	set[SettingBriefProject+"p2"] = "false"
	if !w.BriefOn(ctx, "p1") || w.BriefOn(ctx, "p2") {
		t.Fatal("brief settings")
	}
	// Off again: the file stays, nothing is served.
	set[SettingEnabled] = "false"
	if st, _ := w.Store(ctx); st != nil {
		t.Fatal("served while off")
	}
	w.Close()
	if _, err := os.Stat(w.Path); err != nil {
		t.Fatal("file removed when turned off")
	}
}

// The memory package works offline: it imports nothing that could reach a
// network.
func TestNoNetwork(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range af.Imports {
			p := strings.Trim(im.Path.Value, `"`)
			if p == "net" || strings.HasPrefix(p, "net/") || strings.Contains(p, "websocket") || strings.Contains(p, "tailscale") {
				t.Errorf("%s imports %s", f, p)
			}
		}
	}
}
