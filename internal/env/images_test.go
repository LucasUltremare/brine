package env

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/LucasUltremare/brine/internal/execx"
)

func TestOldImages(t *testing.T) {
	const r = "ghcr.io/lucasultremare/brine-base:"
	for _, c := range []struct {
		name, current string
		local, want   []string
	}{
		{"keeps current and previous", r + "0.10.0", []string{r + "0.2.1", r + "0.10.0", r + "0.9.0", r + "0.2.0"}, []string{r + "0.2.1", r + "0.2.0"}},
		{"only the previous", r + "0.3.1", []string{r + "0.3.1", r + "0.3.0"}, nil},
		{"newer ones stay", r + "0.3.0", []string{r + "0.3.1", r + "0.3.0", r + "0.2.1", r + "0.2.0"}, []string{r + "0.2.0"}},
		{"other tags and repositories stay", r + "0.3.1", []string{r + "latest", r + "0.3.0-rc1", r + "<none>", "<none>:<none>",
			"localhost/brine-base:0.0.1", "ghcr.io/other/brine-base:0.0.1", "docker.io/library/node:24.0.0", r + "0.3.0"}, nil},
		{"listed twice", r + "0.3.1", []string{r + "0.3.0", r + "0.3.0", r + "0.2.0", r + "0.2.0"}, []string{r + "0.2.0"}},
		{"the old address counts too", releaseImages + ":0.3.3",
			[]string{releaseImages + ":0.3.3", r + "0.3.2", r + "0.3.1", "ghcr.io/other/brine-base:0.3.1"}, []string{r + "0.3.1"}},
		{"a source build", "brine-base:dev", []string{r + "0.1.0", r + "0.2.0", "brine-base:dev"}, nil},
	} {
		if got := oldImages(c.current, c.local); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// imageRunner answers like a runtime with some images, one of them in use.
type imageRunner struct {
	images  []string
	used    string
	stuck   string
	missing bool
	removed []string
}

func (f *imageRunner) Run(_ context.Context, _ string, args []string, _ execx.Opts) (execx.Result, error) {
	last := args[len(args)-1]
	switch args[0] {
	case "image":
		if f.missing {
			return execx.Result{Code: 1}, nil
		}
	case "images":
		return execx.Result{Stdout: []byte(strings.Join(f.images, "\n") + "\n")}, nil
	case "ps":
		if last == "ancestor="+f.used {
			return execx.Result{Stdout: []byte("abc123\n")}, nil
		}
	case "rmi":
		if slices.Contains(args, "-f") || slices.Contains(args, "--force") {
			panic("forced")
		}
		if last == f.stuck {
			return execx.Result{Code: 2, Stderr: []byte("image is in use\n")}, nil
		}
		f.removed = append(f.removed, last)
	}
	return execx.Result{}, nil
}

func TestRemoveOldImages(t *testing.T) {
	ctx := context.Background()
	const r = "ghcr.io/lucasultremare/brine-base:"
	all := []string{r + "0.3.1", r + "0.3.0", r + "0.2.1", r + "0.2.0", r + "0.1.0", r + "latest"}
	f := &imageRunner{images: all, used: r + "0.2.0", stuck: r + "0.2.1"}
	got, err := NewOCI("/usr/bin/podman", true, f, nil).RemoveOldImages(ctx, r+"0.3.1")
	if err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("the refused one is not reported: %v", err)
	}
	if want := []string{r + "0.1.0"}; !slices.Equal(got, want) || !slices.Equal(f.removed, want) {
		t.Errorf("removed %v (%v), want %v", got, f.removed, want)
	}
	// The new image did not arrive: the old ones may still be needed.
	f = &imageRunner{images: all, missing: true}
	if got, err := NewOCI("/usr/bin/podman", true, f, nil).RemoveOldImages(ctx, r+"0.3.1"); err != nil || len(got) != 0 || len(f.removed) != 0 {
		t.Errorf("without the current image: %v %v", got, err)
	}
}

// TestRemoveOldImagesIntegration uses tiny images of its own in a real
// runtime. Opt in with BRINE_IT_DIR.
func TestRemoveOldImagesIntegration(t *testing.T) {
	if os.Getenv("BRINE_IT_DIR") == "" {
		t.Skip("set BRINE_IT_DIR to run against a real container runtime")
	}
	ctx := context.Background()
	be, info, err := Choose(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	run := func(stdin []byte, args ...string) string {
		t.Helper()
		cmd := exec.Command(info.Backend, args...)
		cmd.Stdin = bytes.NewReader(stdin)
		var errOut bytes.Buffer
		cmd.Stderr = &errOut
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, errOut.String())
		}
		return strings.TrimSpace(string(out))
	}
	const r = "localhost/brine-it/images:"
	for _, v := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0"} {
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		_ = w.WriteHeader(&tar.Header{Name: "v", Mode: 0o644, Size: int64(len(v))})
		_, _ = w.Write([]byte(v))
		w.Close()
		run(b.Bytes(), "import", "-", r+v)
		t.Cleanup(func() { _ = exec.Command(info.Backend, "rmi", r+v).Run() })
	}
	id := run(nil, "create", r+"0.1.0", "/v")
	gone := false
	t.Cleanup(func() {
		if !gone {
			_ = exec.Command(info.Backend, "rm", id).Run()
		}
	})
	c := be.(*OCI)
	if got, err := c.RemoveOldImages(ctx, r+"0.4.0"); err != nil || !slices.Equal(got, []string{r + "0.2.0"}) {
		t.Fatalf("with 0.1.0 in use: %v %v", got, err)
	}
	run(nil, "rm", id)
	gone = true
	if got, err := c.RemoveOldImages(ctx, r+"0.4.0"); err != nil || !slices.Equal(got, []string{r + "0.1.0"}) {
		t.Fatalf("once free: %v %v", got, err)
	}
	for _, v := range []string{"0.3.0", "0.4.0"} {
		if ok, _ := c.ImagePresent(ctx, r+v); !ok {
			t.Errorf("%s is gone", v)
		}
	}
}

// detectRunner answers `podman version` and `podman info` like a Podman
// that forwards to Podman Desktop's machine (or not).
type detectRunner struct{ remote bool }

func (d detectRunner) Run(_ context.Context, _ string, args []string, _ execx.Opts) (execx.Result, error) {
	switch strings.Join(args, " ") {
	case "version --format {{.Client.Version}}":
		return execx.Result{Stdout: []byte("5.7.0\n")}, nil
	case "info --format {{.Host.Security.Rootless}}":
		return execx.Result{Stdout: []byte(fmt.Sprint(!d.remote) + "\n")}, nil
	case "info --format {{.Host.ServiceIsRemote}}":
		return execx.Result{Stdout: []byte(fmt.Sprint(d.remote) + "\n")}, nil
	}
	return execx.Result{Code: 125}, nil
}

func TestDetectRemotePodman(t *testing.T) {
	for _, remote := range []bool{false, true} {
		info, err := NewOCI("/usr/bin/podman", true, detectRunner{remote}, nil).Detect(context.Background())
		if err != nil || info.Remote != remote || info.Rootless == remote || (info.Flavor == "podman-remote") != remote {
			t.Errorf("remote %v: %+v %v", remote, info, err)
		}
	}
}
