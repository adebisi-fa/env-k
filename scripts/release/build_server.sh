#!/usr/bin/env bash
# Cross-compile the Go API server (change server-go-port, task 12.1) and sign
# every artifact with minisign.
#
#   scripts/release/build_server.sh
#   VERSION=2.5.0 OUT_DIR=/tmp/server MINISIGN_SECRET_KEY=/path/to/minisign.key \
#     scripts/release/build_server.sh
#
# Outputs <out>/envk-server_<version>_<os>_<arch>.tar.gz (binary `envk-server`
# at the archive root, matching the CLI's envk_<version>_<os>_<arch>.tar.gz
# pattern), a .minisig next to each tarball when signed, and SHA256SUMS.
# The CI job is .github/workflows/server-release.yml.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
PKG_DIR="$ROOT/public/app/server"
OUT_DIR="${OUT_DIR:-$ROOT/dist/server}"
VERSION="${VERSION:-$(git -C "$ROOT" describe --always --dirty 2>/dev/null || echo dev)}"
# VERSION reaches a shell command through script -c; keep it to a safe charset.
case "$VERSION" in
  *[!A-Za-z0-9._+-]*) echo "error: invalid VERSION: $VERSION" >&2; exit 1 ;;
esac
TARGETS="${TARGETS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64}"
MINISIGN_SECRET_KEY="${MINISIGN_SECRET_KEY:-}"

mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"
STAGE="$(mktemp -d "${TMPDIR:-/tmp}/envk-server-release.XXXXXX")"
trap 'rm -rf "$STAGE"' EXIT

echo "building envk-server $VERSION into $OUT_DIR"
TARBALLS=""
for target in $TARGETS; do
  os="${target%/*}"
  arch="${target#*/}"
  ext=""
  [ "$os" = "windows" ] && ext=".exe"
  bin_name="envk-server$ext"
  name="envk-server_${VERSION}_${os}_${arch}.tar.gz"
  build_dir="$STAGE/$os-$arch"
  mkdir -p "$build_dir"

  echo "  $os/$arch"
  (
    cd "$PKG_DIR"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
      go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$build_dir/$bin_name" .
  )

  # Archive from the build dir so the binary sits at the archive root.
  tar -czf "$STAGE/$name" -C "$build_dir" "$bin_name"

  if [ -n "$MINISIGN_SECRET_KEY" ]; then
    comment="envk-server $VERSION $os/$arch"
    if [ -n "${MINISIGN_PASSWORD:-}" ] && command -v script >/dev/null 2>&1 &&
       script -qec true /dev/null >/dev/null 2>&1; then
      # encrypted key: feed the passphrase through a pty (minisign reads /dev/tty)
      { sleep 0.5; printf '%s\n' "$MINISIGN_PASSWORD"; } | \
        script -qec "minisign -Sm \"$STAGE/$name\" -s \"$MINISIGN_SECRET_KEY\" -t \"$comment\"" /dev/null >/dev/null
    else
      minisign -Sm "$STAGE/$name" -s "$MINISIGN_SECRET_KEY" -t "$comment"
    fi
  fi
  TARBALLS="$TARBALLS $name"
done

(
  cd "$STAGE"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum $TARBALLS > SHA256SUMS
  else
    shasum -a 256 $TARBALLS > SHA256SUMS
  fi
)

(cd "$STAGE" && mv $TARBALLS SHA256SUMS "$OUT_DIR/")
# Append .minisig per element — "$TARBALLS.minisig" would suffix only the last
# word and re-move the already-moved bare tarballs.
if [ -n "$MINISIGN_SECRET_KEY" ]; then
  sigs=()
  for t in $TARBALLS; do sigs+=("$t.minisig"); done
  (cd "$STAGE" && mv "${sigs[@]}" "$OUT_DIR/")
fi

if [ -n "$MINISIGN_SECRET_KEY" ]; then
  echo "signed artifacts verified with:"
  echo "  minisign -Vm <artifact> -P $(sed -n '2p' "$ROOT/minisign-server.pub")"
else
  echo "MINISIGN_SECRET_KEY not set: artifacts built unsigned"
fi
