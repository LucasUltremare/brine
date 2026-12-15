package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/env"
)

func TestLocalSessions(t *testing.T) {
	ctx := context.Background()
	m, fb, _ := setup(t, 8)
	m.SetCredentials(&fakeCreds{})

	// Off until the daemon connects the proxy.
	if _, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: CLILocal, Model: "qwen3:14b"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("local while off: %v", err)
	}
	var prepared []string
	m.SetLocal(LocalConfig{
		URL:   "http://host.containers.internal:7434/llm",
		Token: func(id string) string { return "brine_llm_" + id + "_TOKENCANARY" },
		Prepare: func(_ context.Context, model string) (string, error) {
			prepared = append(prepared, model)
			if model == "notools:latest" {
				return "", errors.New("cannot call tools")
			}
			return model + "-brine-32k", nil
		},
		Normalize: func(s string) (string, error) {
			if !strings.Contains(s, ":") {
				s += ":latest"
			}
			return s, nil
		},
	})
	for _, req := range []CreateRequest{
		{Project: "api", CLI: CLILocal},                     // no model
		{Project: "api", CLI: CLILocal, Model: "notools"},   // cannot call tools
		{Project: "api", CLI: "claude", Model: "qwen3:14b"}, // a model for another CLI
	} {
		if _, _, err := m.Create(ctx, req); !errors.Is(err, ErrBadRequest) {
			t.Fatalf("%+v: %v", req, err)
		}
	}

	x, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: CLILocal, Model: "qwen3:14b"})
	if err != nil {
		t.Fatal(err)
	}
	if x.Model != "qwen3:14b" || prepared[len(prepared)-1] != "qwen3:14b" {
		t.Fatalf("session %+v, prepared %v", x, prepared)
	}
	spec := fb.specs[x.ContainerName]
	if !spec.HostGateway || spec.Env["BRINE_LLM_URL"] != "http://host.containers.internal:7434/llm" || spec.Env["BRINE_LLM_MODEL"] != "qwen3:14b" {
		t.Fatalf("spec: %+v", spec)
	}
	args, _ := env.CreateArgs(spec, false, false)
	if strings.Contains(strings.Join(args, " "), "TOKENCANARY") {
		t.Fatal("proxy token in the container spec")
	}
	// The token goes on stdin only; no Anthropic credential comes with it.
	i := slices.IndexFunc(fb.execs, func(c []string) bool { return slices.Contains(c, "start") && slices.Contains(c, CLILocal) })
	if i < 0 || fb.stdins[i] != "BRINE_LLM_TOKEN=brine_llm_"+x.ID+"_TOKENCANARY\n" {
		t.Fatalf("launch: %v %q", fb.execs, fb.stdins)
	}
	if got, err := m.LocalModel(ctx, x.ID); err != nil || got != "qwen3:14b" {
		t.Fatalf("running: %q %v", got, err)
	}
	// By name, unknown, another CLI: refused.
	if _, err := m.LocalModel(ctx, x.Name); !errors.Is(err, ErrSessionEnded) {
		t.Fatalf("by name: %v", err)
	}
	if _, err := m.LocalModel(ctx, "s-nope"); !errors.Is(err, ErrSessionEnded) {
		t.Fatalf("unknown: %v", err)
	}
	y, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.LocalModel(ctx, y.ID); !errors.Is(err, ErrSessionEnded) {
		t.Fatalf("shell session: %v", err)
	}
	// Paused or stopped: the token stops working; started again, it works.
	for _, a := range []Action{Pause, Resume, Stop, Start} {
		if _, err := m.Do(ctx, x.ID, a); err != nil {
			t.Fatal(err)
		}
		_, err := m.LocalModel(ctx, x.ID)
		if live := a == Resume || a == Start; live != (err == nil) {
			t.Fatalf("after %s: %v", a, err)
		}
	}
	if err := m.Delete(ctx, x.ID, DeletePurge); err != nil {
		t.Fatal(err)
	}
	if _, err := m.LocalModel(ctx, x.ID); !errors.Is(err, ErrSessionEnded) {
		t.Fatalf("deleted: %v", err)
	}
}
