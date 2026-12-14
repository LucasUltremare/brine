package session

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/store"
)

// Checkpoint is the state of a session's workspace before an automatic
// answer: a commit holding every file git does not ignore (tracked or not)
// and the HEAD it sat on. Undo puts the files back to it.
type Checkpoint struct {
	Commit string
	Head   string
}

var objectID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// String is how a checkpoint is stored ("commit:head").
func (c Checkpoint) String() string { return c.Commit + ":" + c.Head }

// ParseCheckpoint reads a stored checkpoint.
func ParseCheckpoint(s string) (Checkpoint, bool) {
	commit, head, ok := strings.Cut(s, ":")
	if !ok || !objectID.MatchString(commit) || !objectID.MatchString(head) {
		return Checkpoint{}, false
	}
	return Checkpoint{Commit: commit, Head: head}, true
}

// checkpointScript runs in the session's own container (never host git in a
// session clone), with the workspace as $1. Like `git stash create`, but it
// keeps untracked files too (a separate index, so the CLI's staging is left
// alone). refs/brine/checkpoint keeps the commit from garbage collection.
const checkpointScript = `set -e
cd "$1"
head=$(git rev-parse -q --verify HEAD)
gd=$(cd "$(git rev-parse --git-dir)" && pwd)
idx="$gd/brine-checkpoint-index"
rm -f "$idx"
if [ -f "$gd/index" ]; then cp "$gd/index" "$idx"; fi
GIT_INDEX_FILE="$idx" git add -A
tree=$(GIT_INDEX_FILE="$idx" git write-tree)
rm -f "$idx"
c=$(git -c user.name=Brine -c user.email=brine@localhost -c commit.gpgsign=false commit-tree "$tree" -p "$head" -m "Brine checkpoint")
git update-ref refs/brine/checkpoint "$c"
echo "$c $head"
`

// restoreScript puts the workspace ($1) back to checkpoint $2 on HEAD $3:
// HEAD and tracked files as they were, files created since removed, files
// that were untracked then written back (untracked again). Ignored files
// (dependencies, build output) are left alone.
const restoreScript = `set -e
cd "$1"
git cat-file -e "$2^{commit}"
git reset -q --hard "$3"
git clean -fdq
git read-tree -u --reset "$2"
git reset -q
`

const workspace = "/workspace"

// TakeCheckpoint records the session's workspace before an automatic answer.
func (m *Manager) TakeCheckpoint(ctx context.Context, idOrName string) (Checkpoint, error) {
	x, err := m.st.Session(ctx, idOrName)
	if err != nil {
		return Checkpoint{}, err
	}
	if x.Status != store.StatusRunning {
		return Checkpoint{}, fmt.Errorf("%w: session is %s", ErrConflict, x.Status)
	}
	r, err := m.be.Exec(ctx, x.ContainerName, []string{"sh", "-c", checkpointScript, "brine-checkpoint", workspace}, env.ExecOpts{Timeout: time.Minute})
	if err != nil {
		return Checkpoint{}, err
	}
	if r.Code != 0 {
		return Checkpoint{}, fmt.Errorf("checkpoint: %s", printable(string(r.Stderr), 300))
	}
	// The last line, and nothing but two object ids: the output came from
	// the container.
	out := strings.TrimSpace(string(r.Stdout))
	if i := strings.LastIndexByte(out, '\n'); i >= 0 {
		out = out[i+1:]
	}
	commit, head, _ := strings.Cut(out, " ")
	c, ok := ParseCheckpoint(commit + ":" + head)
	if !ok {
		return Checkpoint{}, errors.New("checkpoint: unexpected output")
	}
	return c, nil
}

// RestoreCheckpoint puts the session's files back to a checkpoint. Commands
// that ran since (installs, network calls, pushes) are not undone.
func (m *Manager) RestoreCheckpoint(ctx context.Context, idOrName string, c Checkpoint) error {
	if _, ok := ParseCheckpoint(c.String()); !ok {
		return fmt.Errorf("%w: bad checkpoint", ErrBadRequest)
	}
	x, err := m.st.Session(ctx, idOrName)
	if err != nil {
		return err
	}
	if x.Status != store.StatusRunning {
		return fmt.Errorf("%w: session is %s", ErrConflict, x.Status)
	}
	r, err := m.be.Exec(ctx, x.ContainerName, []string{"sh", "-c", restoreScript, "brine-restore", workspace, c.Commit, c.Head}, env.ExecOpts{Timeout: 2 * time.Minute})
	if err != nil {
		return err
	}
	m.changes.mu.Lock()
	delete(m.changes.m, x.ID)
	m.changes.mu.Unlock()
	if r.Code != 0 {
		return fmt.Errorf("%w: could not restore the files: %s", ErrConflict, printable(string(r.Stderr), 300))
	}
	return nil
}
