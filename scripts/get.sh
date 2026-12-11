#!/bin/sh
# Install (or update) Brine with one command:
#
#   curl -fsSL https://raw.githubusercontent.com/LucasUltremare/brine/main/scripts/get.sh | sh
#
# While the repository is private, fetch it with the GitHub CLI instead:
#
#   gh api -H "Accept: application/vnd.github.raw" repos/LucasUltremare/brine/contents/scripts/get.sh | sh
#
# On Windows, use get.ps1 (it sets up WSL2 and runs this inside Ubuntu).
#
# It gets the source (git clone, or pull when already there), installs the
# build tools with Homebrew on macOS when they are missing (on Ubuntu/Debian
# and WSL, with --install-deps: apt, Node from nodejs.org, Docker Engine), runs
# scripts/install.sh: builds the UI and `brine` into ~/.local/bin and the
# session image with your container runtime. Options after `sh -s --` go to
# install.sh (for example: | sh -s -- --no-image).
#
# BRINE_SRC   where the source goes (default ~/.local/share/brine-src)
# BRINE_REF   branch or tag (default main)

set -eu

REPO="LucasUltremare/brine"

say() { printf '\n==> %s\n' "$*"; }
die() {
  printf 'brine: %s\n' "$*" >&2
  exit 1
}
# WSL appends the Windows PATH, so a Windows tool (an npm-installed pnpm, for
# example) can answer first; it cannot build here, so it does not count.
have() {
  p=$(command -v "$1" 2>/dev/null) || return 1
  case "$p" in /mnt/[a-z]/*) return 1 ;; esac
}

# Ubuntu/Debian (also WSL): git and Go from apt, Node 24 from nodejs.org
# (checksum checked) into ~/.local, pnpm through corepack, Docker Engine from
# Docker's own install script. Asks for sudo.
install_deps_linux() {
  have apt-get || die "--install-deps works on Debian and Ubuntu (apt). Install git, Go 1.21+, Node 24+, pnpm and Podman or Docker yourself."
  say "Installing git and Go with apt (sudo)"
  sudo apt-get update -qq
  sudo apt-get install -y -qq git curl ca-certificates xz-utils golang-go >/dev/null
  gov=$(go env GOVERSION 2>/dev/null | sed 's/^go//')
  case "$gov" in
    1.2[1-9]*|1.[3-9][0-9]*) ;;
    *) die "Go $gov from apt is too old (1.21+ needed). Install a newer Go from https://go.dev/dl and run this again." ;;
  esac

  node_ok=0
  if have node && [ "$(node -p 'process.versions.node.split(".")[0]')" -ge 24 ]; then node_ok=1; fi
  if [ "$node_ok" = 0 ]; then
    case "$(uname -m)" in
      x86_64) narch=x64 ;;
      aarch64|arm64) narch=arm64 ;;
      *) die "no Node build for $(uname -m)" ;;
    esac
    say "Installing Node 24 into ~/.local (from nodejs.org, checksum checked)"
    base="https://nodejs.org/dist/latest-v24.x"
    tmp=$(mktemp -d)
    curl -fsSL "$base/SHASUMS256.txt" -o "$tmp/SHASUMS256.txt"
    file=$(grep -o "node-v24[0-9.]*-linux-$narch.tar.xz" "$tmp/SHASUMS256.txt" | head -1)
    [ -n "$file" ] || die "could not find Node 24 for linux-$narch"
    curl -fsSL "$base/$file" -o "$tmp/$file"
    (cd "$tmp" && grep " $file\$" SHASUMS256.txt | sha256sum -c - >/dev/null) || die "Node download failed its checksum"
    mkdir -p "$HOME/.local/lib" "$HOME/.local/bin"
    tar -xJf "$tmp/$file" -C "$HOME/.local/lib"
    dir="$HOME/.local/lib/${file%.tar.xz}"
    for b in node npm npx corepack; do ln -sf "$dir/bin/$b" "$HOME/.local/bin/$b"; done
    PATH="$HOME/.local/bin:$PATH"
  fi

  if ! have docker && ! have podman; then
    say "Installing Docker Engine (Docker's install script, sudo)"
    curl -fsSL https://get.docker.com -o /tmp/get-docker.sh
    sudo sh /tmp/get-docker.sh >/dev/null
    sudo usermod -aG docker "$(id -un)"
    sudo systemctl enable --now docker 2>/dev/null || sudo service docker start || true
    need_relogin=1
  fi
}

# Everything runs from main(), so the whole script is read before any command
# can consume the rest of it from stdin (curl | sh).
main() {
  src="${BRINE_SRC:-${XDG_DATA_HOME:-$HOME/.local/share}/brine-src}"
  ref="${BRINE_REF:-main}"
  os=$(uname -s)
  need_relogin=0
  deps=0
  rest="" # the other options are install.sh's
  for a in "$@"; do
    case "$a" in
      --install-deps) deps=1 ;;
      *) rest="$rest $a" ;;
    esac
  done
  PATH="$HOME/.local/bin:$PATH"
  if [ "$deps" = 1 ] && [ "$os" = Linux ]; then install_deps_linux; fi

  say "Checking build tools"
  missing=""
  have git || missing="$missing git"
  have go || missing="$missing go"
  have node || missing="$missing node"
  if [ -n "$missing" ]; then
    if [ "$os" = Darwin ] && have brew; then
      say "Installing with Homebrew:$missing"
      # shellcheck disable=SC2086
      brew install $missing
    elif [ "$os" = Darwin ]; then
      die "missing:$missing. Install Homebrew (https://brew.sh) and run this again, or install them yourself."
    else
      die "missing:$missing. Run this again with --install-deps (Ubuntu/Debian, WSL), or install them yourself: Go 1.21+ (it fetches the exact version itself), Node 24+."
    fi
  fi
  node_major=$(node -p 'process.versions.node.split(".")[0]')
  [ "$node_major" -ge 24 ] || die "Node $node_major is too old: Brine needs Node 24 or newer."
  if ! have pnpm; then
    if have corepack; then
      corepack enable pnpm 2>/dev/null || corepack enable --install-directory "$HOME/.local/bin" pnpm
      PATH="$HOME/.local/bin:$PATH"
    elif [ "$os" = Darwin ] && have brew; then
      brew install pnpm
    else
      die "pnpm is missing: npm install -g pnpm (or corepack enable pnpm)."
    fi
  fi
  have pnpm || die "pnpm is still not on PATH (add ~/.local/bin to PATH and run this again)."

  if ! have docker && ! have podman; then
    if [ "$os" = Darwin ]; then
      die "no container runtime. Install one and start it, for example: brew install colima docker && colima start --cpu 4 --memory 8. Then run this again."
    fi
    die "no container runtime. Run this again with --install-deps (Ubuntu/Debian, WSL), or install Podman (rootless) or Docker yourself."
  fi

  if [ -d "$src/.git" ]; then
    say "Updating the source in $src"
    git -C "$src" fetch --depth 1 origin "$ref"
    git -C "$src" checkout -q -B "$ref" FETCH_HEAD
  else
    say "Getting the source into $src"
    mkdir -p "$(dirname "$src")"
    if have gh && gh auth status >/dev/null 2>&1; then
      gh repo clone "$REPO" "$src" -- --depth 1 --branch "$ref"
    else
      git clone --depth 1 --branch "$ref" "https://github.com/$REPO.git" "$src" ||
        die "could not clone $REPO. While it is private, sign in first: gh auth login"
    fi
  fi

  if [ "$need_relogin" = 1 ]; then
    # This shell is not in the docker group yet: build the image with sudo.
    # shellcheck disable=SC2086
    sh "$src/scripts/install.sh" --no-image $rest
    case " $rest " in *" --no-image "*) ;; *)
      say "Building the session image (sudo docker, a few minutes)"
      sudo docker build -f "$src/image/Dockerfile" -t brine-base:dev "$src" ;;
    esac
    say "Docker was just installed: open a new terminal (on Windows: run 'wsl --shutdown' in PowerShell, then reopen Ubuntu) before running brine."
  else
    # shellcheck disable=SC2086
    sh "$src/scripts/install.sh" $rest
  fi
}

main "$@"
