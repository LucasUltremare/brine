package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/LucasUltremare/brine/internal/memory"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// taskMemory connects finished tasks to memory (tasks.Memory). With memory
// off every method does nothing.
type taskMemory struct {
	sw  *memory.Switch
	m   *session.Manager
	log *slog.Logger
}

func (tm taskMemory) warn(msg string, err error, t store.Task) {
	if tm.log != nil {
		tm.log.Warn(msg, "task", t.ID, "err", err)
	}
}

// TaskReviewed writes (or, when the task comes back again, updates) a
// task memory from what exists: the title, the CLI's own summary and the
// files it changed. Brine summarizes nothing itself.
func (tm taskMemory) TaskReviewed(ctx context.Context, t store.Task, summary string) {
	st, err := tm.sw.Store(ctx)
	if err != nil || st == nil {
		if err != nil {
			tm.warn("memory: opening", err, t)
		}
		return
	}
	req := memory.WriteRequest{ProjectID: t.ProjectID, Kind: memory.KindTask, Author: memory.AuthorTask,
		SessionID: t.SessionID, TaskID: t.ID, Cut: true}
	if p, err := tm.m.Store().Project(ctx, t.ProjectID); err == nil {
		req.ProjectName = p.Name
	}
	if x, err := tm.m.Get(ctx, t.SessionID); err == nil {
		req.SessionName = x.Name
	}
	if d, err := tm.m.Diff(ctx, t.SessionID); err == nil {
		for _, f := range d.Files {
			req.Files = append(req.Files, f.Path)
		}
	}
	title := strings.TrimSpace(t.Title)
	req.Body = title
	if s := strings.TrimSpace(summary); s != "" {
		req.Body = title + "\n\n" + s
	}
	_, err = st.Write(ctx, req)
	if errors.Is(err, memory.ErrSecretDump) {
		// The summary was mostly secrets: keep the title only.
		req.Body = title
		_, err = st.Write(ctx, req)
	}
	if err != nil {
		tm.warn("memory: remembering a task", err, t)
	}
}

// TaskDiscarded forgets the task's memory: the work is not kept.
func (tm taskMemory) TaskDiscarded(ctx context.Context, t store.Task) {
	st, err := tm.sw.Store(ctx)
	if err != nil || st == nil {
		return
	}
	if _, err := st.ForgetTask(ctx, t.ID, memory.AuthorTask); err != nil {
		tm.warn("memory: forgetting a task", err, t)
	}
}

// TaskBrief is the project's brief when the brief is on for it.
func (tm taskMemory) TaskBrief(ctx context.Context, t store.Task, sessionID string) string {
	if !tm.sw.BriefOn(ctx, t.ProjectID) {
		return ""
	}
	st, err := tm.sw.Store(ctx)
	if err != nil || st == nil {
		return ""
	}
	name := sessionID
	if x, err := tm.m.Get(ctx, sessionID); err == nil {
		name = x.Name
	}
	b, err := st.UseBrief(ctx, t.ProjectID, name)
	if err != nil {
		tm.warn("memory: the brief", err, t)
		return ""
	}
	return b.Text
}
