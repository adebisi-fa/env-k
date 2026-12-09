#!/usr/bin/env bash
# Build, sign and verify the cross-compiled envk-source release artifacts.
#
# Usage:
#   scripts/release/build_source.sh [--target OS/ARCH]... [options]
#
#   --target OS/ARCH  repeatable; default all five release targets:
#                     linux/amd64 linux/arm64 darwin/amd64 darwin/arm64
#                     windows/amd64
#   --version VER     stamp VER into version.Version (default: the pinned
#                     upstream version in releases/envkeysource/, a dev
#                     default — the release tag is the real source)
#   --print-version   print the default version and exit
#   --out DIR         artifact output directory (default: <repo>/dist/source)
#   --key FILE        fork minisign secret key (or MINISIGN_SECRET_KEY_FILE)
#   -h, --help        this help
#
# Each artifact is `envk-source_<ver>_<os>_<arch>.tar.gz` containing the static
# binary `envk-source` (`envk-source.exe` on Windows) at the archive root, plus a
# detached `.minisig` made with the fork key and verified against the committed
# `minisign-fork.pub`.
#
# This builds the fork's own envk-source from public/sdks/envkey-source, which
# replaces the upstream fetch (scripts/release/fetch_sidecars.sh --source-only)
# whose S3 bucket is gone. The vendored source stays the crypto parity oracle:
# the corpus in crypto/testdata must keep passing, and prove_recovery_interop.sh
# is the gate that says this build is wire-compatible.
#
# FAIL CLOSED: signing is mandatory. No key => exit before any build. Artifacts
# are staged in a temp dir and moved only after `minisign -V` passes.
set -euo pipefail

REPO_ROOT=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)
SRC_DIR="$REPO_ROOT/public/sdks/envkey-source"
PUBKEY="$REPO_ROOT/minisign-fork.pub"

ALL_TARGETS=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64)
TARGETS=()
OUT="$REPO_ROOT/dist/source"
KEY="${MINISIGN_SECRET_KEY_FILE:-}"
VERSION=""
PRINT_VERSION=0

die() { echo "build_source: $*" >&2; exit 1; }
usage() { sed -n '2,/^set -eu/p' "${BASH_SOURCE[0]}" | sed '$d; s/^# \{0,1\}//' >&2; exit 2; }

while [ $# -gt 0 ]; do
  case "$1" in
    --target)        TARGETS+=("${2:?--target needs OS/ARCH}"); shift 2 ;;
    --version)       VERSION="${2:?--version needs a value}"; shift 2 ;;
    --out)           OUT="${2:?--out needs a value}"; shift 2 ;;
    --key)           KEY="${2:?--key needs a value}"; shift 2 ;;
    --print-version) PRINT_VERSION=1; shift ;;
    -h|--help)       usage ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done

# The pinned upstream version, used only as the default for a local build. The
# release passes --version from the source-v<ver> tag.
source_version() {
  local v
  v=$(tr -d '[:space:]' < "$REPO_ROOT/releases/envkeysource/envkeysource-version.txt")
  [ -n "$v" ] || die "cannot read releases/envkeysource/envkeysource-version.txt"
  printf '%s' "$v"
}

[ "$PRINT_VERSION" -eq 1 ] && { source_version; echo; exit 0; }

VERSION=${VERSION:-$(source_version)}
if [ "${#TARGETS[@]}" -eq 0 ]; then TARGETS=("${ALL_TARGETS[@]}"); fi
case "$VERSION" in
  *[!0-9A-Za-z.+-]*) die "invalid version: $VERSION" ;;
esac

[ -n "$KEY" ] || die "signing key required: --key FILE or MINISIGN_SECRET_KEY_FILE (refusing to build unsigned artifacts)"
[ -f "$KEY" ] || die "signing key not found: $KEY"
[ -s "$KEY" ] || die "signing key is empty: $KEY"
[ -f "$PUBKEY" ] || die "public key not found: $PUBKEY"
command -v minisign >/dev/null || die "minisign is required"
command -v tar >/dev/null || die "tar is required"
command -v go >/dev/null || die "go is required"

KEY=$(cd "$(dirname "$KEY")" && pwd)/$(basename "$KEY")
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)

STAGE=$(mktemp -d "${TMPDIR:-/tmp}/envk-source-release.XXXXXX")
trap 'rm -rf "$STAGE"' EXIT

sign() {
  local file=$1
  printf '%s\n' "${MINISIGN_PASSWORD:-}" | \
    minisign -S -s "$KEY" -m "$file" -t "envk-source ${VERSION} $(basename "$file")" >/dev/null
}

for target in "${TARGETS[@]}"; do
  IFS=/ read -r goos goarch <<<"$target"
  case "$goos/$goarch" in
    linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64) ;;
    *) die "unsupported target: $target (allowed: ${ALL_TARGETS[*]})" ;;
  esac

  bin=envk-source
  [ "$goos" = windows ] && bin=envk-source.exe
  name="envk-source_${VERSION}_${goos}_${goarch}.tar.gz"
  build_dir="$STAGE/$goos-$goarch"
  mkdir -p "$build_dir"

  echo "building $target (CGO_ENABLED=0)" >&2
  (
    cd "$SRC_DIR"
    CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build \
      -trimpath \
      -ldflags "-s -w -X github.com/envkey/envkey/public/sdks/envkey-source/version.Version=$VERSION" \
      -o "$build_dir/$bin" .
  )

  # Native check for the one target this script can execute: proves the -X stamp
  # took effect, so the tag-vs-binary gate downstream has something to check.
  if [ "$goos/$goarch" = linux/amd64 ] && [ "$(uname -s)" = Linux ] && [ "$(uname -m)" = x86_64 ]; then
    reported=$("$build_dir/$bin" --version)
    [ "$reported" = "$VERSION" ] \
      || die "$bin reports '$reported', expected '$VERSION' (version stamp failed)"
    echo "runtime: $bin reports $reported" >&2
  fi

  tar -czf "$STAGE/$name" -C "$build_dir" "$bin"

  echo "signing $name" >&2
  sign "$STAGE/$name"
  [ -f "$STAGE/$name.minisig" ] || die "minisign produced no signature for $name"
  minisign -V -p "$PUBKEY" -m "$STAGE/$name" >/dev/null \
    || die "signature verification failed for $name (artifact not published)"

  mv "$STAGE/$name" "$STAGE/$name.minisig" "$OUT/"

  sha=$(sha256sum "$OUT/$name" | awk '{print $1}')
  echo "OK $target -> $name"
  echo "   sha256 $sha"
done

echo "artifacts in $OUT:" >&2
ls -1 "$OUT"/envk-source_"${VERSION}"_*.tar.gz "$OUT"/envk-source_"${VERSION}"_*.tar.gz.minisig >&2
