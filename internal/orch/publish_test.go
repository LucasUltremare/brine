package orch

import (
	"strings"
	"testing"
)

func TestPushError(t *testing.T) {
	clash := "To https://github.com/o/r.git\n!\trefs/heads/brine/x:refs/heads/brine/x\t[remote rejected] (cannot lock ref 'refs/heads/brine/x': 'refs/heads/brine' exists; cannot create 'refs/heads/brine/x')\nDone"
	for _, c := range []struct{ out, want string }{
		{clash, `already has a branch named "brine", so brine/x cannot sit next to it. Publish to another name, for example brine-x`},
		{"! [rejected] main -> main (non-fast-forward)", "Brine never force-pushes"},
		{"fatal: could not read Username", "push failed: fatal: could not read Username"},
	} {
		if err := pushError(c.out, "brine/x"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("pushError(%q) = %v, want it to contain %q", c.out, err, c.want)
		}
	}
}
