package session

import (
	"context"
	"testing"

	"github.com/LucasUltremare/brine/internal/gitx"
)

func TestBrineMachineFollowsAgentSettings(t *testing.T) {
	ctx := context.Background()
	m, fb, data := setup(t, 8)
	tok := func(string) string { return "t" }
	m.SetAgent(AgentConfig{MCPURL: "http://10.0.2.2:7434/mcp", Token: tok, HostLoopback: true})
	x, err := m.BrineMachine(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sp := fb.specs[x.ContainerName]
	if !sp.HostLoopback || sp.Env["BRINE_MCP_URL"] != "http://10.0.2.2:7434/mcp" {
		t.Fatalf("machine spec: %+v", sp)
	}
	if y, err := m.BrineMachine(ctx); err != nil || y.ID != x.ID {
		t.Fatalf("second call: %+v %v", y, err)
	}

	// The next daemon run has another MCP address: the same session gets a
	// new container built with it.
	m2 := New(m.st, fb, gitx.New(), Config{DataDir: data, Image: "brine-base:test", MaxActive: 8})
	m2.SetAgent(AgentConfig{MCPURL: "http://host.containers.internal:7434/mcp", Token: tok})
	y, err := m2.BrineMachine(ctx)
	if err != nil || y.ID != x.ID {
		t.Fatalf("after the change: %+v %v", y, err)
	}
	sp = fb.specs[y.ContainerName]
	if sp.HostLoopback || sp.Env["BRINE_MCP_URL"] != "http://host.containers.internal:7434/mcp" {
		t.Fatalf("machine not recreated: %+v", sp)
	}

	// A stopped machine comes back as a fresh container too.
	if _, err := m2.Do(ctx, y.ID, Stop); err != nil {
		t.Fatal(err)
	}
	z, err := m2.BrineMachine(ctx)
	if err != nil || z.ID != x.ID || fb.state[z.ContainerName].State != "running" {
		t.Fatalf("stopped machine: %+v %v", z, err)
	}
}

// Two files attached at once both ask for a machine that is not there yet.
func TestBrineMachineIsCreatedOnce(t *testing.T) {
	m, _, _ := setup(t, 8)
	m.SetAgent(AgentConfig{MCPURL: "http://10.0.2.2:7434/mcp", Token: func(string) string { return "t" }})
	ids, errs := make(chan string, 4), make(chan error, 4)
	for range 4 {
		go func() {
			x, err := m.BrineMachine(context.Background())
			ids <- x.ID
			errs <- err
		}()
	}
	first := <-ids
	for range 3 {
		if id := <-ids; id != first {
			t.Errorf("another machine: %s and %s", id, first)
		}
	}
	for range 4 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}
