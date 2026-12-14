package tasks

import (
	"context"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/execx"
	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/store"
)

// recordBackend records the publish containers' commands; gh "opens" a
// pull request.
type recordBackend struct{ execs [][]string }

func (b *recordBackend) Name() string                                  { return "fake" }
func (b *recordBackend) Detect(context.Context) (env.Info, error)      { return env.Info{}, nil }
func (b *recordBackend) Create(context.Context, env.Spec) error        { return nil }
func (b *recordBackend) Pause(context.Context, string) error           { return nil }
func (b *recordBackend) Unpause(context.Context, string) error         { return nil }
func (b *recordBackend) Stop(context.Context, string) error            { return nil }
func (b *recordBackend) Start(context.Context, string) error           { return nil }
func (b *recordBackend) Remove(context.Context, string) error          { return nil }
func (b *recordBackend) List(context.Context) ([]env.Container, error) { return nil, nil }
func (b *recordBackend) Stats(context.Context, []string) (map[string]env.Stats, error) {
	return nil, nil
}
func (b *recordBackend) ImagePresent(context.Context, string) (bool, error) { return true, nil }
func (b *recordBackend) AttachCommand(string) (string, []string, []string, error) {
	return "", nil, nil, nil
}
func (b *recordBackend) RunCommand(env.Spec) (string, []string, []string, error) {
	return "", nil, nil, nil
}
func (b *recordBackend) Exec(_ context.Context, _ string, argv []string, _ env.ExecOpts) (execx.Result, error) {
	b.execs = append(b.execs, argv)
	if argv[0] == "gh" {
		return execx.Result{Stdout: []byte("https://github.com/o/r/pull/9\n")}, nil
	}
	return execx.Result{}, nil
}

func TestOrchPublisher(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	for _, c := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "x"},
		{"update-ref", "refs/remotes/origin/main", "HEAD"},
		{"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, c...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	st := newTestStore(t)
	if err := st.AddProject(ctx, store.Project{ID: "p-2", Name: "web", HostPath: repo, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	be := &recordBackend{}
	var remembered string
	op := OrchPublisher{
		P: &orch.Publisher{Backend: be, Image: "img", Instance: "i", St: st,
			Remote: func(context.Context, store.Session) (string, *env.Mount, error) {
				return "https://github.com/o/r.git", nil, nil
			}},
		Remember: func(_ context.Context, _, url string) { remembered = url },
	}
	x := store.Session{ID: "s-1", ProjectID: "p-2", Branch: "brine/web-1", ClonePath: "/clone"}
	url, err := op.Publish(ctx, x, PublishOptions{Title: "Fix it", Body: "Summary."})
	if err != nil || url != "https://github.com/o/r/pull/9" || remembered != url {
		t.Fatalf("%q %v", url, err)
	}
	push, gh := be.execs[0], be.execs[1]
	// sh -c SCRIPT sh BRANCH TARGET URL SAFE DEFAULT TAG: to its own branch; the
	// default branch is only compared with.
	if !slices.Equal(push[4:], []string{"brine/web-1", "brine/web-1", "https://github.com/o/r.git", "", "main", ""}) {
		t.Fatalf("push %q", push)
	}
	if gh[0] != "gh" || !slices.Contains(gh, "--title=Fix it") || !slices.Contains(gh, "main") {
		t.Fatalf("gh %q", gh)
	}

	be.execs = nil
	url, err = op.Publish(ctx, x, PublishOptions{Direct: true, Title: "Fix it", Body: "Summary.", Tag: "v0.2.0"})
	if err != nil || url != "" || len(be.execs) != 1 {
		t.Fatalf("direct: %q %v %q", url, err, be.execs)
	}
	if args := be.execs[0][4:]; !slices.Equal(args, []string{"brine/web-1", "main", "https://github.com/o/r.git", "", "", "v0.2.0"}) {
		t.Fatalf("direct push: %q", args)
	}
}
