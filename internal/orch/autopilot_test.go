package orch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/paths"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

func TestCleanLine(t *testing.T) {
	for in, want := range map[string]string{
		"  Allow\tthis?\n":                  "Allow this?",
		"a\x1b[2Jb":                         "a[2Jb",
		"evil‮gnp.exe":                      "evilgnp.exe",
		"⁦x⁩ ‎ y":                           "x y",
		strings.Repeat("é", 130):            strings.Repeat("é", 120),
		"one\r\ntwo":                        "one two",
		"   ":                               "",
		"\x00\x07\x7f":                      "",
		"Bash · rm -rf ~/x\x1b]0;title\x07": "Bash · rm -rf ~/x]0;title",
	} {
		if got := cleanLine(in, 120); got != want {
			t.Errorf("cleanLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScreenPrompt(t *testing.T) {
	scr := "old output?\n" + strings.Repeat("filler\n", 30) +
		"╭──────────────────────────╮\n│ Bash command             │\n│   npm run migrate        │\n│ Do you want to proceed?  │\n│ ❯ 1. Yes                 │\n│   2. No                  │\n╰──────────────────────────╯\n\n"
	if got := screenPrompt(scr); got != "Do you want to proceed?" {
		t.Fatalf("got %q", got)
	}
	if got := screenPrompt("working\n> ready\n"); got != "ready" {
		t.Fatalf("no question: %q", got)
	}
	if got := screenPrompt(strings.Repeat("x", 300) + "?\n"); len([]rune(got)) != PromptMax {
		t.Fatalf("not capped: %d", len([]rune(got)))
	}
	if answerLabel("", []string{"Down", "Enter"}) != "Down Enter" || answerLabel("yes\x1b please", []string{"Enter"}) != "yes please" {
		t.Fatal("answerLabel")
	}
}

// waiting makes a session's CLI report that it waits on a prompt about tool
// and detail, as its hooks would.
func waiting(t *testing.T, r *rig, x store.Session, activity string, n int) {
	t.Helper()
	dir := filepath.Join(paths.SessionDir(r.data, x.ID), "home", ".brine")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(time.Duration(n) * time.Second)
	for name, body := range map[string]string{"activity": activity, "attention": "waiting " + strconv.FormatInt(time.Now().UnixMilli(), 10) + "\n"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, at, at)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.m.WatchAttention(ctx, 5*time.Millisecond)
	for i := 0; i < 400; i++ {
		if st, _ := r.m.Attention(x.ID); st == session.AttentionWaiting {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the session never waited")
}

func auditOf(t *testing.T, r *rig, action string) []store.AuditEntry {
	t.Helper()
	all, err := r.st.Audit(context.Background(), 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.AuditEntry
	for _, e := range all {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

func TestPlanToolsAndModes(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	ext := r.tok.External(ctx)
	g := r.o.Gate
	plan := map[string]any{"title": "Billing revamp", "steps": []map[string]any{
		{"text": "Map the billing routes"}, {"text": "Webhook‮ for invoice.paid", "session": "api-1", "state": "doing"},
	}}

	if text, isErr := callTool(t, r, ext, "get_plan", nil); isErr || !strings.Contains(text, `"plan": null`) {
		t.Fatalf("no plan: %s", text)
	}
	// Ask me and Assist: replacing the plan waits for the user.
	askPlan := map[string]any{"title": "Asked", "steps": []map[string]any{{"text": "Map the billing routes"}}}
	for _, m := range []Mode{ModeAsk, ModeAssist} {
		g.SetMode(ctx, m, "user")
		args := plan
		if m == ModeAsk {
			args = askPlan
		}
		text, isErr := callTool(t, r, ext, "set_plan", args)
		if !isErr || !strings.Contains(text, "waiting for the user's approval") {
			t.Fatalf("%s: set_plan did not ask: %s", m, text)
		}
		pend, _ := r.st.Approvals(ctx, store.ApprovalPending, 10)
		if len(pend) != 1 || pend[0].Action != "set_plan" || !strings.Contains(pend[0].Summary, "1. Map the billing routes") ||
			strings.ContainsRune(pend[0].Summary, '‮') {
			t.Fatalf("%s: pending %+v", m, pend)
		}
		if p, _ := r.o.Plan(ctx); p != nil {
			t.Fatalf("%s: the plan changed before approval", m)
		}
		g.Decide(ctx, pend[0].ID, m == ModeAssist, "user")
	}
	// The approved one (Assist) goes through when asked again.
	if text, isErr := callTool(t, r, ext, "set_plan", plan); isErr {
		t.Fatalf("after approval: %s", text)
	}
	p, _ := r.o.Plan(ctx)
	if p == nil || p.Title != "Billing revamp" || len(p.Steps) != 2 || p.Steps[1].Text != "Webhook for invoice.paid" || p.Steps[1].State != store.StepDoing {
		t.Fatalf("plan: %+v", p)
	}

	// Autopilot: replaced without asking, and audited.
	g.SetMode(ctx, ModeAutopilot, "user")
	if text, isErr := callTool(t, r, ext, "set_plan", map[string]any{"title": "Next", "steps": []map[string]any{{"text": "One"}}}); isErr {
		t.Fatalf("autopilot set_plan: %s", text)
	}
	sets := auditOf(t, r, "set_plan")
	if len(sets) == 0 || sets[0].Outcome != "auto, ok" || sets[0].Kind != store.KindPlan {
		t.Fatalf("set_plan audit: %+v", sets)
	}
	if text, isErr := callTool(t, r, ext, "set_plan", map[string]any{"title": "", "steps": []map[string]any{}}); !isErr || !strings.Contains(text, "title") {
		t.Fatalf("empty plan: %s", text)
	}

	// Marking a step never asks, in any mode, and is audited.
	g.SetMode(ctx, ModeAsk, "user")
	if text, isErr := callTool(t, r, ext, "update_step", map[string]any{"step": 1, "state": "done", "note": "ok\x1b[2J"}); isErr || text != "Step 1 is done." {
		t.Fatalf("update_step in ask: %s", text)
	}
	ups := auditOf(t, r, "update_step")
	if len(ups) != 1 || ups[0].Step != 1 || ups[0].Kind != store.KindPlan || ups[0].Outcome != "ok" || ups[0].Detail != "done · ok[2J" {
		t.Fatalf("update_step audit: %+v", ups)
	}
	if text, isErr := callTool(t, r, ext, "update_step", map[string]any{"step": 7, "state": "done"}); !isErr {
		t.Fatalf("missing step: %s", text)
	}
	if text, isErr := callTool(t, r, ext, "update_step", map[string]any{"step": 1, "state": "finished"}); !isErr {
		t.Fatalf("bad state: %s", text)
	}
	if pend, _ := r.st.Approvals(ctx, store.ApprovalPending, 10); len(pend) != 0 {
		t.Fatalf("update_step asked: %+v", pend)
	}
	if text, _ := callTool(t, r, ext, "get_plan", nil); !strings.Contains(text, `"done": 1`) || !strings.Contains(text, `"mode": "ask"`) {
		t.Fatalf("get_plan: %s", text)
	}
}

func TestAnswersDigestAndUndo(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	ext := r.tok.External(ctx)
	g := r.o.Gate
	if text, isErr := callTool(t, r, ext, "create_session", map[string]any{"project": "api", "cli": "shell", "name": "w1", "step": 2}); isErr {
		t.Fatalf("create: %s", text)
	}
	x, _ := r.m.Get(ctx, "w1")
	checkpoints := func() int {
		r.fb.mu.Lock()
		defer r.fb.mu.Unlock()
		n := 0
		for _, e := range r.fb.execs {
			if len(e) > 4 && e[4] == "brine-checkpoint" {
				n++
			}
		}
		return n
	}

	// Input to a CLI that is not waiting is not an answer.
	callTool(t, r, ext, "send_input", map[string]any{"session": "w1", "text": "build it"})
	if a := auditOf(t, r, "send_input"); len(a) != 1 || a[0].Kind != "" {
		t.Fatalf("plain input: %+v", a)
	}

	// Assist: an answer is recorded, without a checkpoint.
	waiting(t, r, x, "Edit\tbilling.test.ts\x1b[2J‮\n", 1)
	if text, isErr := callTool(t, r, ext, "send_input", map[string]any{"session": "w1", "keys": []string{"Enter"}, "step": 4}); isErr {
		t.Fatalf("answer: %s", text)
	}
	a := auditOf(t, r, "send_input")[0]
	if a.Kind != store.KindAnswer || a.SessionID != x.ID || a.Prompt != "Edit · billing.test.ts[2J" || a.Answer != "Enter" || a.Step != 4 || a.Checkpoint != "" {
		t.Fatalf("assist answer: %+v", a)
	}
	if checkpoints() != 0 {
		t.Fatal("checkpoint in assist")
	}

	// Autopilot: a checkpoint is taken first.
	time.Sleep(5 * time.Millisecond)
	g.SetMode(ctx, ModeAutopilot, "user")
	if w := g.Window(ctx); w.Since.IsZero() || !w.Until.IsZero() {
		t.Fatalf("window: %+v", w)
	}
	waiting(t, r, x, "Bash\tnpm test\n", 2)
	callTool(t, r, ext, "send_input", map[string]any{"session": "w1", "text": "yes"})
	first := auditOf(t, r, "send_input")[0]
	if first.Checkpoint != strings.Repeat("c", 40)+":"+strings.Repeat("d", 40) || first.Answer != "yes" || checkpoints() != 1 {
		t.Fatalf("autopilot answer: %+v (%d checkpoints)", first, checkpoints())
	}
	waiting(t, r, x, "Bash\tnpm run migrate\n", 3)
	callTool(t, r, ext, "send_input", map[string]any{"session": "w1", "keys": []string{"Enter"}})
	latest := auditOf(t, r, "send_input")[0]
	if latest.Checkpoint == "" || latest.Prompt != "Bash · npm run migrate" {
		t.Fatalf("second answer: %+v", latest)
	}

	// The digest: answers in the window (the Assist one was before it), Undo
	// on the latest only.
	d, err := r.o.Digest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Running || d.Counts.Answered != 2 || d.Plan.Plan != nil {
		t.Fatalf("digest: %+v", d)
	}
	undo := map[int64]bool{}
	for _, e := range d.Activity {
		undo[e.ID] = e.Undo
	}
	if !undo[latest.ID] || undo[first.ID] || len(d.Activity) != 2 {
		t.Fatalf("undo offered: %v %+v", undo, d.Activity)
	}

	// Older answers, and entries that are not answers, cannot be undone.
	if _, err := r.o.Undo(ctx, first.ID, "user"); !errors.Is(err, session.ErrConflict) || !strings.Contains(err.Error(), "latest") {
		t.Fatalf("undo older: %v", err)
	}
	if _, err := r.o.Undo(ctx, a.ID, "user"); !errors.Is(err, session.ErrConflict) {
		t.Fatalf("undo without checkpoint: %v", err)
	}
	if _, err := r.o.Undo(ctx, 99999, "user"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("undo missing: %v", err)
	}

	before := len(r.fb.execs)
	u, err := r.o.Undo(ctx, latest.ID, "user (Laptop)")
	if err != nil {
		t.Fatal(err)
	}
	r.fb.mu.Lock()
	ran := r.fb.execs[before:]
	r.fb.mu.Unlock()
	if len(ran) != 2 || strings.Join(ran[0][1:], " ") != "brine-launch send --key Escape" ||
		ran[1][4] != "brine-restore" || ran[1][5] != "/workspace" || ran[1][6] != strings.Repeat("c", 40) || ran[1][7] != strings.Repeat("d", 40) {
		t.Fatalf("undo ran %v", ran)
	}
	if u.Kind != store.KindUndo || u.Outcome != "ok" || u.Actor != "user (Laptop)" || u.Target != "w1" {
		t.Fatalf("undo audit: %+v", u)
	}
	if _, err := r.o.Undo(ctx, latest.ID, "user"); !errors.Is(err, session.ErrConflict) || !strings.Contains(err.Error(), "already") {
		t.Fatalf("undo twice: %v", err)
	}
	d, _ = r.o.Digest(ctx)
	for _, e := range d.Activity {
		if e.ID == latest.ID && (!e.Undone || e.Undo) {
			t.Fatalf("after undo: %+v", e)
		}
	}

	// The agent hears about it on its next call, once.
	text, _ := callTool(t, r, ext, "list_sessions", nil)
	if !strings.HasPrefix(text, "Note from Brine: The user undid your answer to \"Bash · npm run migrate\" in session w1") {
		t.Fatalf("notice: %s", text)
	}
	if text, _ := callTool(t, r, ext, "list_sessions", nil); strings.Contains(text, "Note from Brine") {
		t.Fatalf("notice repeated: %s", text)
	}

	// Stopping Autopilot closes the window; the digest then covers a day.
	g.SetMode(ctx, ModeAssist, "user")
	if w := g.Window(ctx); w.Until.IsZero() {
		t.Fatalf("window not closed: %+v", w)
	}
	d, _ = r.o.Digest(ctx)
	if d.Running || d.LastRun == nil || d.LastRun.Until == nil || d.Counts.Answered != 3 {
		t.Fatalf("after stop: %+v", d)
	}
	// A stopped session offers no Undo.
	if _, err := r.m.Do(ctx, x.ID, session.Stop); err != nil {
		t.Fatal(err)
	}
	d, _ = r.o.Digest(ctx)
	for _, e := range d.Activity {
		if e.Undo {
			t.Fatalf("undo on a stopped session: %+v", e)
		}
	}
}
