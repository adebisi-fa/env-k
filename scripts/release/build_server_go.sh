#!/usr/bin/env bash
# Cross-compile the Go API server (change server-go-port, task 12.1) and sign
# every artifact with minisign.
#
#   scripts/release/build_server_go.sh
#   VERSION=2.5.0 OUT_DIR=/tmp/server MINISIGN_SECRET_KEY=/path/to/minisign.key \
#     scripts/release/build_server_go.sh
#
# Outputs <out>/envkey-server-<os>-<arch>[.exe], a .minisig next to each binary
# when signed, and SHA256SUMS. The CI job is
# .github/workflows/server-go-release.yml.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
PKG_DIR="$ROOT/public/app/server-go"
OUT_DIR="${OUT_DIR:-$ROOT/dist/server-go}"
VERSION="${VERSION:-$(git -C "$ROOT" describe --always --dirty 2>/dev/null || echo dev)}"
# VERSION reaches a shell command through script -c; keep it to a safe charset.
case "$VERSION" in
  *[!A-Za-z0-9._+-]*) echo "error: invalid VERSION: $VERSION" >&2; exit 1 ;;
esac
TARGETS="${TARGETS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64}"
MINISIGN_SECRET_KEY="${MINISIGN_SECRET_KEY:-}"

mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"

echo "building envkey-server $VERSION into $OUT_DIR"
for target in $TARGETS; do
  os="${target%/*}"
  arch="${target#*/}"
  ext=""
  [ "$os" = "windows" ] && ext=".exe"
  bin="$OUT_DIR/envkey-server-$os-$arch$ext"

  echo "  $os/$arch"
  (
    cd "$PKG_DIR"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
      go build -trimpath -ldflags "-s -w" -o "$bin" .
  )

  if [ -n "$MINISIGN_SECRET_KEY" ]; then
    comment="envkey-server $VERSION $os/$arch"
    if [ -n "${MINISIGN_PASSWORD:-}" ] && command -v script >/dev/null 2>&1 &&
       script -qec true /dev/null >/dev/null 2>&1; then
      # encrypted key: feed the passphrase through a pty (minisign reads /dev/tty)
      { sleep 0.5; printf '%s\n' "$MINISIGN_PASSWORD"; } | \
        script -qec "minisign -Sm \"$bin\" -s \"$MINISIGN_SECRET_KEY\" -t \"$comment\"" /dev/null >/dev/null
    else
      minisign -Sm "$bin" -s "$MINISIGN_SECRET_KEY" -t "$comment"
    fi
  fi
done

(
  cd "$OUT_DIR"
  bins=""
  for target in $TARGETS; do
    os="${target%/*}"; arch="${target#*/}"; ext=""
    [ "$os" = "windows" ] && ext=".exe"
    bins="$bins envkey-server-$os-$arch$ext"
  done
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum $bins > SHA256SUMS
  else
    shasum -a 256 $bins > SHA256SUMS
  fi
)

if [ -n "$MINISIGN_SECRET_KEY" ]; then
  echo "signed artifacts verified with:"
  echo "  minisign -Vm <artifact> -P $(sed -n '2p' "$ROOT/minisign-server.pub")"
else
  echo "MINISIGN_SECRET_KEY not set: artifacts built unsigned"
fi
