#!/usr/bin/env bash
# Build envk-source (public/sdks/envkey-source) as the Tauri `envk-source`
# externalBin for one target triple.
#
# Usage: scripts/release/build_source_sidecar.sh [target-triple] [version]
#   Default target:  host triple reported by rustc.
#   Default version: the newest source-v* release on GitHub — the release list
#                    is the pointer, so nothing is committed or pushed.
#
# Output: src-tauri/binaries/envk-source-<target-triple>[.exe] (gitignored),
# the name tauri.conf.json's externalBin `binaries/envk-source` requires.
#
# This replaces the upstream fetch for desktop builds. The upstream S3 bucket is
# gone and only the linux x86_64 bytes were ever recoverable, so the darwin and
# windows legs had no source sidecar to ship at all; building it here gives every
# target one, with no sha256 pin to maintain because the bytes come from this
# checkout. `go version -m` is the provenance check, and a native target runs
# `--version` as the runtime proof that the stamp took.
set -euo pipefail

REPO_ROOT=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)
SRC_DIR="$REPO_ROOT/public/sdks/envkey-source"
BIN_DIR="$REPO_ROOT/src-tauri/binaries"

TARGET=${1:-$(rustc -vV | sed -n 's/^host: //p')}
EXE=""
case "$TARGET" in
  x86_64-unknown-linux-gnu)  GOOS=linux   GOARCH=amd64 ;;
  aarch64-unknown-linux-gnu) GOOS=linux   GOARCH=arm64 ;;
  x86_64-apple-darwin)       GOOS=darwin  GOARCH=amd64 ;;
  aarch64-apple-darwin)      GOOS=darwin  GOARCH=arm64 ;;
  x86_64-pc-windows-msvc)    GOOS=windows GOARCH=amd64; EXE=.exe ;;
  *) echo "build_source_sidecar: unsupported target triple: $TARGET" >&2; exit 1 ;;
esac

command -v go >/dev/null || { echo "build_source_sidecar: go is required" >&2; exit 1; }

VERSION=${2:-$(curl -fsSL "https://api.github.com/repos/adebisi-fa/env-k/releases?per_page=100" 2> /dev/null |
  grep -o '"tag_name":[[:space:]]*"source-v[0-9][^"]*"' |
  sed 's/.*"source-v\([^"]*\)".*/\1/' | sort -V | tail -1)}
[ -n "$VERSION" ] || { echo "build_source_sidecar: no source-v* release found; pass a version explicitly" >&2; exit 1; }

OUT="$BIN_DIR/envk-source-$TARGET$EXE"
mkdir -p "$BIN_DIR"
STAGE="$BIN_DIR/.envk-source-$TARGET.$$$EXE"
trap 'rm -f "$STAGE"' EXIT

echo "building envk-source for $TARGET (GOOS=$GOOS GOARCH=$GOARCH, CGO_ENABLED=0)" >&2
(
  cd "$SRC_DIR"
  CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" go build \
    -trimpath \
    -ldflags "-s -w -X github.com/envkey/envkey/public/sdks/envkey-source/version.Version=$VERSION" \
    -o "$STAGE" .
)

BUILD_INFO=$(go version -m "$STAGE")
for want in "CGO_ENABLED=0" "GOOS=$GOOS" "GOARCH=$GOARCH"; do
  grep -qF "$want" <<<"$BUILD_INFO" \
    || { echo "build_source_sidecar: build metadata lacks $want" >&2; exit 1; }
done

chmod 755 "$STAGE"
mv "$STAGE" "$OUT"

if [ "$TARGET" = "$(rustc -vV | sed -n 's/^host: //p')" ]; then
  REPORTED=$("$OUT" --version)
  [ "$REPORTED" = "$VERSION" ] \
    || { echo "build_source_sidecar: $OUT reports '$REPORTED', expected '$VERSION'" >&2; exit 1; }
  echo "runtime: $OUT --version -> $REPORTED" >&2
fi

echo "staged $OUT"
