package orch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// settingNotices holds what the agent must be told on its next tool call
// (JSON list of strings).
const settingNotices = "agent.notices"

const noticesMax = 10

// Undo puts a session's files back to the checkpoint taken before an
// automatic answer: it presses Escape (interrupting the CLI), restores the
// files inside the container, audits it and tells the agent. Only the latest
// answer in a running session can be undone. Commands that already ran are
// not undone.
func (o *Orchestrator) Undo(ctx context.Context, auditID int64, by string) (store.AuditEntry, error) {
	st := o.Gate.St
	e, err := st.AuditEntry(ctx, auditID)
	if err != nil {
		return e, err
	}
	conflict := func(msg string) error { return errors.Join(session.ErrConflict, errors.New(msg)) }
	ck, ok := session.ParseCheckpoint(e.Checkpoint)
	if e.Kind != store.KindAnswer || !ok {
		return e, conflict("this entry has nothing to undo: only automatic answers in Autopilot can be undone")
	}
	if last, err := st.LatestAnswer(ctx, e.SessionID); err != nil || last.ID != e.ID {
		return e, conflict("only the latest answer in a session can be undone: older ones would throw away later work")
	}
	if done, err := st.Undone(ctx, e.Checkpoint); err != nil {
		return e, err
	} else if done {
		return e, conflict("this answer was already undone")
	}
	x, err := o.M.Get(ctx, e.SessionID)
	if err != nil || x.Status != store.StatusRunning {
		return e, conflict("the session is not running")
	}
	u := store.AuditEntry{Actor: by, Action: "undo", Target: x.Name, Kind: store.KindUndo, Step: e.Step, SessionID: x.ID,
		Checkpoint: e.Checkpoint, Prompt: e.Prompt, Detail: "Files restored to before the answer"}
	err = o.M.SendInput(ctx, x.ID, "", []string{"Escape"}, false)
	if err == nil {
		err = o.M.RestoreCheckpoint(ctx, x.ID, ck)
	}
	if err != nil {
		u.Outcome = "failed: " + err.Error()
		o.Gate.Audit(ctx, u)
		return u, err
	}
	u.Outcome = "ok"
	o.Gate.Audit(ctx, u)
	what := ""
	if e.Prompt != "" {
		what = fmt.Sprintf(" to %q", e.Prompt)
	}
	o.Notify(ctx, fmt.Sprintf("The user undid your answer%s in session %s: its files are back to how they were before it, and the CLI was interrupted. Commands that already ran were not undone. Look at the session before going on.", what, x.Name))
	return u, nil
}

// Notify queues a message for the agent: the next tool call's result starts
// with it.
func (o *Orchestrator) Notify(ctx context.Context, msg string) {
	o.noticeMu.Lock()
	defer o.noticeMu.Unlock()
	list := o.readNotices(ctx)
	list = append(list, msg)
	if len(list) > noticesMax {
		list = list[len(list)-noticesMax:]
	}
	b, _ := json.Marshal(list)
	_ = o.Gate.St.SetSetting(ctx, settingNotices, string(b))
}

func (o *Orchestrator) readNotices(ctx context.Context) []string {
	v, _, _ := o.Gate.St.Setting(ctx, settingNotices)
	var list []string
	_ = json.Unmarshal([]byte(v), &list)
	return list
}

// takeNotices returns the queued messages and clears them.
func (o *Orchestrator) takeNotices(ctx context.Context) string {
	o.noticeMu.Lock()
	defer o.noticeMu.Unlock()
	list := o.readNotices(ctx)
	if len(list) == 0 {
		return ""
	}
	_ = o.Gate.St.SetSetting(ctx, settingNotices, "")
	return "Note from Brine: " + strings.Join(list, "\nNote from Brine: ") + "\n\n"
}
