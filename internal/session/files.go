package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/LucasUltremare/brine/internal/env"
)

// Files a person hands to a session: a pasted screenshot, a dropped log. They
// go into the container's /tmp, which is memory: never into the project's
// clone, never on this computer's disk. Each one is removed after FileTTL, and
// all of them when the container stops.

const (
	// FilesDir is where they are, in the container. Must match brine-launch.
	FilesDir = "/tmp/brine-files"
	// MaxFile is the biggest file accepted.
	MaxFile = 20 << 20
	// FileTTL is how long one stays.
	FileTTL = time.Hour
)

// filePathRe is every path AddFile returns, and nothing else.
var filePathRe = regexp.MustCompile(`^` + FilesDir + `/[0-9a-f]{8}/[A-Za-z0-9_][A-Za-z0-9._-]{0,79}$`)

// ValidFile reports whether p is a path AddFile could have returned.
func ValidFile(p string) bool { return filePathRe.MatchString(p) }

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// fileName makes a name safe to type in a shell and to show to a CLI,
// keeping its extension.
func fileName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.TrimLeft(unsafeName.ReplaceAllString(name, "-"), "-.")
	ext := path.Ext(name)
	if len(ext) > 12 {
		ext = ""
	}
	stem := strings.TrimRight(strings.TrimSuffix(name, ext), "-.")
	if len(stem) > 60 {
		stem = stem[:60]
	}
	if stem == "" {
		stem = "file"
	}
	return stem + ext
}

// putFile runs in the container: $1 folder, $2 name, $3 size, $4 seconds to
// keep it. The container's own process removes it, so a restart of Brine
// does not leave files behind.
const putFile = `set -eu
umask 077
mkdir -p "$1"
cat > "$1/$2"
if [ "$(wc -c < "$1/$2")" -ne "$3" ]; then rm -rf "$1"; echo "the file did not arrive whole" >&2; exit 1; fi
(sleep "$4"; rm -rf "$1") </dev/null >/dev/null 2>&1 &
`

// AddFile puts data in a running session and returns its path there.
func (m *Manager) AddFile(ctx context.Context, idOrName, name string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("%w: the file is empty", ErrBadRequest)
	}
	if len(data) > MaxFile {
		return "", fmt.Errorf("%w: the file is too big (at most %d MB)", ErrBadRequest, MaxFile>>20)
	}
	x, err := m.runningSession(ctx, idOrName)
	if err != nil {
		return "", err
	}
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	dir := FilesDir + "/" + hex.EncodeToString(b)
	name = fileName(name)
	r, err := m.be.Exec(ctx, x.ContainerName,
		[]string{"sh", "-c", putFile, "sh", dir, name, fmt.Sprint(len(data)), fmt.Sprint(int(FileTTL.Seconds()))},
		env.ExecOpts{Stdin: bytes.NewReader(data), Timeout: 2 * time.Minute})
	if err != nil {
		return "", err
	}
	if r.Code != 0 {
		return "", fmt.Errorf("adding the file: %s", strings.TrimSpace(string(r.Stderr)))
	}
	return dir + "/" + name, nil
}

// CopyFile hands a file that was added to one session to another one.
func (m *Manager) CopyFile(ctx context.Context, from, file, to string) (string, error) {
	if !ValidFile(file) {
		return "", fmt.Errorf("%w: not an attached file: %q", ErrBadRequest, file)
	}
	x, err := m.runningSession(ctx, from)
	if err != nil {
		return "", err
	}
	r, err := m.be.Exec(ctx, x.ContainerName, []string{"cat", file}, env.ExecOpts{Timeout: time.Minute, MaxBytes: MaxFile + 1})
	if err != nil {
		return "", err
	}
	if r.Code != 0 {
		return "", errors.New("the file is gone: attached files are removed once Brine has answered")
	}
	return m.AddFile(ctx, to, path.Base(file), r.Stdout)
}
