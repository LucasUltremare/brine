# Brine desktop

The Brine web UI in its own window, with a menu bar (tray) icon. It is a thin Electron shell
around the page the local daemon already serves; everything else lives in `brine`.

- Its own window, without an address bar. Navigation is locked to the local Brine; other
  `https` links open in your browser.
- A menu bar icon (tray on Linux) laid out like `docs/design/menubar.html`, with a "waiting"
  count next to the icon and on the Dock:
  - the computer's name and how many sessions are live, and Settings;
  - "Autopilot is running" with Stop autopilot (back to Assist) when autopilot is on;
  - each session waiting for you, with the prompt it asks about and Allow, Deny and Open. The
    answer is sent only if the session still waits on that same prompt;
  - the live sessions with their state (Working, Live, Running, Paused), and the finished ones
    with Open and Publish… (asks first);
  - New session, Open Brine, Pair a phone, then the disk Brine uses with Clean up.

  It talks only to the local daemon, over its owner-only Unix socket; every change it makes is
  audited by the daemon like one from the web UI. Names from the daemon are cleaned and
  shortened before they reach a menu label.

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
