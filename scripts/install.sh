#!/bin/sh
# Install Brine from this source tree (macOS and Linux).
#
#   scripts/install.sh [--prefix DIR] [--no-image] [--runtime docker|podman]
#
# Builds the web UI and the `brine` binary, copies it to DIR/bin (default
# ~/.local), builds the session image with your container runtime, and runs
# `brine doctor`. It installs nothing else, starts nothing, and never changes
# your runtime's settings (VMs, contexts, other containers).
set -eu

prefix="$HOME/.local"
image=1
runtime="${BRINE_RUNTIME:-}"
while [ $# -gt 0 ]; do
  case "$1" in
    --prefix) prefix="$2"; shift 2 ;;
    --no-image) image=0; shift ;;
    --runtime) runtime="$2"; shift 2 ;;
    -h|--help) sed -n '2,9p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done

here=$(cd "$(dirname "$0")/.." && pwd)   # the brine source
root="$here"
say() { printf '\n==> %s\n' "$*"; }
need() {
  p=$(command -v "$1" 2>/dev/null) || { echo "Brine needs $1: $2" >&2; exit 1; }
  case "$p" in
    # WSL appends the Windows PATH; a Windows tool cannot build here.
    /mnt/[a-z]/*) echo "Brine needs a Linux $1, but $p is the Windows one: $2" >&2; exit 1 ;;
  esac
}

say "Checking tools"
need git "install git"
need go "install Go (https://go.dev/dl) — the version in go.mod or newer"
need node "install Node.js 24 or newer"
need pnpm "run: corepack enable pnpm"
if [ -z "$runtime" ]; then
  if [ "$(uname -s)" = Linux ] && command -v podman >/dev/null 2>&1; then runtime=podman
  elif command -v docker >/dev/null 2>&1; then runtime=docker
  elif command -v podman >/dev/null 2>&1; then runtime=podman
  fi
fi
if [ "$image" = 1 ] && [ -z "$runtime" ]; then
  echo "No container runtime found. Install Podman (Linux) or Colima / OrbStack / Docker Desktop (macOS)," >&2
  echo "start it, and run this again (or pass --no-image to build the image later)." >&2
  exit 1
fi

say "Building the web UI and brine"
cd "$root"
pnpm install --frozen-lockfile
pnpm --filter brine-ui build
# Stamp the commit, so Settings → Updates knows what this build is.
commit=$(git -C "$root" rev-parse HEAD 2>/dev/null || true)
(cd "$here" && go build -trimpath -ldflags "-X main.commit=$commit" -o dist/brine ./cmd/brine)

say "Installing brine to $prefix/bin"
mkdir -p "$prefix/bin"
# Copy next to it, then rename: a running brine (an update) is replaced
# atomically instead of being written over.
install -m 0755 "$here/dist/brine" "$prefix/bin/.brine.new"
mv -f "$prefix/bin/.brine.new" "$prefix/bin/brine"
case ":$PATH:" in
  *":$prefix/bin:"*) ;;
  *) echo "Add $prefix/bin to your PATH (for example in ~/.zshrc): export PATH=\"$prefix/bin:\$PATH\"" ;;
esac

if [ "$image" = 1 ]; then
  say "Building the session image with $runtime (a few minutes the first time)"
  "$runtime" build -f "$here/image/Dockerfile" -t brine-base:dev "$here"
fi

say "Checking"
BRINE_RUNTIME="$runtime" "$prefix/bin/brine" doctor || true
cat <<'MSG'

Next:
  brine                      start Brine and open it in the browser
  brine project add ~/code/my-repo
  Settings → Accounts        connect Claude Code, Codex, Gemini CLI (your own accounts)
MSG
