package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/LucasUltremare/brine/internal/env"
	"github.com/LucasUltremare/brine/internal/paths"
	"github.com/LucasUltremare/brine/internal/store"
)

// "Bring my CLI setup into sessions": Brine has no memory of its own; people
// use their CLI's own instructions, agents, commands and skills. With this
// setting on (it is off by default), a new or restarted session gets those
// items from the user's home on the host, read-only and by path, for the CLI
// it runs (env.SetupItems). Nothing else is mounted: no sign-ins, no settings
// files, no whole CLI folder. Brine never opens or reads these files; it only
// Lstats them to see that they exist and what they are.

// SettingHostSetup turns the setting on ("true"); unset or anything else is off.
const SettingHostSetup = "sessions.host_setup"

// HostSetup reports whether sessions get the user's CLI setup.
func (m *Manager) HostSetup(ctx context.Context) bool {
	v, ok, err := m.st.Setting(ctx, SettingHostSetup)
	return err == nil && ok && v == "true"
}

// hostHomes lists the homes to look in, in order: the user's home, and on
// WSL also their Windows home, where people who run Brine in WSL usually
// keep their CLI setup. Each CLI's setup comes from the first home that has
// its folder (setupFrom).
func (m *Manager) hostHomes() []string {
	if m.cfg.HostHome != "" {
		return []string{m.cfg.HostHome}
	}
	h, _ := os.UserHomeDir()
	homes := []string{h}
	if w := windowsHome(); w != "" {
		homes = append(homes, w)
	}
	return homes
}

// setupFrom returns cli's setup items from the first of homes that has the
// CLI's folder (~/.claude for example) as a real folder, not a link.
func setupFrom(homes []string, cli string) []env.Mount {
	items := env.SetupItems[cli]
	if len(items) == 0 {
		return nil
	}
	dir, _, _ := strings.Cut(items[0], "/")
	for _, h := range homes {
		if h == "" {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(h, dir)); err == nil && fi.IsDir() {
			return setupItems(h, cli)
		}
	}
	return nil
}

// setupItems lists the items of cli's setup that exist under home, as
// read-only mounts at the same paths under the container's home. It only
// Lstats: an item (or its CLI folder, ~/.claude for example) that is a
// symbolic link is skipped rather than followed, so a link cannot pull in
// some other file of the host; so is an item of the wrong kind (a folder
// where a file is expected) and a path the mount syntax cannot carry.
func setupItems(home, cli string) []env.Mount {
	home = filepath.Clean(home)
	if home == "" || !strings.HasPrefix(home, "/") || strings.ContainsAny(home, ",\n\x00") {
		return nil
	}
	var out []env.Mount
	for _, rel := range env.SetupItems[cli] {
		dir, _, _ := strings.Cut(rel, "/")
		if fi, err := os.Lstat(filepath.Join(home, dir)); err != nil || !fi.IsDir() { // a link is not IsDir
			continue
		}
		fi, err := os.Lstat(filepath.Join(home, rel))
		if err != nil {
			continue
		}
		if wantFile := strings.HasSuffix(rel, ".md"); wantFile && !fi.Mode().IsRegular() || !wantFile && !fi.IsDir() {
			continue
		}
		out = append(out, env.Mount{Source: path.Join(home, rel), Target: env.HomeDir + "/" + rel, ReadOnly: true, Setup: true})
	}
	return out
}

// setupMounts returns the setup mounts session x gets on top of base (its
// other mounts), and makes their mount points. The Brine agent gets none:
// its instructions are its own. Neither does a session when the setting is off.
func (m *Manager) setupMounts(ctx context.Context, x store.Session, base []env.Mount) []env.Mount {
	if !m.HostSetup(ctx) || m.IsAgent(ctx, x) {
		return nil
	}
	var out []env.Mount
	for _, sm := range setupFrom(m.hostHomes(), x.CLI) {
		if err := mountPoint(base, sm.Target, strings.HasSuffix(sm.Target, ".md")); err != nil {
			continue // left out rather than failing the session
		}
		out = append(out, sm)
	}
	return out
}

// mountPoint makes target exist (an empty file or folder) inside the host
// folder of the mount in base that holds it: the session's home, or the
// Codex sign-in folder at ~/.codex. Runtimes create a missing mount point
// themselves, but rootful Docker would leave it owned by root in the user's
// folder. Those folders are written by the container, so nothing here
// follows a link: an existing link (or wrong kind) refuses the item, and
// os.Root keeps every step inside the folder even if one is swapped for a
// link meanwhile. A new file is made with O_EXCL, which never follows one.
func mountPoint(base []env.Mount, target string, file bool) error {
	var holder *env.Mount
	for i, b := range base {
		if strings.HasPrefix(target, b.Target+"/") && (holder == nil || len(b.Target) > len(holder.Target)) {
			holder = &base[i]
		}
	}
	if holder == nil {
		return errors.New("no mount holds " + target)
	}
	r, err := os.OpenRoot(holder.Source)
	if err != nil {
		return err
	}
	defer r.Close()
	parts := strings.Split(strings.TrimPrefix(target, holder.Target+"/"), "/")
	cur := ""
	for i, p := range parts {
		cur = path.Join(cur, p)
		isFile := file && i == len(parts)-1
		fi, err := r.Lstat(cur)
		switch {
		case err == nil:
			if fi.Mode()&fs.ModeSymlink != 0 || isFile && !fi.Mode().IsRegular() || !isFile && !fi.IsDir() {
				return fmt.Errorf("%s is in the way", cur)
			}
		case !errors.Is(err, fs.ErrNotExist):
			return err
		case isFile:
			f, err := r.OpenFile(cur, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return err
			}
			_ = f.Close()
		default:
			if err := r.Mkdir(cur, 0o700); err != nil {
				return err
			}
		}
	}
	return nil
}

// setupMark records which setup mounts a session's container was made with,
// so a restart knows when the container must be made again (a stopped
// container keeps its mounts). It lives in the session folder, which no
// container mounts.
func (m *Manager) setupMarkFile(id string) string {
	return filepath.Join(paths.SessionDir(m.cfg.DataDir, id), "setup-mounts")
}

func setupFingerprint(ms []env.Mount) string {
	h := sha256.New()
	n := 0
	for _, mt := range ms {
		if mt.Setup {
			fmt.Fprintf(h, "%s\x00%s\n", mt.Source, mt.Target)
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func (m *Manager) readSetupMark(id string) string {
	b, _ := os.ReadFile(m.setupMarkFile(id))
	return strings.TrimSpace(string(b))
}

func (m *Manager) writeSetupMark(id, mark string) {
	if mark == "" {
		_ = os.Remove(m.setupMarkFile(id))
		return
	}
	_ = os.WriteFile(m.setupMarkFile(id), []byte(mark+"\n"), 0o600)
}

// createContainer creates (and starts) session x's container from its
// current spec.
func (m *Manager) createContainer(ctx context.Context, x store.Session) error {
	sp := m.spec(x)
	if err := m.be.Create(ctx, sp); err != nil {
		return err
	}
	m.writeSetupMark(x.ID, setupFingerprint(sp.Mounts))
	return nil
}

// startContainer starts a stopped session's container. When the CLI setup it
// should get changed (the setting, or the items on the host), the container
// is made again from the current spec: its clone and home are mounts, its
// root filesystem is read-only and /tmp was cleared by the stop anyway, so
// nothing is lost.
func (m *Manager) startContainer(ctx context.Context, x store.Session) error {
	sp := m.spec(x)
	if setupFingerprint(sp.Mounts) == m.readSetupMark(x.ID) {
		return m.be.Start(ctx, x.ContainerName)
	}
	_ = m.be.Remove(ctx, x.ContainerName)
	if err := m.be.Create(ctx, sp); err != nil {
		return err
	}
	m.writeSetupMark(x.ID, setupFingerprint(sp.Mounts))
	return nil
}
