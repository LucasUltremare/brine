package session

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/store"
)

// CreatedByTask marks a session started to run a task (internal/tasks).
const CreatedByTask = "task"

// TaskSummaryMax caps the summary a task's CLI writes, in bytes.
const TaskSummaryMax = 8000

// runScript runs a shell script in a running session's own container: the
// clone is the CLI's to change, so host git never runs in it.
func (m *Manager) runScript(ctx context.Context, idOrName, script string, timeout time.Duration, args ...string) (store.Session, string, error) {
	x, err := m.st.Session(ctx, idOrName)
	if err != nil {
		return x, "", err
	}
	if x.Status != store.StatusRunning {
		return x, "", fmt.Errorf("%w: session is %s", ErrConflict, x.Status)
	}
	argv := append([]string{"sh", "-c", script, "sh"}, args...)
	r, err := m.be.Exec(ctx, x.ContainerName, argv, env.ExecOpts{Timeout: timeout})
	if err != nil {
		return x, "", fmt.Errorf("running in %s: %w", x.Name, err)
	}
	if r.Code != 0 {
		return x, string(r.Stdout), fmt.Errorf("running in %s: %s", x.Name, lastLine(string(r.Stderr)))
	}
	return x, string(r.Stdout), nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return printable(s, 300)
}

// excludeScript keeps .brine/ (the task's summary) out of the session's
// commits, through the clone's own exclude file.
const excludeScript = `cd /workspace || exit 1
f=$(git rev-parse --git-path info/exclude) || exit 1
mkdir -p "$(dirname "$f")" || exit 1
grep -qx '.brine/' "$f" 2>/dev/null || printf '\n.brine/\n' >> "$f"
`

// PrepareTask readies a new session for a task: .brine/ is never committed.
func (m *Manager) PrepareTask(ctx context.Context, idOrName string) error {
	_, _, err := m.runScript(ctx, idOrName, excludeScript, 20*time.Second)
	return err
}

// summaryScript prints the summary the task's CLI wrote, if it is a plain
// file (not a link out of the clone).
const summaryScript = `f=/workspace/.brine/summary.md
[ -f "$f" ] && [ ! -L "$f" ] && head -c ` + "9000" + ` "$f"
exit 0
`

// TaskSummary reads .brine/summary.md from a session's clone, cut down to
// printable text of a bounded size ("" when there is none). Whatever ran in
// the container wrote it, so it is shown as text only.
func (m *Manager) TaskSummary(ctx context.Context, idOrName string) (string, error) {
	_, out, err := m.runScript(ctx, idOrName, summaryScript, 20*time.Second)
	if err != nil {
		return "", err
	}
	s := cleanBody(out)
	if len(s) > TaskSummaryMax {
		s = strings.ToValidUTF8(s[:TaskSummaryMax], "") + "…"
	}
	return s, nil
}

// commitScript commits whatever the CLI left uncommitted ($1: the message).
// .brine/ stays out (info/exclude). The clone's own identity is used when it
// has one, else Brine's. It prints "clean" or "committed".
const commitScript = `set -e
cd /workspace
git add -A
if git diff --cached --quiet; then echo clean; exit 0; fi
if ! git var GIT_COMMITTER_IDENT >/dev/null 2>&1 || ! git var GIT_AUTHOR_IDENT >/dev/null 2>&1; then
  export GIT_AUTHOR_NAME=Brine GIT_AUTHOR_EMAIL=brine@localhost GIT_COMMITTER_NAME=Brine GIT_COMMITTER_EMAIL=brine@localhost
fi
git -c commit.gpgsign=false commit -q --no-verify -m "$1"
echo committed
`

// CommitAll commits everything left uncommitted in a session's clone, in
// its container, and reports whether there was anything.
func (m *Manager) CommitAll(ctx context.Context, idOrName, message string) (bool, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return false, fmt.Errorf("%w: empty commit message", ErrBadRequest)
	}
	_, out, err := m.runScript(ctx, idOrName, commitScript, time.Minute, message)
	if err != nil {
		return false, fmt.Errorf("committing leftovers: %w", err)
	}
	return strings.TrimSpace(out) == "committed", nil
}

// importScript takes the bundle orch.Publisher.Import left in the session's
// home: github/<default> and from/<name> become remote branches here. $1 the
// default branch; $2 "fresh" starts the session's branch over from it (a new
// clone, where nothing can be lost). The clone's idea of the project moves
// to GitHub's, so the review shows only what the task changed.
const importScript = `set -e
cd /workspace
b=/home/brine/.brine/import.bundle
git fetch -q --no-tags "$b" '+refs/remotes/*:refs/remotes/*'
rm -f "$b"
if [ "$2" = fresh ]; then git reset -q --hard "refs/remotes/github/$1"; fi
git update-ref refs/remotes/host/HEAD "refs/remotes/github/$1"
`

// ApplyImport brings imported branches into a running session's clone.
func (m *Manager) ApplyImport(ctx context.Context, idOrName, defaultBranch string, fresh bool) error {
	mode := "keep"
	if fresh {
		mode = "fresh"
	}
	_, _, err := m.runScript(ctx, idOrName, importScript, 2*time.Minute, defaultBranch, mode)
	return err
}

// Uncommitted reports whether a running session has work it did not commit.
func (m *Manager) Uncommitted(ctx context.Context, idOrName string) (bool, error) {
	_, out, err := m.runScript(ctx, idOrName, `cd /workspace && git status --porcelain | head -1`, 20*time.Second)
	return strings.TrimSpace(out) != "", err
}
