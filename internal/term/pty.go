// Package term bridges a browser terminal (xterm.js over WebSocket) to a
// session's tmux, through a PTY running `<runtime> exec -it … tmux attach`.
//
// Each connected viewer gets its own tmux client: tmux keeps the session
// alive between connections and redraws the screen on (re)attach, so the
// daemon holds no terminal state of its own. Closing the browser only ends
// that tmux client; the CLI keeps running.
//
// Nothing a terminal carries is ever logged.
package term

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	cpty "github.com/creack/pty"
)

// Size limits accepted from clients.
const (
	MinCols, MaxCols = 2, 1000
	MinRows, MaxRows = 1, 500
)

// ClampSize keeps a requested size within sane bounds.
func ClampSize(cols, rows int) (int, int) {
	if cols < MinCols {
		cols = 80
	}
	if rows < MinRows {
		rows = 24
	}
	return min(cols, MaxCols), min(rows, MaxRows)
}

// PTY is a process attached to a pseudo-terminal.
type PTY struct {
	cmd  *exec.Cmd
	f    *os.File
	done chan struct{}
	code int

	closeOnce sync.Once
}

// Start runs bin with args on a new PTY of the given size. The process gets
// its own session (setsid) so Close can signal the whole group.
func Start(bin string, args, env []string, cols, rows int) (*PTY, error) {
	cols, rows = ClampSize(cols, rows)
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	f, err := cpty.StartWithSize(cmd, &cpty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	p := &PTY{cmd: cmd, f: f, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		p.code = -1
		if cmd.ProcessState != nil {
			p.code = cmd.ProcessState.ExitCode()
		}
		close(p.done)
	}()
	return p, nil
}

func (p *PTY) Read(b []byte) (int, error)  { return p.f.Read(b) }
func (p *PTY) Write(b []byte) (int, error) { return p.f.Write(b) }

// Resize changes the terminal size.
func (p *PTY) Resize(cols, rows int) error {
	cols, rows = ClampSize(cols, rows)
	return cpty.Setsize(p.f, &cpty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// Done is closed when the process exits.
func (p *PTY) Done() <-chan struct{} { return p.done }

// ExitCode is valid after Done is closed (-1 = killed by a signal).
func (p *PTY) ExitCode() int { return p.code }

// Close hangs up the process group (SIGHUP, then SIGKILL after grace) and
// releases the PTY. For a `tmux attach` client this detaches it; the tmux
// session itself is untouched.
func (p *PTY) Close() {
	p.closeOnce.Do(func() {
		if p.cmd.Process != nil {
			_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGHUP)
			select {
			case <-p.done:
			case <-time.After(2 * time.Second):
				_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
				<-p.done
			}
		}
		_ = p.f.Close()
	})
}

// ErrClosed is returned when writing after Close.
var ErrClosed = errors.New("terminal closed")
