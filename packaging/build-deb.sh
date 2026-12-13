#!/usr/bin/env bash
# Build a .deb package for Winnow.
#
#   ./packaging/build-deb.sh                   # version from $VERSION or 0.3.0
#   VERSION=0.4.0 ./packaging/build-deb.sh
#   ARCH=arm64 ./packaging/build-deb.sh        # cross-build (no dpkg-architecture needed)
#
# Output: dist/winnow_<version>_<arch>.deb
set -euo pipefail

cd "$(dirname "$0")/.."

VERSION="${VERSION:-0.3.0}"
# Debian versions must start with a digit.
DEB_VERSION="${VERSION#v}"
case "$DEB_VERSION" in [0-9]*) ;; *) DEB_VERSION="0~${DEB_VERSION}" ;; esac
DEB_VERSION="${DEB_VERSION//_/-}"

if [ -n "${ARCH:-}" ]; then
  : # chosen by the caller (CI uses this to cross-build arm64 on an amd64 runner)
elif command -v dpkg >/dev/null 2>&1; then
  ARCH="$(dpkg --print-architecture)"
else
  case "$(uname -m)" in
    x86_64) ARCH=amd64 ;;
    aarch64) ARCH=arm64 ;;
    *) echo "unsupported architecture $(uname -m)" >&2; exit 1 ;;
  esac
fi
case "$ARCH" in
  amd64) export GOARCH=amd64 ;;
  arm64) export GOARCH=arm64 ;;
  *) echo "unsupported architecture $ARCH" >&2; exit 1 ;;
esac

STAGE="dist/deb/winnow_${DEB_VERSION}_${ARCH}"
rm -rf "$STAGE"
mkdir -p "$STAGE/DEBIAN" \
         "$STAGE/usr/bin" \
         "$STAGE/usr/share/polkit-1/actions" \
         "$STAGE/usr/share/applications" \
         "$STAGE/usr/share/icons/hicolor/scalable/apps" \
         "$STAGE/usr/share/man/man1" \
         "$STAGE/usr/share/bash-completion/completions" \
         "$STAGE/usr/share/zsh/vendor-completions" \
         "$STAGE/usr/share/fish/vendor_completions.d" \
         "$STAGE/usr/share/doc/winnow"

CGO_ENABLED=0 GOOS=linux go build -trimpath \
  -ldflags "-s -w -X main.version=${VERSION}" \
  -o "$STAGE/usr/bin/winnow" ./cmd/winnow

sed 's|@BINPATH@|/usr/bin/winnow|' packaging/io.github.sayam-1705.winnow.policy.in \
  > "$STAGE/usr/share/polkit-1/actions/io.github.sayam-1705.winnow.policy"
sed 's|@BINPATH@|/usr/bin/winnow|' packaging/winnow.desktop.in \
  > "$STAGE/usr/share/applications/winnow.desktop"
cp packaging/winnow.svg "$STAGE/usr/share/icons/hicolor/scalable/apps/winnow.svg"
cp LICENSE "$STAGE/usr/share/doc/winnow/copyright"
cp README.md "$STAGE/usr/share/doc/winnow/README.md"
gzip -9n -c CHANGELOG.md > "$STAGE/usr/share/doc/winnow/changelog.gz"
gzip -9n -c packaging/winnow.1 > "$STAGE/usr/share/man/man1/winnow.1.gz"
cp internal/cli/completions/winnow.bash "$STAGE/usr/share/bash-completion/completions/winnow"
cp internal/cli/completions/winnow.zsh "$STAGE/usr/share/zsh/vendor-completions/_winnow"
cp internal/cli/completions/winnow.fish "$STAGE/usr/share/fish/vendor_completions.d/winnow.fish"

INSTALLED_KB="$(du -sk "$STAGE/usr" | cut -f1)"
cat > "$STAGE/DEBIAN/control" <<EOF
Package: winnow
Version: ${DEB_VERSION}
Section: utils
Priority: optional
Architecture: ${ARCH}
Installed-Size: ${INSTALLED_KB}
Recommends: pkexec | policykit-1
Maintainer: Sayam <sayam2022mondal@gmail.com>
Homepage: https://github.com/sayam-1705/winnow
Description: Safe, explainable system cleanup for Ubuntu
 Winnow finds unused packages, old kernels, caches, logs, Docker leftovers,
 old node_modules, large old files and duplicates. Every item comes with an
 explanation of what it is, why it exists and what happens if it is removed.
 It previews before it deletes, moves your files to the Trash by default, and
 asks for administrator rights only for the few steps that need them.
EOF

chmod 755 "$STAGE/usr/bin/winnow"
find "$STAGE" -type d -exec chmod 755 {} +
find "$STAGE/usr/share" -type f -exec chmod 644 {} +

mkdir -p dist
dpkg-deb --root-owner-group --build "$STAGE" "dist/winnow_${DEB_VERSION}_${ARCH}.deb"
echo "Built dist/winnow_${DEB_VERSION}_${ARCH}.deb"
