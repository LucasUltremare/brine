# syntax=docker/dockerfile:1
#
# brine-base: the image every Brine session runs in.
# Debian slim + Node LTS + git/tmux/ripgrep + pinned official AI CLIs,
# unprivileged user 1000 ("brine"), project mounted at /workspace.
#
# Build (context = the repository root):
#   docker build -f image/Dockerfile -t brine-base:dev .
#
# No credentials are ever baked in. Secrets reach the CLI only through
# brine-launch's stdin at start time.

# Fully qualified: Podman does not assume docker.io for short names.
ARG GO_IMAGE=docker.io/library/golang:1.27-trixie
ARG NODE_IMAGE=docker.io/library/node:24-trixie-slim

FROM ${GO_IMAGE} AS launch
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/brine-launch ./cmd/brine-launch
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/brine-launch ./cmd/brine-launch

FROM ${NODE_IMAGE}
ARG CLAUDE_CODE_VERSION=2.1.341
ARG CODEX_VERSION=0.176.0
ARG GEMINI_CLI_VERSION=0.73.0
LABEL dev.saltbe.brine="1" \
      org.opencontainers.image.title="brine-base" \
      org.opencontainers.image.description="Saltbe Brine session image"

ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    TERM=xterm-256color \
    NPM_CONFIG_UPDATE_NOTIFIER=false \
    NPM_CONFIG_FUND=false \
    DISABLE_AUTOUPDATER=1 \
    AGY_CLI_DISABLE_AUTO_UPDATE=true \
    CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl git tmux ripgrep less procps openssh-client jq python3 unzip xz-utils \
      dbus dbus-x11 gnome-keyring \
 && rm -rf /var/lib/apt/lists/* \
 # node images ship user 1000 as "node": rename it to "brine"
 && sed -i 's/^node:/brine:/; s#:/home/node:#:/home/brine:#' /etc/passwd \
 && sed -i 's/^node:/brine:/' /etc/group /etc/shadow /etc/gshadow \
 && mv /home/node /home/brine \
 && mkdir -p /workspace /etc/brine \
 && chown 1000:1000 /workspace /home/brine \
 && rm -rf /opt/yarn* /usr/local/bin/yarn /usr/local/bin/yarnpkg

# One CLI per layer: bumping one version re-downloads only that layer. Most
# of the image is these CLIs' own Linux binaries (npm already installs only
# this platform's), so it stays near 1.9 GB with all three.
RUN npm install -g "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" \
 && npm cache clean --force && claude --version
RUN npm install -g "@openai/codex@${CODEX_VERSION}" \
 && npm cache clean --force && codex --version
RUN npm install -g "@google/gemini-cli@${GEMINI_CLI_VERSION}" \
 && npm cache clean --force && gemini --version

# GitHub CLI, pinned and checked against the release's published SHA-256.
# Used for the GitHub sign-in (Settings → Accounts) and, later, publishing.
ARG GH_VERSION=2.107.0
ARG GH_SHA256_AMD64=3ff57ee1d323cf8ccb836f8fa4e59b9490aec0ebf596478e90f2ddd796bbb270
ARG GH_SHA256_ARM64=2aa49071b5cc4665ae6f3af7d513f874fa9a648daf0aa4107f0630444ffbca1f
ARG TARGETARCH
RUN set -eu; \
    case "${TARGETARCH:-$(dpkg --print-architecture)}" in \
      amd64) sum="$GH_SHA256_AMD64"; arch=amd64 ;; \
      arm64) sum="$GH_SHA256_ARM64"; arch=arm64 ;; \
      *) echo "unsupported architecture" >&2; exit 1 ;; \
    esac; \
    f="gh_${GH_VERSION}_linux_${arch}.tar.gz"; \
    curl -fsSLo "/tmp/$f" "https://github.com/cli/cli/releases/download/v${GH_VERSION}/$f"; \
    echo "$sum  /tmp/$f" | sha256sum -c -; \
    tar -xzf "/tmp/$f" -C /tmp; \
    install -m 0755 "/tmp/gh_${GH_VERSION}_linux_${arch}/bin/gh" /usr/local/bin/gh; \
    rm -rf /tmp/gh_*; \
    gh --version

# gitleaks, pinned and checked the same way. Brine scans everything it is
# about to push for secrets and refuses the push if it finds any.
ARG GITLEAKS_VERSION=8.30.1
ARG GITLEAKS_SHA256_AMD64=551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb
ARG GITLEAKS_SHA256_ARM64=e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080
RUN set -eu; \
    case "${TARGETARCH:-$(dpkg --print-architecture)}" in \
      amd64) sum="$GITLEAKS_SHA256_AMD64"; arch=x64 ;; \
      arm64) sum="$GITLEAKS_SHA256_ARM64"; arch=arm64 ;; \
      *) echo "unsupported architecture" >&2; exit 1 ;; \
    esac; \
    f="gitleaks_${GITLEAKS_VERSION}_linux_${arch}.tar.gz"; \
    curl -fsSLo "/tmp/$f" "https://github.com/gitleaks/gitleaks/releases/download/v${GITLEAKS_VERSION}/$f"; \
    echo "$sum  /tmp/$f" | sha256sum -c -; \
    mkdir /tmp/gitleaks && tar -xzf "/tmp/$f" -C /tmp/gitleaks; \
    install -m 0755 /tmp/gitleaks/gitleaks /usr/local/bin/gitleaks; \
    rm -rf /tmp/gitleaks "/tmp/$f"; \
    gitleaks version

# Toolchains the sessions build and test with: Go, copied from the same
# pinned image brine-launch is built in, and pnpm (the monorepo's pinned
# version). Without them a session cannot run its project's checks.
COPY --from=launch /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH
ARG PNPM_VERSION=12.9.0
RUN npm install -g "pnpm@${PNPM_VERSION}" \
 && npm cache clean --force && pnpm --version && go version

# Antigravity CLI (agy), Google's own build, pinned and checked against the
# SHA-512 its release manifest publishes
# (antigravity-cli-auto-updater-…run.app/manifests/linux_<arch>.json, the
# source its official install.sh reads). It lives where user 1000 cannot
# write, so it does not update itself in a session: new versions come with
# a new image.
ARG AGY_VERSION=1.5.28
ARG AGY_BUILD=5974023193100288
ARG AGY_SHA512_AMD64=011437903a2f6ecd91e7ad84730a8601429ae143efdbd3ffe1878147674bd5d083a692d6af5324dd85bb81806d7e78deacf0b97b2cb24e5a75711699597ebc11
ARG AGY_SHA512_ARM64=1e38c0ebd06af60180a5966bbae154679b96dd1532cb90e2ca812ca4b8f0ade8cee7d2fc81a8038424beadd3f557bfdc9b7f69db9ba9fe62806b169326f98d16
RUN set -eu; \
    case "${TARGETARCH:-$(dpkg --print-architecture)}" in \
      amd64) sum="$AGY_SHA512_AMD64"; dir=linux-x64; f=cli_linux_x64.tar.gz ;; \
      arm64) sum="$AGY_SHA512_ARM64"; dir=linux-arm; f=cli_linux_arm64.tar.gz ;; \
      *) echo "unsupported architecture" >&2; exit 1 ;; \
    esac; \
    curl -fsSLo "/tmp/$f" "https://storage.googleapis.com/antigravity-public/antigravity-cli/${AGY_VERSION}-${AGY_BUILD}/$dir/$f"; \
    echo "$sum  /tmp/$f" | sha512sum -c -; \
    mkdir /tmp/agy; tar -xzf "/tmp/$f" -C /tmp/agy antigravity; \
    install -m 0755 /tmp/agy/antigravity /usr/local/bin/agy; \
    rm -rf /tmp/agy "/tmp/$f"; \
    agy --version

# /workspace is always the session's own clone. On macOS file sharing (and
# rootful Docker with a host uid other than 1000) its files are not owned by
# uid 1000, which git would otherwise refuse as "dubious ownership".
RUN git config --system --add safe.directory /workspace \
 && git config --system init.defaultBranch main \
 && git config --system advice.detachedHead false

COPY image/tmux.conf /etc/brine/tmux.conf
# A system keyring for CLIs that keep their sign-in in one (Antigravity).
COPY --chmod=0755 image/brine-keyring /usr/local/bin/brine-keyring
# CLI hooks report working / waiting / done (brine-launch event). System-level
# files, owned by root: the user's own settings still apply on top.
COPY image/etc/claude-managed-settings.json /etc/claude-code/managed-settings.json
COPY image/etc/codex-config.toml /etc/codex/config.toml
COPY image/etc/gemini-settings.json /etc/gemini-cli/settings.json
COPY --from=launch /out/brine-launch /usr/local/bin/brine-launch

USER 1000:1000
WORKDIR /workspace
CMD ["brine-launch", "init"]
