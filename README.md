# Brine

Run your AI coding CLIs (Claude Code, Codex, Gemini CLI) as many parallel sessions, each
in its own isolated container with its own copy of the project, and reach them from the
browser, your phone or the terminal. One Go binary, self-hosted, no account needed: it
uses your own CLI subscriptions and everything stays on your computer.

Brine is part of the Saltbe family. The optional Saltbe account (Cloud, Team) is reached
only over HTTP and is off unless configured; without it every feature works locally.

License: [AGPL-3.0](LICENSE). Design notes: [docs/](docs/phase-0-plan.md).

## Layout

```
cmd/brine          daemon (`brine up`) and CLI client
cmd/brine-launch   helper inside every container: tmux + CLI start, secrets on stdin only
internal/env       EnvBackend interface, OCI backend (Podman / Docker / Colima / OrbStack), hardening
internal/gitx      per-session `git clone --local --no-hardlinks`
internal/session   session lifecycle, cap, reconcile, attention states, the Brine agent
internal/orch      MCP server, autonomy modes and approvals, audit log, publish to GitHub
internal/chat      Brine's chat: one headless run of the official CLI per turn, its stream turned into messages
internal/accounts  CLI and GitHub sign-ins (vault, mounted sign-in folders)
internal/store     SQLite state (pure Go driver)
internal/api       control API (Unix socket, owner-only) and the web API: auth, terminal and event WebSockets
internal/term      PTY bridge between a WebSocket and `exec -it … tmux attach`, with flow control
internal/events    in-memory event hub (ring buffer + sequence numbers, resume with ?since=)
internal/saltbe    the optional Saltbe account (OAuth 2 + PKCE client of Saltbe Core; off by default)
internal/notify    Web Push (RFC 8291 encryption, VAPID) and the notifier that turns events into pushes
internal/update    Settings → Updates and `brine update`: fetch, run install.sh, restart in place
internal/web       embedded UI bundle (built from ui/), CSP and cache headers
scripts/           get-release.sh (install a release), get.sh / install.sh (from source), dist.sh (release tarballs)
image/             brine-base Dockerfile, tmux.conf, and the CLIs' system settings (hooks)
ui/                the web UI (Vite, React, Tailwind, xterm.js), embedded into the binary
desktop/           the desktop app (Electron: window and menu bar icon)
docs/              design notes, phase results and the UI mockups
```

## Install

One command (Linux, macOS). It needs Podman (Linux) or Docker, Colima or OrbStack (macOS):

```sh
curl -fsSL https://raw.githubusercontent.com/LucasUltremare/brine/main/scripts/get-release.sh | sh
```

It downloads the `brine` release for your system, checks it against the release's
`SHA256SUMS`, pulls the session image of the same version, and on Linux with systemd runs
Brine as a user service that starts at login. No compiler is needed, and it never uses
sudo. Run it again to update. Options: `sh -s -- --version X.Y.Z`, `--prefix DIR`,
`--runtime podman|docker`, `--no-service`. While the repository is private, sign in with
`gh auth login` and pipe the script from
`gh api -H "Accept: application/vnd.github.raw" repos/LucasUltremare/brine/contents/scripts/get-release.sh`.

Releases are made by `.github/workflows/release.yml` for every `vX.Y.Z` tag: binaries for
Linux and macOS (amd64, arm64) and the session image `ghcr.io/lucasultremare/brine-base`.

### From source

```sh
curl -fsSL https://raw.githubusercontent.com/LucasUltremare/brine/main/scripts/get.sh | sh
```

It gets the source into `~/.local/share/brine-src` (running it again updates), installs
missing build tools with Homebrew on macOS (on Ubuntu/Debian with `sh -s -- --install-deps`:
git, Go, Node 24, pnpm, Docker Engine), and runs `install.sh`.

**Windows** runs Brine inside WSL2 (Linux), and you use it in the Windows browser. In
PowerShell (while the repository is private, download `scripts/get.ps1` and run it with
`powershell -ExecutionPolicy Bypass -File get.ps1`):

```powershell
irm https://raw.githubusercontent.com/LucasUltremare/brine/main/scripts/get.ps1 | iex
```

It installs WSL with Ubuntu when missing (administrator rights, maybe a restart, then run it
again), runs `get.sh --install-deps` inside Ubuntu and starts `brine`. Keep projects inside
WSL (for example `~/code`), not on `/mnt/c`: the Windows disk is slow from Linux. Docker
Engine inside WSL is the recommended runtime; with it, the Brine agent reaches Brine's MCP on
the `docker0` bridge. A native Windows build is not available (the terminal needs ConPTY).

### Updates

Brine checks the branch it was installed from every 6 hours. **Settings → Updates** shows
what changed and updates with one click; `brine update` does the same from a terminal
(`--check` only looks). An update fetches the branch into `~/.local/share/brine-src`, runs
the new `install.sh` (UI, binary, session image), and restarts the daemon on the new
binary in place. Sessions are containers, so they keep running. A source with local changes
is never overwritten: the update stops and says so. A private repository is reached with the
GitHub CLI's sign-in (`gh auth login`), as the install did. Installs from before updates
existed need the install command once more; after that, updates come from Brine itself.
This is for source installs; a release install updates by running `get-release.sh` again.

### CLIs

Claude Code, Codex, Gemini CLI and the Antigravity CLI (`agy`) are in the session image,
pinned (Antigravity's build is checked against the SHA-512 its release manifest publishes).
Antigravity connects with a **Gemini API key**: its Google sign-in is kept in a system
keyring, which containers do not have, so Brine sets `modelProvider: "gemini"` and hands
the key to `agy` as `GEMINI_API_KEY`. It runs in sessions; Brine's chat uses Claude Code,
Codex or Gemini CLI.

From a checkout:

```sh
scripts/install.sh   # builds UI + brine, installs to ~/.local/bin, builds the image
brine doctor         # what is missing, and how to fix it
brine                # start Brine and open it in the browser
```

## Develop

```sh
go test ./...                                         # unit tests, no runtime needed
docker build -f image/Dockerfile -t brine-base:dev .  # or: podman build ...
go run ./cmd/brine up                                 # daemon (foreground)
go run ./cmd/brine project add ~/code/my-repo
go run ./cmd/brine session new --project my-repo --cli shell
go run ./cmd/brine session ls --stats
go run ./cmd/brine bench --project my-repo -n 20
go run ./cmd/brine ui --open                          # sign in to the web UI on this machine
go run ./cmd/brine ask                                # the Brine agent, in this terminal
go run ./cmd/brine mcp                                # connect your own orchestrator (MCP)
```

The MCP endpoint listens on `127.0.0.1:7434` (`--mcp-listen`, `off` disables). The Brine
agent's container reaches it at `host.docker.internal` (Docker, Colima, OrbStack) or
`host.containers.internal` (Podman); on Linux, listen on an address containers can reach.

The web UI lives in [ui/](ui). `pnpm install && pnpm build` builds it into
`internal/web/ui`, and `go build ./cmd/brine` embeds it. For UI work, run the daemon and then
`BRINE_DEV_DAEMON=http://127.0.0.1:7433 pnpm --filter brine-ui dev`.

The web server listens on `127.0.0.1:7433` (`--listen` or `BRINE_LISTEN`) and refuses any
non-loopback address until device pairing exists. `brine ui` prints a sign-in link
(`/auth#t=…`); the page trades it for an HttpOnly, SameSite=Strict cookie. Every request
must name a local `Host` (DNS rebinding), and every non-GET request and WebSocket must come
from the same origin (CSRF).

Web Push uses a VAPID key kept in `<data>/push.key` (made on first start). Push services may
contact the address in `BRINE_PUSH_CONTACT` (default `mailto:brine@localhost`). Pushes only go
to the big browser push services (Google, Mozilla, Apple, Microsoft), and carry a session name
and a link, never terminal output. `brine pair --view` adds a device that can only watch.

The desktop app (window plus menu bar icon) is in [desktop/](desktop).

`BRINE_DATA_DIR` moves all state (database, socket, session clones). `BRINE_RUNTIME`
forces `podman` or `docker`, and `BRINE_IMAGE` sets the session image.

## Rules that the code enforces

- Brine only touches containers that carry its labels **and** whose name it generated
  (`brine-s-<12 hex>`). Cleanup is limited to the daemon's own instance label.
- Containers run as uid 1000 with all capabilities dropped, `no-new-privileges`, a read-only
  root filesystem, and CPU, memory and PID limits. Only the session's clone and home are
  mounted, and runtime sockets can never be mounted.
- Secrets never appear in container argv or env specs (`Spec.Validate` rejects them). They
  reach the CLI only on `brine-launch start`'s (or `brine-launch chat`'s) stdin.
- Brine's chat never calls a model API: each turn runs the official CLI headless
  (`claude -p`, `codex exec`, `gemini -p`) in Brine's machine, with only the Brine MCP
  tools and Brine's own instructions. See [brine-chat.md](docs/brine-chat.md).
- After a container starts, host-side git never runs inside a session clone, because the
  agent controls that clone's config.
