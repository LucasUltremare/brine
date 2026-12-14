package session

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/execx"
)

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		"image.png":                      "image.png",
		`C:\Users\me\Meu print (1).PNG`:  "Meu-print-1.PNG",
		"../../etc/passwd":               "passwd",
		"a; rm -rf ~ $(x).txt":           "a-rm--rf-x.txt",
		".env":                           "env",
		"":                               "file",
		"日本.log":                         "log",
		strings.Repeat("x", 200) + ".md": strings.Repeat("x", 60) + ".md",
	} {
		got := fileName(in)
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
		if !ValidFile(FilesDir + "/0123abcd/" + got) {
			t.Errorf("%q is not a valid file", got)
		}
	}
	for _, bad := range []string{"/etc/passwd", FilesDir + "/../x", FilesDir + "/0123abcd/../../x", FilesDir + "/0123abcd/a b", FilesDir + "/0123abcd/-x", FilesDir + "/0123abcd/x\n"} {
		if ValidFile(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAddAndCopyFile(t *testing.T) {
	ctx := context.Background()
	m, be, _ := setup(t, 5)
	a, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell", Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := m.Create(ctx, CreateRequest{Project: "api", CLI: "shell", Name: "b"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := m.AddFile(ctx, a.ID, "My shot.png", []byte("PIXELS"))
	if err != nil || !ValidFile(f) || !strings.HasSuffix(f, "/My-shot.png") {
		t.Fatalf("%q %v", f, err)
	}
	last := len(be.execs) - 1
	if be.stdins[last] != "PIXELS" || be.execs[last][0] != a.ContainerName || strings.Contains(strings.Join(be.execs[last], " "), "PIXELS") {
		t.Fatalf("exec %q", be.execs[last])
	}

	be.run = func(argv []string) *execx.Result {
		if argv[0] == "cat" {
			return &execx.Result{Stdout: []byte("PIXELS")}
		}
		return nil
	}
	g, err := m.CopyFile(ctx, a.ID, f, b.ID)
	if err != nil || !ValidFile(g) || g == f {
		t.Fatalf("copy: %q %v", g, err)
	}
	last = len(be.execs) - 1
	if be.stdins[last] != "PIXELS" || be.execs[last][0] != b.ContainerName {
		t.Fatalf("copy exec %q", be.execs[last])
	}
	if _, err := m.CopyFile(ctx, a.ID, "/home/brine/.claude/.credentials.json", b.ID); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("a file that was never attached: %v", err)
	}
	for _, bad := range [][]byte{nil, make([]byte, MaxFile+1)} {
		if _, err := m.AddFile(ctx, a.ID, "x", bad); !errors.Is(err, ErrBadRequest) {
			t.Fatalf("%d bytes: %v", len(bad), err)
		}
	}
	if _, err := m.Do(ctx, a.ID, Stop); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddFile(ctx, a.ID, "x", []byte("x")); !errors.Is(err, ErrConflict) {
		t.Fatalf("stopped session: %v", err)
	}
}
