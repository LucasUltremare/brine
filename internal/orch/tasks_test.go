package orch

import (
	"context"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/store"
)

// storeQueue queues tasks straight into the store.
type storeQueue struct{ st *store.Store }

func (q storeQueue) QueueTask(ctx context.Context, r TaskRequest) (store.Task, error) {
	p, err := q.st.Project(ctx, r.Project)
	if err != nil {
		return store.Task{}, err
	}
	if r.CLI == "" {
		r.CLI = "claude"
	}
	return q.st.AddTask(ctx, store.Task{ProjectID: p.ID, Prompt: r.Prompt, CLI: r.CLI, TimeoutMin: r.TimeoutMin})
}

func (q storeQueue) ListTasks(ctx context.Context) ([]store.Task, error) { return q.st.Tasks(ctx) }

func hasTool(o *Orchestrator, name string) bool {
	for _, t := range o.Tools() {
		if t.Name == name {
			return true
		}
	}
	return false
}

func TestTaskTools(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	ext := r.tok.External(ctx)
	if hasTool(r.o, "queue_task") || hasTool(r.o, "list_tasks") {
		t.Fatal("task tools shown without a scheduler")
	}
	r.o.Tasks = storeQueue{r.st}
	if !hasTool(r.o, "queue_task") || !hasTool(r.o, "list_tasks") {
		t.Fatal("task tools missing")
	}

	text, isErr := callTool(t, r, ext, "queue_task", map[string]any{"project": "api", "prompt": "Add a health check\nat /healthz"})
	if isErr || !strings.Contains(text, "Queued task t-") || !strings.Contains(text, "Add a health check") {
		t.Fatalf("queue: %v %s", isErr, text)
	}
	log, _ := r.st.Audit(ctx, 0, 1)
	if len(log) != 1 || log[0].Action != "queue_task" || !strings.HasSuffix(log[0].Outcome, "ok") {
		t.Fatalf("audit: %+v", log)
	}
	text, isErr = callTool(t, r, ext, "list_tasks", nil)
	if isErr || !strings.Contains(text, `"status": "queued"`) || !strings.Contains(text, `"project": "api"`) || strings.Contains(text, "/healthz") {
		t.Fatalf("list: %s", text)
	}
	if _, isErr := callTool(t, r, ext, "queue_task", map[string]any{"project": "api", "prompt": "x", "bogus": 1}); !isErr {
		t.Fatal("unknown argument accepted")
	}

	// The project's rule goes through the gate: Never refuses, Ask waits.
	p, _ := r.st.Project(ctx, "api")
	_ = r.o.Gate.SetProjectRule(ctx, p.ID, "api", ProjectRule{Sessions: AccessNever}, "user")
	if text, isErr := callTool(t, r, ext, "queue_task", map[string]any{"project": "api", "prompt": "nope"}); !isErr || !strings.Contains(text, "Never") {
		t.Fatalf("never: %v %s", isErr, text)
	}
	_ = r.o.Gate.SetProjectRule(ctx, p.ID, "api", ProjectRule{Sessions: AccessAsk}, "user")
	if text, isErr := callTool(t, r, ext, "queue_task", map[string]any{"project": "api", "prompt": "please"}); !isErr || !strings.Contains(strings.ToLower(text), "approval") {
		t.Fatalf("ask: %v %s", isErr, text)
	}
	if ts, _ := r.st.Tasks(ctx); len(ts) != 1 {
		t.Fatalf("tasks queued past the gate: %d", len(ts))
	}
}

func TestNextRelease(t *testing.T) {
	tags := []string{"v0.1.9", "v0.1.11", "v0.1.2", "vnext", "v1"}
	for want, tag := range map[string]string{"patch": "v0.1.12", "minor": "v0.2.0", "major": "v1.0.0", "v0.3.0": "v0.3.0"} {
		if got, err := NextRelease(want, tags); err != nil || got != tag {
			t.Errorf("%s = %q %v, want %q", want, got, err, tag)
		}
	}
	if got, err := NextRelease("patch", nil); err != nil || got != "v0.0.1" {
		t.Errorf("first: %q %v", got, err)
	}
	if _, err := NextRelease("v0.1.9", tags); err == nil {
		t.Error("an existing release was accepted")
	}
	if ValidRelease("latest") || ValidRelease("v1.2") || ValidRelease("v1.2.3; rm") || !ValidRelease("v1.2.3") {
		t.Error("ValidRelease")
	}
}
