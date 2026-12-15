package orch

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/LucasUltremare/brine/internal/store"
)

func TestLLMTokens(t *testing.T) {
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tok, err := LoadTokens(filepath.Join(data, "mcp.key"), st)
	if err != nil {
		t.Fatal(err)
	}
	tok.AgentSession = func(context.Context, string) (string, bool) { return "agent", true }
	a := tok.LLM("s-aaa")
	if id, ok := tok.CheckLLM(a); !ok || id != "s-aaa" {
		t.Fatalf("own token: %q %v", id, ok)
	}
	for _, bad := range []string{"", "brine_llm_", "brine_llm_s-aaa", "brine_llm_s-bbb" + a[len("brine_llm_s-aaa"):], a + "0", tok.Agent("s-aaa")} {
		if _, ok := tok.CheckLLM(bad); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
	// A proxy token is no MCP token, and an MCP token no proxy token.
	if _, ok := tok.Check(context.Background(), a); ok {
		t.Fatal("proxy token works for MCP")
	}
	if _, ok := tok.CheckLLM(tok.External(context.Background())); ok {
		t.Fatal("MCP token works for the proxy")
	}
}
