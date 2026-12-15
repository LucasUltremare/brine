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
# this platform's), so the image was near 1.9 GB with all three
# (the browser further down adds about 0.27 GB).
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

# A headless browser for the CLIs (open pages, test the web apps they build,
# take screenshots, read docs), through the Playwright MCP server.
#
# Chrome's headless-only build (Chrome for Testing's chrome-headless-shell,
# the one Playwright itself uses), pinned and checked like the CLIs above:
# no GTK, no X server, no UI. About 270 MB unpacked with Playwright MCP and
# its few libraries (120 MB to download). Debian's chromium-headless-shell
# came to about 525 MB: through libgbm1 it pulls in Mesa and LLVM (190 MB).
# Chrome only links libgbm.so.1 and renders with its own SwiftShader, so that
# one library is taken from the libgbm1 package into the browser's folder,
# without Mesa, and the browser is started through a launcher that finds it
# there. Only the en-US locale is kept (the others are 48 MB of UI strings
# a headless browser never shows).
#
# It is in the image, not installed on first use: sessions run as uid 1000
# and cannot install its libraries. Playwright downloads no browser of its
# own; brine-browser-mcp points it at this one. Bump CHROME_VERSION with
# PLAYWRIGHT_MCP_VERSION, to the version its playwright-core names for
# chromium-headless-shell (browsers.json).
ARG CHROME_VERSION=160.0.8195.19
ARG CHROME_SHA256_AMD64=0809928b7d89fff5fbb0f135afd93b950be8d4260631eda83f9ab7bda23e5e2b
ARG CHROME_SHA256_ARM64=ed459b696ed0f854e19facbd7f231b2282f1d707fe0c48d153e8ba4e872c846b
ARG PLAYWRIGHT_MCP_VERSION=0.0.87
RUN set -eu; \
    case "${TARGETARCH:-$(dpkg --print-architecture)}" in \
      amd64) sum="$CHROME_SHA256_AMD64"; dir=linux64; f=chrome-headless-shell-linux64 ;; \
      arm64) sum="$CHROME_SHA256_ARM64"; dir=linux-arm64; f=chrome-headless-shell-linux-arm64 ;; \
      *) echo "unsupported architecture" >&2; exit 1 ;; \
    esac; \
    apt-get update; \
    apt-get install -y --no-install-recommends libnss3 libasound2t64 libdrm2; \
    mkdir /tmp/chrome; cd /tmp/chrome; \
    apt-get download libgbm1; \
    curl -fsSLo "$f.zip" "https://storage.googleapis.com/chrome-for-testing-public/${CHROME_VERSION}/$dir/$f.zip"; \
    echo "$sum  $f.zip" | sha256sum -c -; \
    unzip -q "$f.zip"; \
    mv "$f" /opt/chrome-headless-shell; \
    cd /opt/chrome-headless-shell; \
    dpkg-deb -x /tmp/chrome/libgbm1_*.deb /tmp/chrome/gbm; \
    mkdir lib; cp -a /tmp/chrome/gbm/usr/lib/*/libgbm.so.1* lib/; \
    find locales -type f ! -name en-US.pak -delete; \
    rm -f deb.deps rpm.deps; \
    printf '#!/bin/sh\nLD_LIBRARY_PATH=/opt/chrome-headless-shell/lib exec /opt/chrome-headless-shell/chrome-headless-shell "$@"\n' > chrome; \
    chmod 0755 chrome; \
    cd /; rm -rf /tmp/chrome /var/lib/apt/lists/*; \
    if LD_LIBRARY_PATH=/opt/chrome-headless-shell/lib ldd /opt/chrome-headless-shell/chrome-headless-shell | grep 'not found'; then exit 1; fi; \
    /opt/chrome-headless-shell/chrome --version; \
    PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 npm install -g "@playwright/mcp@${PLAYWRIGHT_MCP_VERSION}"; \
    npm cache clean --force; \
    playwright-mcp --version
COPY --chmod=0755 image/brine-browser-mcp /usr/local/bin/brine-browser-mcp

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
