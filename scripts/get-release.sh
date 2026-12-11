#!/bin/sh
# Install or update Brine from its GitHub release (Linux and macOS): no Go,
# Node or pnpm needed, nothing is compiled.
#
#   curl -fsSL https://raw.githubusercontent.com/LucasUltremare/brine/main/scripts/get-release.sh | sh
#
# While the repository is private:
#
#   gh api -H "Accept: application/vnd.github.raw" repos/LucasUltremare/brine/contents/scripts/get-release.sh | sh
#
# get.sh is the other installer: it builds from source (and is the one
# Settings → Updates follows).
#
# Options (after `sh -s --`, or as environment variables):
#   --version X.Y.Z   a given release instead of the latest   (BRINE_VERSION)
#   --prefix DIR      install to DIR/bin, default ~/.local     (BRINE_PREFIX)
#   --runtime NAME    podman or docker, default: the one found  (BRINE_RUNTIME)
#   --no-service      do not set up the background service
#
# It downloads the `brine` binary and checks it against the release's
# SHA256SUMS, pulls the session image of that version, and on Linux with
# systemd runs Brine as a user service that starts at login. It never uses
# sudo and never changes your container runtime's settings.
#
# From a private repository, sign in with the GitHub CLI first (gh auth
# login): the script then downloads through gh.
set -eu

repo="${BRINE_REPO:-LucasUltremare/brine}"
version="${BRINE_VERSION:-}"
prefix="${BRINE_PREFIX:-$HOME/.local}"
runtime="${BRINE_RUNTIME:-}"
service=1
while [ $# -gt 0 ]; do
  case "$1" in
    --version) version="$2"; shift 2 ;;
    --prefix) prefix="$2"; shift 2 ;;
    --runtime) runtime="$2"; shift 2 ;;
    --no-service) service=0; shift ;;
    -h|--help) sed -n '2,27p' "$0" 2>/dev/null || true; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done
version="${version#v}"

say() { printf '\n==> %s\n' "$*"; }
die() { printf 'brine: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) die "Brine runs on Linux and macOS (on Windows, inside WSL)." ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) die "unsupported processor: $(uname -m)" ;;
esac
file="brine_${os}_${arch}.tar.gz"

# A container runtime first: without one Brine cannot run a session.
if [ -z "$runtime" ]; then
  if [ "$os" = linux ] && have podman; then runtime=podman
  elif have docker; then runtime=docker
  elif have podman; then runtime=podman
  fi
fi
if [ -z "$runtime" ]; then
  if [ "$os" = linux ]; then
    die "install Podman first (Debian/Ubuntu: sudo apt install podman; Fedora: sudo dnf install podman), then run this again."
  fi
  die "install a container runtime first (Colima, OrbStack or Docker Desktop), start it, then run this again."
fi
have git || die "install git first, then run this again."

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

# download NAME: fetch a release file into $tmp, by plain HTTPS or, for a
# private repository, through a signed-in GitHub CLI.
tag=""
[ -n "$version" ] && tag="v$version"
download() {
  if [ -n "${BRINE_DOWNLOAD_URL:-}" ]; then url="$BRINE_DOWNLOAD_URL/$1" # a mirror (or a test)
  elif [ -n "$tag" ]; then url="https://github.com/$repo/releases/download/$tag/$1"
  else url="https://github.com/$repo/releases/latest/download/$1"; fi
  if curl -fsSL --retry 2 -o "$tmp/$1" "$url" 2>/dev/null; then return 0; fi
  if have gh && gh auth status >/dev/null 2>&1; then
    gh release download ${tag:+"$tag"} --repo "$repo" --pattern "$1" --dir "$tmp" --clobber && return 0
  fi
  die "could not download $1 from $repo. If the repository is private, run 'gh auth login' first."
}

say "Downloading Brine ${version:-(latest)} for $os/$arch"
download SHA256SUMS
download "$file"
want=$(grep -E "  (\./)?$file\$" "$tmp/SHA256SUMS" | cut -d' ' -f1)
[ -n "$want" ] || die "SHA256SUMS has no entry for $file"
if have sha256sum; then got=$(sha256sum "$tmp/$file" | cut -d' ' -f1)
else got=$(shasum -a 256 "$tmp/$file" | cut -d' ' -f1); fi
[ "$got" = "$want" ] || die "checksum mismatch for $file: the download is not the published one"

say "Installing to $prefix/bin"
mkdir -p "$prefix/bin" "$tmp/x"
tar -xzf "$tmp/$file" -C "$tmp/x"
new=$(find "$tmp/x" -type f -name brine | head -1)
[ -n "$new" ] || die "$file has no brine binary"
chmod 0755 "$new"
# Next to it, then rename: a running brine is replaced atomically.
mv -f "$new" "$prefix/bin/.brine.new"
mv -f "$prefix/bin/.brine.new" "$prefix/bin/brine"
bin="$prefix/bin/brine"
"$bin" version

image=$("$bin" image)
say "Pulling the session image $image (about 2 GB the first time)"
if ! "$runtime" pull "$image"; then
  echo "Could not pull it now; Brine pulls it on start. If the package is private, run: $runtime login ghcr.io" >&2
fi

started=0
if [ "$service" = 1 ] && [ "$os" = linux ] && have systemctl && systemctl --user show-environment >/dev/null 2>&1; then
  unit="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/brine.service"
  say "Setting up the user service ($unit)"
  outside=0
  if ! systemctl --user is-active --quiet brine.service && "$bin" status >/dev/null 2>&1; then
    outside=1
  fi
  mkdir -p "$(dirname "$unit")"
  cat > "$unit" <<UNIT
[Unit]
Description=Brine, AI coding sessions in containers
After=network-online.target

[Service]
ExecStart=$bin up --runtime $runtime
Restart=on-failure
RestartSec=3
Environment=PATH=$prefix/bin:/usr/local/bin:/usr/bin:/bin
Environment=BRINE_RUNTIME=$runtime

[Install]
WantedBy=default.target
UNIT
  systemctl --user daemon-reload
  systemctl --user enable brine.service >/dev/null 2>&1 || true
  if [ "$outside" = 1 ]; then
    echo "Brine is already running outside the service, so the service was not started." >&2
    echo "Stop that Brine (or restart this computer), then run: systemctl --user restart brine" >&2
  elif systemctl --user restart brine.service; then
    started=1
  else
    echo "The service did not start; see: journalctl --user -u brine" >&2
  fi
  echo "To keep Brine running while you are logged out: loginctl enable-linger $(id -un)"
fi

say "Checking"
BRINE_RUNTIME="$runtime" "$bin" doctor || true

case ":$PATH:" in
  *":$prefix/bin:"*) ;;
  *) printf '\nAdd %s/bin to your PATH, for example in ~/.bashrc:\n  export PATH="%s/bin:$PATH"\n' "$prefix" "$prefix" ;;
esac
if [ "$started" = 1 ]; then
  cat <<'MSG'

Brine is running and starts with your session. Next:
  brine ui --open            open Brine in the browser (this computer signs in by itself)
  Settings → Accounts        connect Claude Code, Codex, Gemini CLI (your own accounts)
  Run this script again to update.
MSG
else
  cat <<'MSG'

Next:
  brine                      start Brine and open it in the browser
  Settings → Accounts        connect Claude Code, Codex, Gemini CLI (your own accounts)
  Run this script again to update.
MSG
fi
