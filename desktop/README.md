# Brine desktop

The Brine web UI in its own window, with a menu bar (tray) icon. It is a thin Electron shell
around the page the local daemon already serves; everything else lives in `brine`.

- Its own window, without an address bar. Navigation is locked to the local Brine; other
  `https` links open in your browser.
- A menu bar icon with the live sessions (the ones that need you first), a "waiting" count
  next to the icon and on the Dock, and shortcuts to New session, Pair a phone and Storage.
- Native notifications when a session needs you or finishes. Closing the window only hides
  it, so notifications keep coming.
- Starts the daemon (`brine start`) when it is not running. Quitting the app leaves the
  daemon and its sessions running.
- "Open at login" in the menu (off by default).

## Run it

It installs on its own, outside the pnpm workspace, so the monorepo does not download
Electron.

```sh
cd desktop
pnpm run install-app   # pnpm install --ignore-workspace + Electron's binary
pnpm start             # needs `brine` on PATH, or BRINE_BIN=/path/to/brine
```

`BRINE_DATA_DIR` is respected, like the daemon. `pnpm test` runs the helper tests (no
Electron needed).

## Not yet

Signed builds, automatic updates and the Homebrew cask ship with the installer (Phase 6). The
app is not signed, so macOS asks once before opening it.
