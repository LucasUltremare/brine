package api

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestSendInput(t *testing.T) {
	type sent struct {
		argv  []string
		stdin string
	}
	var mu sync.Mutex
	var got []sent
	ts := serverWith(t, &okBackend{names: map[string]string{}, onExec: func(argv []string, stdin string) {
		if slices.Contains(argv, "send") {
			mu.Lock()
			got = append(got, sent{argv, stdin})
			mu.Unlock()
		}
	}})
	if code, body := call(t, ts, "POST", "/api/v1/sessions", `{"project":"demo","cli":"shell","name":"one"}`); code != 201 {
		t.Fatalf("create: %d %v", code, body)
	}

	// Escape sequences (one would end the paste) and other controls go;
	// line breaks and tabs stay.
	code, _ := call(t, ts, "POST", "/api/v1/sessions/one/input", `{"text":"make it green\r\n\tnow\u001b[201~\u0007\u009b!","enter":true}`)
	if code != 204 {
		t.Fatalf("send: %d", code)
	}
	code, _ = call(t, ts, "POST", "/api/v1/sessions/one/input", `{"text":"draft"}`)
	if code != 204 {
		t.Fatalf("send without enter: %d", code)
	}
	mu.Lock()
	if len(got) != 2 {
		t.Fatalf("execs: %+v", got)
	}
	if want := []string{"brine-launch", "send", "--key", "Enter"}; !slices.Equal(got[0].argv, want) {
		t.Errorf("argv %q, want %q", got[0].argv, want)
	}
	if want := "make it green\n\tnow[201~!"; got[0].stdin != want {
		t.Errorf("stdin %q, want %q", got[0].stdin, want)
	}
	if want := []string{"brine-launch", "send"}; !slices.Equal(got[1].argv, want) || got[1].stdin != "draft" {
		t.Errorf("without enter: %+v", got[1])
	}
	mu.Unlock()

	for _, c := range []struct {
		path, body string
		want       int
	}{
		{"/api/v1/sessions/one/input", `{"text":"","enter":true}`, 400},
		{"/api/v1/sessions/one/input", `{"text":" \n\u001b ","enter":true}`, 400},
		{"/api/v1/sessions/one/input", `{"text":"` + strings.Repeat("x", maxInput+1) + `"}`, 400},
		{"/api/v1/sessions/one/input", `{"text":"` + strings.Repeat("x", 200<<10) + `"}`, 400},
		{"/api/v1/sessions/one/input", `{"text":"hi","keys":["C-c"]}`, 400}, // only Enter
		{"/api/v1/sessions/ghost/input", `{"text":"hi"}`, 404},
	} {
		if code, body := call(t, ts, "POST", c.path, c.body); code != c.want {
			t.Errorf("%s %.40s: %d, want %d (%v)", c.path, c.body, code, c.want, body)
		}
	}
	mu.Lock()
	if len(got) != 2 {
		t.Errorf("refused input reached the session: %+v", got[2:])
	}
	mu.Unlock()

	// Every call is in the audit log, without the text.
	es, err := lastManager.Store().Audit(context.Background(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	ok, failed := 0, 0
	for _, e := range es {
		if e.Action != "send_input" {
			continue
		}
		if strings.Contains(e.Detail, "green") || strings.Contains(e.Detail, "draft") {
			t.Errorf("audit holds the text: %+v", e)
		}
		if e.Outcome == "ok" && e.Target == "one" {
			ok++
		} else if strings.HasPrefix(e.Outcome, "failed") {
			failed++
		}
	}
	if ok != 2 || failed != 6 {
		t.Errorf("audit: %d ok, %d failed; want 2 and 6", ok, failed)
	}
}
