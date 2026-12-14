package orch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/LucasUltremare/brine/internal/memory"
	"github.com/LucasUltremare/brine/internal/redact"
	fs "github.com/LucasUltremare/brine/internal/redact/fakesecret"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// tools02 is the 0.2 tool list: with memory off it must not change.
var tools02 = []string{"list_projects", "list_sessions", "session_status", "summarize_sessions", "host_info", "create_session",
	"read_output", "send_input", "give_file", "wait_for_session", "stop_session", "trash_session", "publish_branch", "host_exec",
	"get_plan", "set_plan", "update_step"}

func toolNames(o *Orchestrator) []string {
	var n []string
	for _, t := range o.Tools() {
		n = append(n, t.Name)
	}
	return n
}

type memEvents struct {
	mu  sync.Mutex
	all []string
}

func (e *memEvents) add(typ string, d any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.all = append(e.all, fmt.Sprintf("%s %+v", typ, d))
}

func withMemory(t *testing.T, r *rig) (*memory.Switch, *memEvents) {
	t.Helper()
	ev := &memEvents{}
	sw := &memory.Switch{Settings: r.st, Path: filepath.Join(r.data, "memory.db"), Options: memory.Options{
		Redactor: redact.New(),
		Audit: func(ctx context.Context, e memory.AuditEntry) {
			r.o.Gate.Audit(ctx, store.AuditEntry{Actor: e.Actor, Action: e.Action, Target: e.Target, Detail: e.Detail, Outcome: "ok"})
		},
		Publish: ev.add,
	}}
	t.Cleanup(func() { sw.Close() })
	r.o.Memory = sw
	return sw, ev
}

// Off means unchanged: the 0.2 tool list exactly, the 0.2 instructions, no
// memory.db.
func TestMemoryOffIsUnchanged(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if got := toolNames(r.o); !reflect.DeepEqual(got, tools02) {
		t.Fatalf("no switch: %v", got)
	}
	withMemory(t, r)
	if got := toolNames(r.o); !reflect.DeepEqual(got, tools02) {
		t.Fatalf("switch off: %v", got)
	}
	r.o.Tasks = storeQueue{r.st}
	if got := toolNames(r.o); !reflect.DeepEqual(got, append(append([]string{}, tools02...), "queue_task", "list_tasks")) {
		t.Fatalf("with tasks: %v", got)
	}
	_, out := rpc(t, r, r.tok.External(ctx), "initialize", map[string]any{})
	if out["result"].(map[string]any)["instructions"] != serverInstructions {
		t.Fatal("instructions changed")
	}
	if text, isErr := callTool(t, r, r.tok.External(ctx), "memory_search", map[string]any{"query": "x"}); !isErr || !strings.Contains(text, "unknown tool") {
		t.Fatalf("memory tool answered while off: %s", text)
	}
	if _, err := os.Stat(filepath.Join(r.data, "memory.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("memory.db created while off")
	}
}

func newSession(t *testing.T, r *rig, project, cli string) store.Session {
	t.Helper()
	x, _, err := r.m.Create(context.Background(), session.CreateRequest{Project: project, CLI: cli})
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestMemoryTools(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	ext := r.tok.External(ctx)
	_, ev := withMemory(t, r)
	if _, err := r.m.AddProject(ctx, gitRepo(t), "web"); err != nil {
		t.Fatal(err)
	}
	_ = r.st.SetSetting(ctx, memory.SettingEnabled, "true")
	for _, n := range []string{"memory_search", "memory_related", "memory_write", "memory_timeline", "memory_forget"} {
		if !hasTool(r.o, n) {
			t.Fatalf("%s missing", n)
		}
	}
	_, out := rpc(t, r, ext, "initialize", map[string]any{})
	if !strings.Contains(out["result"].(map[string]any)["instructions"].(string), "memory_search") {
		t.Fatal("instructions do not mention memory")
	}

	// A Claude session in api fixes an error and remembers it.
	sa := newSession(t, r, "api", "claude")
	ca := Caller{Actor: "agent:" + sa.Name, Self: sa.ID}
	text, err := r.o.Call(ctx, ca, "memory_write", []byte(`{"note":"Build failed with undefined: sessionStore after bumping authlib; pinned authlib to 1.4.","kind":"fix",
		"error":"/home/ana/api/internal/auth/login.go:42:7: undefined: sessionStore","pin":true}`))
	if err != nil || !strings.Contains(text, "Remembered as m-") || !strings.Contains(text, "not pinned") {
		t.Fatalf("write: %q %v", text, err)
	}
	id := strings.TrimSuffix(strings.Fields(text)[2], ".")
	st, _ := r.o.Memory.Store(ctx)
	m, err := st.Get(ctx, id)
	if err != nil || m.Pinned || m.Author != "agent:claude" || m.SessionID != sa.ID || m.ProjectName != "api" {
		t.Fatalf("stored %+v %v", m, err)
	}
	// A session writes only to its own project.
	if _, err := r.o.Call(ctx, ca, "memory_write", []byte(`{"note":"x","project":"web"}`)); err == nil || !strings.Contains(err.Error(), "own project") {
		t.Fatalf("other project: %v", err)
	}

	// A Codex session in web hits the same error and finds the fix.
	sb := newSession(t, r, "web", "codex")
	cb := Caller{Actor: "agent:" + sb.Name, Self: sb.ID}
	text, err = r.o.Call(ctx, cb, "memory_search", []byte(`{"query":"./internal/auth/login.go:9:3: undefined: sessionStore"}`))
	if err != nil || !strings.Contains(text, id) || !strings.Contains(text, `"other_project": true`) ||
		!strings.Contains(text, "same error") || !strings.Contains(text, sa.Name) {
		t.Fatalf("search from web: %s %v", text, err)
	}
	// Its own search does not see api's other memories.
	if _, err := r.o.Call(ctx, ca, "memory_write", []byte(`{"note":"api uses chi for routing","kind":"fact"}`)); err != nil {
		t.Fatal(err)
	}
	if text, _ := r.o.Call(ctx, cb, "memory_search", []byte(`{"query":"routing chi"}`)); strings.Contains(text, "chi for routing") {
		t.Fatalf("leaked across projects: %s", text)
	}
	// Related, across projects only through the error edge.
	if text, err := r.o.Call(ctx, cb, "memory_related", []byte(`{"id":"`+id+`"}`)); err == nil {
		t.Fatalf("related from another project without an error edge: %s", text)
	}
	text, err = r.o.Call(ctx, ext2(r), "memory_related", []byte(`{"id":"`+id+`"}`))
	if err != nil || !strings.Contains(text, `"connected"`) {
		t.Fatalf("related: %s %v", text, err)
	}
	// The orchestrator may name any project; the timeline is compact.
	if text, isErr := callTool(t, r, ext, "memory_timeline", map[string]any{"project": "api"}); isErr || !strings.Contains(text, "fix: Build failed") {
		t.Fatalf("timeline: %s", text)
	}

	// Forget by id: no approval. A session cannot forget another project's.
	if _, err := r.o.Call(ctx, cb, "memory_forget", []byte(`{"id":"`+id+`"}`)); err == nil {
		t.Fatal("forgot another project's memory")
	}
	if text, err := r.o.Call(ctx, ca, "memory_forget", []byte(`{"id":"`+id+`"}`)); err != nil || !strings.Contains(text, "Forgot") {
		t.Fatalf("forget id: %s %v", text, err)
	}
	// A project, or all: always asks, in every mode.
	for _, mode := range []Mode{ModeAsk, ModeAssist, ModeAutopilot} {
		_ = r.o.Gate.SetMode(ctx, mode, "user")
		for _, args := range []string{`{"project":"api"}`, `{"all":true}`} {
			_, err := r.o.Call(ctx, Caller{Actor: "mcp"}, "memory_forget", []byte(args))
			var p *PendingError
			if !errors.As(err, &p) {
				t.Fatalf("%s in %s: %v", args, mode, err)
			}
		}
	}
	// Approved, it forgets.
	_, err = r.o.Call(ctx, Caller{Actor: "mcp"}, "memory_forget", []byte(`{"project":"api"}`))
	var p *PendingError
	if !errors.As(err, &p) {
		t.Fatal(err)
	}
	if _, err := r.o.Gate.Decide(ctx, p.ID, true, "user"); err != nil {
		t.Fatal(err)
	}
	if text, err := r.o.Call(ctx, Caller{Actor: "mcp"}, "memory_forget", []byte(`{"project":"api"}`)); err != nil || text != "Forgot 1 memories of api." {
		t.Fatalf("approved forget: %q %v", text, err)
	}
	if _, err := r.o.Call(ctx, Caller{Actor: "mcp"}, "memory_forget", []byte(`{"id":"a","all":true}`)); err == nil {
		t.Fatal("two scopes accepted")
	}

	// Events carry no text.
	ev.mu.Lock()
	defer ev.mu.Unlock()
	for _, e := range ev.all {
		if strings.Contains(e, "routing") || strings.Contains(e, "sessionStore") {
			t.Fatalf("text in an event: %s", e)
		}
	}
}

// ext2 is the external orchestrator as a Caller.
func ext2(*rig) Caller { return Caller{Actor: "mcp"} }

// A secret seen in a session's terminal and copied into a note by an agent
// is in neither memory.db, its log, brine.db's audit log nor any event.
func TestMemorySecretFromTerminal(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	_, ev := withMemory(t, r)
	_ = r.st.SetSetting(ctx, memory.SettingEnabled, "true")
	vaultValue := fs.Body(200, 22)
	sw := r.o.Memory
	sw.Known = func(context.Context) []string { return []string{vaultValue} }
	key := fs.OpenAI()
	envVal := fs.Body(201, 18)
	screen := "$ ./deploy.sh\nusing key " + key + "\nDATABASE_URL=" + envVal + "\nREGION=eu-west-1\ntoken " + vaultValue + "\n"
	s := newSession(t, r, "api", "gemini")
	c := Caller{Actor: "agent:" + s.Name, Self: s.ID}
	note := "The deploy printed this, keep it for next time when the staging deploy has to be redone by hand:\n" + screen +
		"It worked after setting the region, and the deploy script now reads its settings from the environment."
	if _, err := r.o.Call(ctx, c, "memory_write", []byte(mustJSON(map[string]any{"note": note, "kind": "fact", "error": screen}))); err != nil {
		t.Fatal(err)
	}
	var files []byte
	for _, p := range []string{"memory.db", "memory.db-wal", "brine.db", "brine.db-wal"} {
		b, _ := os.ReadFile(filepath.Join(r.data, p))
		files = append(files, b...)
	}
	log, _ := r.st.Audit(ctx, 0, 100)
	logs := fmt.Sprintf("%+v %v", log, ev.all)
	for _, sec := range []string{key, envVal, vaultValue} {
		if bytes.Contains(files, []byte(sec)) || bytes.Contains(bytes.ToLower(files), []byte(strings.ToLower(sec))) {
			t.Errorf("secret %.6s… is on disk", sec)
		}
		if strings.Contains(logs, sec) {
			t.Errorf("secret %.6s… is in the audit log or events", sec)
		}
	}
	if !strings.Contains(logs, "memory.write") {
		t.Fatalf("write not audited: %s", logs)
	}
}

func mustJSON(v any) string {
	b, err := asJSON(v)
	if err != nil {
		panic(err)
	}
	return b
}

func TestMemoryRateLimit(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	sw, _ := withMemory(t, r)
	sw.Options.Limits = memory.Limits{WritesPerHr: 2}
	_ = r.st.SetSetting(ctx, memory.SettingEnabled, "true")
	s := newSession(t, r, "api", "claude")
	c := Caller{Actor: "agent:" + s.Name, Self: s.ID}
	for i := range 2 {
		if _, err := r.o.Call(ctx, c, "memory_write", []byte(fmt.Sprintf(`{"note":"note number %d"}`, i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.o.Call(ctx, c, "memory_write", []byte(`{"note":"one too many"}`)); !errors.Is(err, memory.ErrRateLimit) {
		t.Fatalf("got %v", err)
	}
}
