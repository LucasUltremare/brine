package session

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/LucasUltremare/brine/internal/paths"
	"github.com/LucasUltremare/brine/internal/store"
)

// Event types for organizing.
const (
	EventFoldersChanged = "folders.changed"
	EventProjectUpdated = "project.updated"
)

func (m *Manager) publish(typ string, v any) {
	if m.events != nil {
		m.events.Publish(typ, v)
	}
}

func (m *Manager) emitFolders(ctx context.Context) {
	if fs, err := m.st.Folders(ctx); err == nil {
		m.publish(EventFoldersChanged, fs)
	}
}

func cleanFolderName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 40 || strings.ContainsAny(name, "\x00\r\n\t") {
		return "", fmt.Errorf("%w: a folder name has 1 to 40 characters on one line", ErrBadRequest)
	}
	return name, nil
}

func mapStoreErr(err error) error {
	if errors.Is(err, store.ErrInvalid) {
		return errors.Join(ErrBadRequest, err)
	}
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return fmt.Errorf("%w: unknown folder", ErrBadRequest)
	}
	return err
}

// Folders lists folders.
func (m *Manager) Folders(ctx context.Context) ([]store.Folder, error) { return m.st.Folders(ctx) }

// AddFolder creates a folder, optionally inside a top-level one.
func (m *Manager) AddFolder(ctx context.Context, name, parentID string) (store.Folder, error) {
	name, err := cleanFolderName(name)
	if err != nil {
		return store.Folder{}, err
	}
	f := store.Folder{ID: newID("f-"), Name: name, ParentID: parentID, CreatedAt: time.Now()}
	if err := m.st.AddFolder(ctx, f); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return f, fmt.Errorf("%w: unknown parent folder", ErrBadRequest)
		}
		return f, mapStoreErr(err)
	}
	m.emitFolders(ctx)
	return f, nil
}

// UpdateFolder renames or reorders a folder.
func (m *Manager) UpdateFolder(ctx context.Context, id, name string, position int) error {
	name, err := cleanFolderName(name)
	if err != nil {
		return err
	}
	if err := m.st.UpdateFolder(ctx, id, name, position); err != nil {
		return err
	}
	m.emitFolders(ctx)
	return nil
}

// DeleteFolder removes a folder (and its subfolders). Projects and sessions
// inside go back to the top level; nothing is deleted.
func (m *Manager) DeleteFolder(ctx context.Context, id string) error {
	if err := m.st.DeleteFolder(ctx, id); err != nil {
		return err
	}
	m.emitFolders(ctx)
	// Unfiled items changed too: resend them so clients stay in sync.
	if ps, err := m.st.Projects(ctx); err == nil {
		for _, p := range ps {
			m.publish(EventProjectUpdated, p)
		}
	}
	if ss, err := m.st.Sessions(ctx, false); err == nil {
		for _, x := range ss {
			m.emit(ctx, x)
		}
	}
	return nil
}

// MoveProject files a project under a folder ("" for the top level).
func (m *Manager) MoveProject(ctx context.Context, idOrName, folderID string) (store.Project, error) {
	p, err := m.st.Project(ctx, idOrName)
	if err != nil {
		return p, err
	}
	if err := m.st.SetProjectFolder(ctx, p.ID, folderID); err != nil {
		return p, mapStoreErr(err)
	}
	p.FolderID = folderID
	m.publish(EventProjectUpdated, p)
	return p, nil
}

// MoveSession files a session under a folder ("" for the top level).
func (m *Manager) MoveSession(ctx context.Context, idOrName, folderID string) (store.Session, error) {
	x, err := m.st.Session(ctx, idOrName)
	if err != nil {
		return x, err
	}
	if err := m.st.SetSessionFolder(ctx, x.ID, folderID); err != nil {
		return x, mapStoreErr(err)
	}
	x.FolderID = folderID
	m.emit(ctx, x)
	return x, nil
}

// ---------- disk usage ----------

// Usage is the estimated disk use of Brine's data, in bytes.
type Usage struct {
	Sessions map[string]int64 `json:"sessions"` // session id -> workspace + home
	Live     int64            `json:"live"`     // sessions not in the trash
	Trash    int64            `json:"trash"`
	Spares   int64            `json:"spares"`
	Total    int64            `json:"total"`
	At       time.Time        `json:"at"`
}

type usageCache struct {
	mu   sync.Mutex
	last Usage
	busy bool
}

// usageTTL bounds how stale a usage estimate can be. Walking big workspaces
// is not free, so callers share one recent result.
const usageTTL = time.Minute

// DiskUsage estimates disk use per session, for the trash and for spare
// clones. Results are cached for a minute.
func (m *Manager) DiskUsage(ctx context.Context) (Usage, error) {
	m.usage.mu.Lock()
	if !m.usage.last.At.IsZero() && time.Since(m.usage.last.At) < usageTTL {
		u := m.usage.last
		m.usage.mu.Unlock()
		return u, nil
	}
	m.usage.mu.Unlock()

	sessions, err := m.st.Sessions(ctx, false)
	if err != nil {
		return Usage{}, err
	}
	u := Usage{Sessions: map[string]int64{}, At: time.Now()}
	for _, x := range sessions {
		n := dirSize(paths.SessionDir(m.cfg.DataDir, x.ID))
		u.Sessions[x.ID] = n
		if x.Status == store.StatusTrashed {
			u.Trash += n
		} else {
			u.Live += n
		}
	}
	u.Spares = dirSize(m.sparesRoot())
	u.Total = u.Live + u.Trash + u.Spares
	m.usage.mu.Lock()
	m.usage.last = u
	m.usage.mu.Unlock()
	return u, nil
}

// InvalidateUsage drops the cached estimate (after a delete or cleanup).
func (m *Manager) InvalidateUsage() {
	m.usage.mu.Lock()
	m.usage.last = Usage{}
	m.usage.mu.Unlock()
}

// dirSize sums allocated blocks (not apparent sizes), never following links.
func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			total += int64(st.Blocks) * 512
		} else {
			total += info.Size()
		}
		return nil
	})
	return total
}

// EventProjectRemoved fires when a project is forgotten. Data: {"id": ...}.
const EventProjectRemoved = "project.removed"

// RenameProject gives a project a new name. Its sessions keep theirs.
func (m *Manager) RenameProject(ctx context.Context, idOrName, name string) (store.Project, error) {
	p, err := m.st.Project(ctx, idOrName)
	if err != nil {
		return p, err
	}
	if p.Name == AgentProject {
		return p, fmt.Errorf("%w: Brine's own project cannot be renamed", ErrBadRequest)
	}
	if !nameRe.MatchString(name) {
		return p, fmt.Errorf("%w: project name must match %s", ErrBadRequest, nameRe)
	}
	if name == AgentProject {
		return p, fmt.Errorf("%w: %s is Brine's own project", ErrConflict, name)
	}
	if err := m.st.RenameProject(ctx, p.ID, name); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return p, fmt.Errorf("%w: a project named %s already exists", ErrConflict, name)
		}
		return p, err
	}
	p.Name = name
	m.publish(EventProjectUpdated, p)
	// Session views carry the project's name.
	if ss, err := m.st.Sessions(ctx, false); err == nil {
		for _, x := range ss {
			if x.ProjectID == p.ID {
				m.emit(ctx, x)
			}
		}
	}
	return p, nil
}

// RemoveProject forgets a project. Its folder on disk is left alone. It is
// refused while the project has sessions, in the trash too.
func (m *Manager) RemoveProject(ctx context.Context, idOrName string) error {
	p, err := m.st.Project(ctx, idOrName)
	if err != nil {
		return err
	}
	if p.Name == AgentProject {
		return fmt.Errorf("%w: Brine's own project cannot be removed", ErrBadRequest)
	}
	n, err := m.st.ProjectSessions(ctx, p.ID)
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: %s still has %d session(s), counting the trash: delete them first", ErrConflict, p.Name, n)
	}
	if err := m.st.DeleteProject(ctx, p.ID); err != nil {
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			return fmt.Errorf("%w: %s still has sessions", ErrConflict, p.Name)
		}
		return err
	}
	m.spareMu.Lock()
	dirs := m.spares[p.ID]
	delete(m.spares, p.ID)
	m.spareMu.Unlock()
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
	_ = os.RemoveAll(filepath.Join(m.sparesRoot(), p.ID))
	m.publish(EventProjectRemoved, map[string]string{"id": p.ID})
	return nil
}
