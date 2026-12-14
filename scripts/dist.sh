#!/bin/sh
# Release binaries: brine for macOS and Linux (amd64, arm64), as tarballs with
# a SHA256SUMS file, in dist/release.
#
#   scripts/dist.sh VERSION [IMAGE]
#
# IMAGE (for example ghcr.io/owner/brine-base) makes each binary use
# IMAGE:VERSION as its session image; without it, the local brine-base:dev.
# Tarball names carry no version, so .../releases/latest/download/NAME always
# points at the newest (scripts/get-release.sh relies on it); the version is
# in the folder inside and in `brine version`.
#
# Build the web UI first (pnpm --filter brine-ui build). Signing and
# notarization (macOS) are done afterwards by the release job; see the README.
# .github/workflows/release.yml runs this for every brine-v* tag.
set -eu
version="${1:?usage: dist.sh VERSION [IMAGE]}"
image="${2:-}"
commit=$(git rev-parse HEAD 2>/dev/null || true)
ldflags="-s -w -X main.version=$version -X main.commit=$commit"
[ -n "$image" ] && ldflags="$ldflags -X main.defaultImage=$image:$version"
here=$(cd "$(dirname "$0")/.." && pwd)
out="$here/dist/release"
cd "$here"
[ -f internal/web/ui/index.html ] || { echo "build the web UI first (pnpm build)" >&2; exit 1; }
mkdir -p "$out"
for os in darwin linux; do
  for arch in amd64 arm64; do
    name="brine_${os}_${arch}"
    dir="$out/brine_${version}_${os}_${arch}"
    mkdir -p "$dir"
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
      -ldflags "$ldflags" -o "$dir/brine" ./cmd/brine
    cp README.md "$dir/"
    tar -C "$out" -czf "$out/$name.tar.gz" "$(basename "$dir")"
    echo "built $name.tar.gz"
  done
done
cd "$out"
if command -v sha256sum >/dev/null 2>&1; then sha256sum ./*.tar.gz > SHA256SUMS
else shasum -a 256 ./*.tar.gz > SHA256SUMS; fi
cat SHA256SUMS
