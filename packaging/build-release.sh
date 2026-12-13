#!/usr/bin/env bash
# Build the release files for a version: static tarballs and .deb packages for
# amd64 and arm64, plus SHA256SUMS. Used by the release workflow and runnable
# locally:
#
#   VERSION=1.0.0 ./packaging/build-release.sh
#
# Output: dist/release/
set -euo pipefail

cd "$(dirname "$0")/.."

VERSION="${VERSION:?set VERSION, for example VERSION=1.0.0}"
VERSION="${VERSION#v}"
OUT="dist/release"
rm -rf "$OUT" dist/tar
mkdir -p "$OUT"

for arch in amd64 arm64; do
  name="winnow_${VERSION}_linux_${arch}"
  dir="dist/tar/${name}"
  mkdir -p "$dir"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" -o "$dir/winnow" ./cmd/winnow
  cp LICENSE README.md CHANGELOG.md "$dir/"
  cp packaging/winnow.1 "$dir/"
  cp internal/cli/completions/winnow.bash internal/cli/completions/winnow.zsh internal/cli/completions/winnow.fish "$dir/"
  # Reproducible archives: fixed owner, sorted names, timestamps from the commit.
  tar --sort=name --owner=0 --group=0 --numeric-owner \
      --mtime="@${SOURCE_DATE_EPOCH:-0}" -C dist/tar -czf "$OUT/${name}.tar.gz" "$name"

  ARCH="$arch" VERSION="$VERSION" ./packaging/build-deb.sh
  mv dist/winnow_*_"${arch}".deb "$OUT/"
done

(cd "$OUT" && sha256sum -- * > SHA256SUMS)
echo
ls -l "$OUT"
