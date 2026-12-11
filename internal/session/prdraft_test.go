package session

import (
	"context"
	"strings"
	"testing"
)

func TestParsePRDraft(t *testing.T) {
	rs := func(subject, body string) string { return subject + "\x1e" + body + "\x1e\x1f\n" }

	d := parsePRDraft(rs("Fix flaky replay test", "Uses fake timers.\n\nCloses #4"), "brine/api-2")
	if d.Title != "Fix flaky replay test" || d.Body != "Uses fake timers.\n\nCloses #4" {
		t.Fatalf("one commit: %+v", d)
	}
	d = parsePRDraft(rs("First", "")+rs("Second", "ignored"), "brine/api-2")
	if d.Title != "First" || d.Body != "- First\n- Second\n" {
		t.Fatalf("two commits: %+v", d)
	}
	d = parsePRDraft("", "brine/fix-billing_replay")
	if d.Title != "fix billing replay" || d.Body != "" {
		t.Fatalf("no commits: %+v", d)
	}
	// Text from the container: control characters go, sizes are bounded.
	d = parsePRDraft(rs("Hi\x1b[2J there\r\n", "a\x1b]0;x\x07b\r\n"+strings.Repeat("x", 9000)), "b")
	if strings.ContainsAny(d.Title, "\x1b\r\n") || strings.ContainsAny(d.Body, "\x1b\x07\r") {
		t.Fatalf("control characters kept: %q %q", d.Title, d.Body)
	}
	if len(d.Body) > prBodyMax {
		t.Fatalf("body %d bytes", len(d.Body))
	}
	d = parsePRDraft(rs(strings.Repeat("t", 500), ""), "b")
	if len(d.Title) > prTitleMax {
		t.Fatalf("title %d bytes", len(d.Title))
	}
}

func TestPRDraftAndURL(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 8)
	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	if u := m.PRURL(ctx, x.ID); u != "" {
		t.Fatalf("url before: %q", u)
	}
	if err := m.SetPRURL(ctx, x.ID, "https://github.com/o/r/pull/7"); err != nil {
		t.Fatal(err)
	}
	if u := m.PRURL(ctx, x.ID); u != "https://github.com/o/r/pull/7" {
		t.Fatalf("url: %q", u)
	}
	// The draft is asked of the session's own container, never host git.
	d, err := m.PRDraft(ctx, x.Name)
	if err != nil || d.Title != "api 1" {
		t.Fatalf("draft: %+v %v", d, err)
	}
	fb.mu.Lock()
	defer fb.mu.Unlock()
	if len(fb.execs) == 0 || !strings.Contains(strings.Join(fb.execs[len(fb.execs)-1], " "), "git log") {
		t.Fatalf("no git log in the container: %v", fb.execs)
	}
}
