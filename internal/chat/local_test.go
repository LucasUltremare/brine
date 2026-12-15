package chat

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// localFake also runs local conversations.
type localFake struct {
	fakeMachine
	prepared []string
}

func (f *localFake) ChatLocal(_ context.Context, model string) (string, string, error) {
	f.prepared = append(f.prepared, model)
	if strings.HasPrefix(model, "notools") {
		return "", "", errors.Join(session.ErrBadRequest, errors.New("cannot call tools"))
	}
	return "http://host.containers.internal:7434/llm", model + "-brine-32k", nil
}

func (f *localFake) NormalizeModel(m string) (string, error) {
	if !strings.Contains(m, ":") {
		m += ":latest"
	}
	return m, nil
}

func (f *localFake) ChatSecrets(_ context.Context, _ store.Session, cli string) (map[string]string, error) {
	if cli == session.CLILocal {
		return map[string]string{"BRINE_LLM_TOKEN": "test-token"}, nil
	}
	return f.secrets, nil
}

func TestLocalConversation(t *testing.T) {
	var mu sync.Mutex
	var args []string
	var stdin string
	run := func(_ context.Context, _ string, a, _ []string, in io.Reader) (io.ReadCloser, func() (string, error), error) {
		b, _ := io.ReadAll(in)
		mu.Lock()
		args, stdin = a, string(b)
		mu.Unlock()
		out := `{"type":"result","subtype":"success","result":"ok"}` + "\n"
		return io.NopCloser(strings.NewReader(out)), func() (string, error) { return "", nil }, nil
	}
	s, be := newService(t, run)
	f := &localFake{fakeMachine: fakeMachine{be: be}}
	s.M = f
	ctx := context.Background()

	if _, err := s.SendModel(ctx, "", session.CLILocal, "notools", "hi"); !errors.Is(err, session.ErrBadRequest) {
		t.Fatalf("model without tools: %v", err)
	}
	if _, err := s.SendModel(ctx, "", "claude", "qwen3:14b", "hi"); !errors.Is(err, session.ErrBadRequest) {
		t.Fatalf("a model for claude: %v", err)
	}
	sent, err := s.SendModel(ctx, "", session.CLILocal, "qwen3", "hi")
	if err != nil {
		t.Fatal(err)
	}
	if sent.Thread.CLI != session.CLILocal || sent.Thread.Model != "qwen3:latest" {
		t.Fatalf("thread %+v", sent.Thread)
	}
	waitIdle(t, s, sent.Thread.ID)
	mu.Lock()
	defer mu.Unlock()
	want := []string{"--cli", "local", "--llm-url", "http://host.containers.internal:7434/llm", "--model", "qwen3:latest-brine-32k"}
	for i := range want {
		if !slices.Contains(args, want[i]) {
			t.Fatalf("argv %v lacks %s", args, want[i])
		}
	}
	if !strings.HasPrefix(stdin, "BRINE_LLM_TOKEN=test-token\n---\n") || strings.Contains(strings.Join(args, " "), "test-token") {
		t.Fatalf("token: argv %v stdin %q", args, stdin)
	}
	// The model is kept with the conversation.
	got, err := s.St.ChatThread(ctx, sent.Thread.ID)
	if err != nil || got.Model != "qwen3:latest" {
		t.Fatalf("stored %+v %v", got, err)
	}
}
