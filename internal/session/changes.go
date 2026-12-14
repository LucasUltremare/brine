package session

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/store"
)

// Answer replies to the permission prompt a session waits on: allow picks
// the CLI's default choice (Enter: "Yes" in Claude Code, Codex and Gemini
// CLI), deny dismisses it (Escape).
func (m *Manager) Answer(ctx context.Context, idOrName string, allow bool) error {
	x, err := m.st.Session(ctx, idOrName)
	if err != nil {
		return err
	}
	if st, _ := m.Attention(x.ID); st != AttentionWaiting {
		return fmt.Errorf("%w: %s is not waiting for an answer", ErrConflict, x.Name)
	}
	key := "Escape"
	if allow {
		key = "Enter"
	}
	if err := m.SendInput(ctx, x.ID, "", []string{key}, false); err != nil {
		return err
	}
	if !allow {
		// Denied: the CLI is back at its prompt, waiting for the user's next word.
		e, _ := m.attn.get(x.ID)
		m.changeAttention(ctx, x, attnEntry{state: AttentionDone, at: time.Now(), mtime: e.mtime})
	}
	return nil
}

// Changes is what a session changed on its branch, against where it started.
type Changes struct {
	Files      int `json:"files"`
	Insertions int `json:"insertions"`
	Deletions  int `json:"deletions"`
	// Untracked counts new files git does not track yet.
	Untracked int `json:"untracked"`
	// Commits made on the session branch.
	Commits int `json:"commits"`
}

// changesScript runs in the session's own container (never host git in a
// session clone): the base is where the branch left the project's HEAD.
const changesScript = `cd /workspace 2>/dev/null || exit 0
base=$(git merge-base HEAD host/HEAD 2>/dev/null || git rev-parse -q --verify HEAD 2>/dev/null) || exit 0
echo "stat $(git diff --shortstat "$base" 2>/dev/null)"
echo "untracked $(git ls-files --others --exclude-standard 2>/dev/null | wc -l)"
echo "commits $(git rev-list --count "$base..HEAD" 2>/dev/null)"
`

var (
	statFilesRe = regexp.MustCompile(`(\d+) files? changed`)
	statInsRe   = regexp.MustCompile(`(\d+) insertions?\(\+\)`)
	statDelRe   = regexp.MustCompile(`(\d+) deletions?\(-\)`)
)

func parseChanges(out string) Changes {
	var c Changes
	num := func(re *regexp.Regexp, s string) int {
		if m := re.FindStringSubmatch(s); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n
		}
		return 0
	}
	for _, line := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(line), " ")
		v = strings.TrimSpace(v)
		switch k {
		case "stat":
			c.Files, c.Insertions, c.Deletions = num(statFilesRe, v), num(statInsRe, v), num(statDelRe, v)
		case "untracked":
			c.Untracked, _ = strconv.Atoi(v)
		case "commits":
			c.Commits, _ = strconv.Atoi(v)
		}
	}
	return c
}

type changesCache struct {
	mu sync.Mutex
	m  map[string]cachedChanges
}

type cachedChanges struct {
	c  Changes
	at time.Time
}

const changesFresh = 10 * time.Second

// Changes reports what a running session changed. It runs git in the
// session's container, so the answer is cached for a few seconds.
func (m *Manager) Changes(ctx context.Context, idOrName string) (Changes, error) {
	x, err := m.st.Session(ctx, idOrName)
	if err != nil {
		return Changes{}, err
	}
	if x.Status != store.StatusRunning {
		return Changes{}, fmt.Errorf("%w: session is %s", ErrConflict, x.Status)
	}
	m.changes.mu.Lock()
	if e, ok := m.changes.m[x.ID]; ok && time.Since(e.at) < changesFresh {
		m.changes.mu.Unlock()
		return e.c, nil
	}
	m.changes.mu.Unlock()
	r, err := m.be.Exec(ctx, x.ContainerName, []string{"sh", "-c", changesScript}, env.ExecOpts{Timeout: 20 * time.Second})
	if err != nil {
		return Changes{}, err
	}
	c := parseChanges(string(r.Stdout))
	m.changes.mu.Lock()
	if m.changes.m == nil {
		m.changes.m = map[string]cachedChanges{}
	}
	m.changes.m[x.ID] = cachedChanges{c: c, at: time.Now()}
	m.changes.mu.Unlock()
	return c, nil
}
