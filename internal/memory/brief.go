package memory

import (
	"context"
	"sort"
	"strings"
)

// BriefFooter ends every brief.
const BriefFooter = "Use memory_search for more."

// Brief is what a new session of a project is told: its pinned memories,
// its latest decisions, then the strongest others, one line each, at most
// 1500 characters and 12 memories. Only that project's memories, redacted
// again. Empty when the project has none.
type Brief struct {
	Text string   `json:"text"`
	IDs  []string `json:"ids"`
}

// MakeBrief builds a project's brief. It does not count as a use; see
// UseBrief.
func (s *Store) MakeBrief(ctx context.Context, projectID string) (Brief, error) {
	var b Brief
	if projectID == "" {
		return b, nil
	}
	db, done, err := s.conn()
	if err != nil {
		return b, err
	}
	pinned, err := s.queryMemories(ctx, db, `SELECT `+cols+` FROM memories WHERE project_id=? AND pinned=1 ORDER BY updated_at DESC LIMIT ?`, projectID, BriefMaxItems)
	if err == nil {
		var dec, rest []Memory
		dec, err = s.queryMemories(ctx, db, `SELECT `+cols+` FROM memories WHERE project_id=? AND pinned=0 AND kind=? ORDER BY created_at DESC LIMIT ?`, projectID, KindDecision, BriefMaxItems)
		if err == nil {
			rest, err = s.queryMemories(ctx, db, `SELECT `+cols+` FROM memories WHERE project_id=? AND pinned=0 AND kind!=? ORDER BY created_at DESC LIMIT 200`, projectID, KindDecision)
		}
		if err == nil {
			now := s.now()
			// The strongest others: recency and use.
			sortBy(rest, func(m Memory) float64 { return strength(1, lastTouch(m), now, false)*0.7 + useScore(m.UseCount)*0.3 })
			pinned = append(append(pinned, dec...), rest...)
		}
	}
	done()
	if err != nil {
		return b, err
	}
	var lines []string
	size := len(BriefFooter)
	for _, m := range pinned {
		if len(lines) == BriefMaxItems {
			break
		}
		m = s.Clean(m)
		line := m.Kind + ": " + cut(strings.Join(strings.Fields(m.Body), " "), briefLineChars) + " (" + m.ID + ")"
		if size+len(line)+1 > BriefMaxChars {
			break
		}
		size += len(line) + 1
		lines = append(lines, line)
		b.IDs = append(b.IDs, m.ID)
	}
	if len(lines) == 0 {
		return Brief{}, nil
	}
	b.Text = strings.Join(lines, "\n") + "\n" + BriefFooter
	return b, nil
}

// UseBrief builds the brief for a session that is starting, counts it as a
// use and records which memories were sent (ids, never text).
func (s *Store) UseBrief(ctx context.Context, projectID, session string) (Brief, error) {
	b, err := s.MakeBrief(ctx, projectID)
	if err != nil || len(b.IDs) == 0 {
		return b, err
	}
	_ = s.MarkUsed(ctx, b.IDs...)
	s.audit(ctx, AuditEntry{Actor: "brine", Action: "memory.brief", Target: session, Detail: strings.Join(b.IDs, " ")})
	return b, nil
}

func sortBy(ms []Memory, key func(Memory) float64) {
	sort.SliceStable(ms, func(i, j int) bool { return key(ms[i]) > key(ms[j]) })
}
