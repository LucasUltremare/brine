package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestActivityAndAnswer(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 8)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Answer(ctx, x.ID, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("answer with nothing asked: %v", err)
	}
	now := strconv.FormatInt(time.Now().UnixMilli(), 10)
	writeAttn(t, m.activityFile(x.ID), "Bash\tnpm run migrate\x1b[2J\n")
	writeAttn(t, m.attentionFile(x.ID), "waiting "+now+"\n")
	m.pollAttention(ctx)
	vs, _ := m.List(ctx, false)
	if a := vs[0].Activity; a == nil || a.Tool != "Bash" || a.Detail != "npm run migrate[2J" {
		t.Fatalf("activity: %+v", vs[0].Activity)
	}

	sent := func(key string) bool {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		return slices.ContainsFunc(fb.execs, func(c []string) bool {
			return slices.Contains(c, "send") && slices.Contains(c, key)
		})
	}
	if err := m.Answer(ctx, x.Name, true); err != nil || !sent("Enter") {
		t.Fatalf("allow: %v %v", err, fb.execs)
	}
	if st, _ := m.Attention(x.ID); st != AttentionWorking {
		t.Fatalf("after allow: %q", st)
	}
	m.attn.set(x.ID, attnEntry{state: AttentionWaiting, at: time.Now()})
	if err := m.Answer(ctx, x.ID, false); err != nil || !sent("Escape") {
		t.Fatalf("deny: %v", err)
	}
	if st, _ := m.Attention(x.ID); st != AttentionDone {
		t.Fatalf("after deny: %q", st)
	}
	// Done hides the activity.
	vs, _ = m.List(ctx, false)
	if vs[0].Activity != nil {
		t.Fatalf("done still shows %+v", vs[0].Activity)
	}
}

func TestReadActivityRejectsOddFiles(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "activity")
	writeAttn(t, p, strings.Repeat("x", 600))
	if a := readActivity(p); a.Tool != "" {
		t.Fatalf("too big accepted: %+v", a)
	}
	os.Remove(p)
	target := filepath.Join(dir, "target")
	os.WriteFile(target, []byte("Bash\tls\n"), 0o600)
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	if a := readActivity(p); a.Tool != "" {
		t.Fatalf("followed a link: %+v", a)
	}
	if got := printable("aé\x00b\tc"+strings.Repeat("z", 50), 10); got != "aéb czzzz" {
		t.Fatalf("printable: %q", got)
	}
}

func TestParseChanges(t *testing.T) {
	c := parseChanges("stat  6 files changed, 212 insertions(+), 48 deletions(-)\nuntracked 2\ncommits 3\n")
	if c != (Changes{Files: 6, Insertions: 212, Deletions: 48, Untracked: 2, Commits: 3}) {
		t.Fatalf("got %+v", c)
	}
	if c := parseChanges("stat  1 file changed, 1 deletion(-)\nuntracked        0\ncommits 0\n"); c != (Changes{Files: 1, Deletions: 1}) {
		t.Fatalf("singular: %+v", c)
	}
	if c := parseChanges("garbage\nstat\n"); c != (Changes{}) {
		t.Fatalf("garbage: %+v", c)
	}
}

func TestChangesCached(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 8)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		n := 0
		for _, c := range fb.execs {
			if len(c) > 3 && c[3] == changesScript {
				n++
			}
		}
		return n
	}
	for range 3 {
		if _, err := m.Changes(ctx, x.Name); err != nil {
			t.Fatal(err)
		}
	}
	if count() != 1 {
		t.Fatalf("ran %d times", count())
	}
}
