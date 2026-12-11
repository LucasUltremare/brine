// Package execx runs external programs with fixed argument vectors (never a
// shell on the host), a deadline and capped output buffers.
package execx

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"time"
)

// Result is the outcome of one run.
type Result struct {
	Code      int
	Stdout    []byte
	Stderr    []byte
	TimedOut  bool
	Truncated bool
	Duration  time.Duration
}

// Opts tunes one run. Zero values mean: no stdin, 60 s timeout, inherited
// environment, 1 MiB per stream.
type Opts struct {
	Stdin    io.Reader
	Timeout  time.Duration
	Env      []string
	MaxBytes int
}

// Runner abstracts process execution so backends can be tested with fakes.
type Runner interface {
	Run(ctx context.Context, bin string, args []string, o Opts) (Result, error)
}

// OS runs real processes.
type OS struct{}

// Run executes bin with args. A non-zero exit code is not an error; an error
// means the program could not be started.
func (OS) Run(ctx context.Context, bin string, args []string, o Opts) (Result, error) {
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	max := o.MaxBytes
	if max <= 0 {
		max = 1 << 20
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 2 * time.Second
	if o.Env != nil {
		cmd.Env = o.Env
	}
	if o.Stdin != nil {
		cmd.Stdin = o.Stdin
	}
	stdout := &capped{max: max}
	stderr := &capped{max: max}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	start := time.Now()
	err := cmd.Run()
	res := Result{
		Stdout:    stdout.buf.Bytes(),
		Stderr:    stderr.buf.Bytes(),
		Truncated: stdout.over || stderr.over,
		Duration:  time.Since(start),
	}
	if ctx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
		res.Code = -1
		return res, nil
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		res.Code = 0
	case errors.As(err, &exitErr):
		res.Code = exitErr.ExitCode()
	default:
		return res, err
	}
	return res, nil
}

// capped is a writer that keeps at most max bytes and silently drops the rest.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := c.max - c.buf.Len()
	if room <= 0 {
		c.over = true
		return len(p), nil
	}
	if len(p) > room {
		c.buf.Write(p[:room])
		c.over = true
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

// LastLine returns the last non-empty line of b, trimmed and capped at 300
// bytes: enough to explain a failure without dumping a whole log.
func LastLine(b []byte) string {
	lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		l := bytes.TrimSpace(lines[i])
		if len(l) > 0 {
			if len(l) > 300 {
				l = l[:300]
			}
			return string(l)
		}
	}
	return ""
}
