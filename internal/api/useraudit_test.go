package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/session"
)

// What a person does through the API ends in the audit log, with where it
// came from (here: no web identity, so the CLI on the Unix socket), how it
// went, and the session's name even after a purge.
func TestUserActionsAreAudited(t *testing.T) {
	ts, m := serverAndManager(t)
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/v1/sessions", `{"project":"demo","cli":"shell","name":"one"}`},
		{"POST", "/api/v1/sessions/one/explode", ""},
		{"DELETE", "/api/v1/sessions/one?mode=trash", ""},
		{"POST", "/api/v1/sessions/one/restore", ""},
		{"DELETE", "/api/v1/sessions/one?mode=purge", ""},
		{"DELETE", "/api/v1/trash", ""},
	} {
		call(t, ts, c.method, c.path, c.body)
	}
	log, err := m.Store().Audit(context.Background(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := len(log) - 1; i >= 0; i-- { // oldest first
		e := log[i]
		got = append(got, strings.Join([]string{e.Actor, e.Action, e.Target, e.Detail, e.Outcome}, "|"))
	}
	want := []string{
		"user (cli)|create_session|one|demo · shell|ok",
		"user (cli)|session_explode|one||failed (HTTP 400)",
		"user (cli)|delete_session|one|mode=trash|ok",
		"user (cli)|restore_session|one||ok",
		"user (cli)|delete_session|one|mode=purge|ok",
		"user (cli)|empty_trash|||ok",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("audit:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func serverAndManager(t *testing.T) (*httptest.Server, *session.Manager) {
	t.Helper()
	ts := server(t)
	return ts, lastManager
}
