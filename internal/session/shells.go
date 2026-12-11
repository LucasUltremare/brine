package session

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/store"
)

// Extra shells are tmux sessions named sh-1, sh-2… next to the CLI's "main",
// inside the session's container. tmux is the source of truth: nothing is
// stored on the host, and a shell lives until it is closed or the container
// stops. Everything runs through Backend.Exec, never host git or the clone.

// MaxShells is how many extra shells one session may have open.
const MaxShells = 6

var shellRe = regexp.MustCompile(`^sh-[1-9][0-9]?$`)

// ValidShell reports whether id names an extra shell ("sh-1"…).
func ValidShell(id string) bool { return shellRe.MatchString(id) }

func shellNum(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "sh-"))
	return n
}

// parseShells keeps only well-formed shell names from `tmux list-sessions`
// output (written by the container: untrusted), in number order, capped.
func parseShells(out string) []string {
	var ids []string
	seen := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if ValidShell(l) && !seen[l] {
			seen[l] = true
			ids = append(ids, l)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return shellNum(ids[i]) < shellNum(ids[j]) })
	if len(ids) > MaxShells {
		ids = ids[:MaxShells]
	}
	return ids
}

// nextShell is the lowest free shell name, or "" when all are taken.
func nextShell(have []string) string {
	used := map[string]bool{}
	for _, h := range have {
		used[h] = true
	}
	for n := 1; n <= 99; n++ {
		if id := "sh-" + strconv.Itoa(n); !used[id] {
			return id
		}
	}
	return ""
}

// safeDir accepts a directory reported by the container only if it is a
// plain absolute path; it is passed to tmux inside that same container.
func safeDir(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "/") || len(s) > 1024 {
		return env.Workdir
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return env.Workdir
		}
	}
	return s
}

func (m *Manager) runningSession(ctx context.Context, idOrName string) (store.Session, error) {
	x, err := m.st.Session(ctx, idOrName)
	if err != nil {
		return x, err
	}
	if x.Status != store.StatusRunning {
		return x, fmt.Errorf("%w: session is %s", ErrConflict, x.Status)
	}
	return x, nil
}

func (m *Manager) listShells(ctx context.Context, x store.Session) ([]string, error) {
	r, err := m.be.Exec(ctx, x.ContainerName, []string{"tmux", "list-sessions", "-F", "#{session_name}"},
		env.ExecOpts{Timeout: 10 * time.Second})
	if err != nil {
		return nil, err
	}
	if r.Code != 0 { // no server running: no shells
		return nil, nil
	}
	return parseShells(string(r.Stdout)), nil
}

// Shells lists a running session's extra shells.
func (m *Manager) Shells(ctx context.Context, idOrName string) (store.Session, []string, error) {
	x, err := m.runningSession(ctx, idOrName)
	if err != nil {
		return x, nil, err
	}
	ids, err := m.listShells(ctx, x)
	return x, ids, err
}

// OpenShell starts another shell in the session's container, in the folder
// the CLI is working in.
func (m *Manager) OpenShell(ctx context.Context, idOrName string) (store.Session, string, error) {
	x, err := m.runningSession(ctx, idOrName)
	if err != nil {
		return x, "", err
	}
	have, err := m.listShells(ctx, x)
	if err != nil {
		return x, "", err
	}
	id := nextShell(have)
	if len(have) >= MaxShells || id == "" {
		return x, "", fmt.Errorf("%w: at most %d shells per session", ErrLimit, MaxShells)
	}
	dir := env.Workdir
	if r, err := m.be.Exec(ctx, x.ContainerName,
		[]string{"tmux", "display-message", "-p", "-t", "main", "#{pane_current_path}"},
		env.ExecOpts{Timeout: 10 * time.Second}); err == nil && r.Code == 0 {
		dir = safeDir(string(r.Stdout))
	}
	r, err := m.be.Exec(ctx, x.ContainerName,
		[]string{"tmux", "-f", "/etc/brine/tmux.conf", "new-session", "-d", "-s", id, "-c", dir},
		env.ExecOpts{Timeout: 10 * time.Second})
	if err != nil {
		return x, "", err
	}
	if r.Code != 0 {
		return x, "", fmt.Errorf("open shell: %s", strings.TrimSpace(string(r.Stderr)))
	}
	return x, id, nil
}

// CloseShell ends an extra shell and whatever runs in it.
func (m *Manager) CloseShell(ctx context.Context, idOrName, shell string) (store.Session, error) {
	if !ValidShell(shell) {
		return store.Session{}, fmt.Errorf("%w: not a shell", ErrBadRequest)
	}
	x, err := m.runningSession(ctx, idOrName)
	if err != nil {
		return x, err
	}
	r, err := m.be.Exec(ctx, x.ContainerName, []string{"tmux", "kill-session", "-t", "=" + shell},
		env.ExecOpts{Timeout: 10 * time.Second})
	if err != nil {
		return x, err
	}
	if r.Code != 0 {
		return x, fmt.Errorf("%w: no such shell", store.ErrNotFound)
	}
	return x, nil
}

// ShellAttachCommand is AttachCommand aimed at one extra shell.
func (m *Manager) ShellAttachCommand(ctx context.Context, idOrName, shell string) (store.Session, string, []string, []string, error) {
	if !ValidShell(shell) {
		return store.Session{}, "", nil, nil, fmt.Errorf("%w: not a shell", ErrBadRequest)
	}
	x, bin, args, e, err := m.AttachCommand(ctx, idOrName)
	if err != nil {
		return x, bin, args, e, err
	}
	return x, bin, env.RetargetAttach(args, "="+shell), e, nil
}
