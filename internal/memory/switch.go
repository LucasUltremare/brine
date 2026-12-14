package memory

import (
	"context"
	"sync"
	"time"

	"github.com/LucasUltremare/brine/internal/redact"
)

// Setting keys (in brine.db's settings).
const (
	SettingEnabled = "memory.enabled" // "true" turns memory on; default off
	SettingBrief   = "memory.brief"   // "true": new sessions get a brief; default off
	// SettingBriefProject + project id overrides SettingBrief for a project.
	SettingBriefProject = "memory.brief."
)

// Settings reads Brine's settings (store.Store does).
type Settings interface {
	Setting(ctx context.Context, key string) (value string, ok bool, err error)
}

// Switch is memory as the daemon sees it: off unless memory.enabled is on,
// and opened only then. While it is off nothing is opened or created. The
// zero value and a nil *Switch are off.
type Switch struct {
	Settings Settings
	// Path is memory.db's path (paths.Memory).
	Path    string
	Options Options
	// Known lists the secret values Brine holds (the vault's secrets, its
	// tokens). It is read again at most every 30 seconds.
	Known func(ctx context.Context) []string

	mu      sync.Mutex
	st      *Store
	knownAt time.Time
}

// Enabled reports whether memory is on.
func (w *Switch) Enabled(ctx context.Context) bool {
	if w == nil || w.Settings == nil {
		return false
	}
	v, _, _ := w.Settings.Setting(ctx, SettingEnabled)
	return v == "true"
}

// Store opens memory when it is on; (nil, nil) when it is off.
func (w *Switch) Store(ctx context.Context) (*Store, error) {
	if !w.Enabled(ctx) {
		return nil, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.st == nil {
		opt := w.Options
		if opt.Redactor == nil {
			opt.Redactor = redact.New()
		}
		st, err := Open(w.Path, opt)
		if err != nil {
			return nil, err
		}
		w.st = st
	}
	if w.Known != nil && time.Since(w.knownAt) > 30*time.Second {
		w.st.Redactor().SetKnown(w.Known(ctx))
		w.knownAt = time.Now()
	}
	return w.st, nil
}

// RefreshKnown makes the next Store call read the known secrets again (a
// secret changed).
func (w *Switch) RefreshKnown() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.knownAt = time.Time{}
	w.mu.Unlock()
}

// BriefOn reports whether a project's new sessions get a brief: the
// project's own setting, else the global one, else off.
func (w *Switch) BriefOn(ctx context.Context, projectID string) bool {
	if !w.Enabled(ctx) {
		return false
	}
	if v, ok, _ := w.Settings.Setting(ctx, SettingBriefProject+projectID); ok && v != "" {
		return v == "true"
	}
	v, _, _ := w.Settings.Setting(ctx, SettingBrief)
	return v == "true"
}

// Close closes memory if it was opened.
func (w *Switch) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.st == nil {
		return nil
	}
	err := w.st.Close()
	w.st = nil
	return err
}
