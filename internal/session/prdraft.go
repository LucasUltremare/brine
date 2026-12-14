package session

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/store"
)

// PRDraft is a suggested title and body for a pull request from a session.
type PRDraft struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

const (
	prTitleMax = 120
	prBodyMax  = 4000
	prSep      = "\x1e"
)

// prDraftScript runs in the session's own container (never host git in a
// session clone): one record per commit since the branch left the project,
// oldest first, as "subject<RS>body<RS>".
const prDraftScript = `cd /workspace 2>/dev/null || exit 0
base=$(git merge-base HEAD host/HEAD 2>/dev/null || git rev-parse -q --verify HEAD 2>/dev/null) || exit 0
git log --reverse --max-count=50 --format='%s%x1e%b%x1e%x1f' "$base..HEAD" 2>/dev/null
`

// parsePRDraft builds the draft from the script's output. That text was
// written by whatever ran in the container, so it is cut down to printable
// text of a bounded size; the user reads and edits it before it goes anywhere.
func parsePRDraft(out, branch string) PRDraft {
	type commit struct{ subject, body string }
	var cs []commit
	for _, rec := range strings.Split(out, "\x1f") {
		parts := strings.Split(rec, prSep)
		if len(parts) < 2 {
			continue
		}
		s := printable(parts[0], 200)
		if s == "" {
			continue
		}
		cs = append(cs, commit{s, cleanBody(parts[1])})
	}
	var d PRDraft
	switch len(cs) {
	case 0:
		d.Title = printable(strings.NewReplacer("brine/", "", "-", " ", "_", " ").Replace(branch), prTitleMax)
	case 1:
		d.Title, d.Body = printable(cs[0].subject, prTitleMax), cs[0].body
	default:
		d.Title = printable(cs[0].subject, prTitleMax)
		var b strings.Builder
		for _, c := range cs {
			fmt.Fprintf(&b, "- %s\n", c.subject)
		}
		d.Body = b.String()
	}
	if len(d.Body) > prBodyMax {
		d.Body = strings.TrimSpace(d.Body[:prBodyMax])
	}
	return d
}

// cleanBody keeps newlines and tabs but drops other control characters.
func cleanBody(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == '\r':
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// PRDraft suggests a pull request title and body from the session's commits.
// A session that is not running, or has no commits, gets one from its branch.
func (m *Manager) PRDraft(ctx context.Context, idOrName string) (PRDraft, error) {
	x, err := m.st.Session(ctx, idOrName)
	if err != nil {
		return PRDraft{}, err
	}
	if x.Status != store.StatusRunning {
		return parsePRDraft("", x.Branch), nil
	}
	r, err := m.be.Exec(ctx, x.ContainerName, []string{"sh", "-c", prDraftScript}, env.ExecOpts{Timeout: 20 * time.Second})
	if err != nil {
		return PRDraft{}, err
	}
	return parsePRDraft(string(r.Stdout), x.Branch), nil
}

func prKey(id string) string { return "pr_url:" + id }

// PRURL is the pull request opened from a session ("" when none).
func (m *Manager) PRURL(ctx context.Context, id string) string {
	v, _, _ := m.st.Setting(ctx, prKey(id))
	return v
}

// SetPRURL remembers the pull request opened from a session.
func (m *Manager) SetPRURL(ctx context.Context, id, url string) error {
	return m.st.SetSetting(ctx, prKey(id), url)
}
