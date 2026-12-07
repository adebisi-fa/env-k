#!/usr/bin/env bash
# Build, sign and verify the cross-compiled Go CLI release artifacts.
#
# Usage:
#   scripts/release/build_cli_artifacts.sh [--target OS/ARCH]... [options]
#
#   --target OS/ARCH  repeatable; default all four release targets:
#                     windows/amd64 darwin/amd64 darwin/arm64 linux/amd64
#   --version VER     stamp VER into coreproc.CLIVersion (default: the literal
#                     parsed from internal/coreproc/client.go)
#   --out DIR         artifact output directory (default: <repo>/dist)
#   --key FILE        fork minisign secret key (or MINISIGN_SECRET_KEY_FILE)
#   --print-version   print the source version and exit (no key/build needed)
#   -h, --help        this help
#
# Each artifact is `envk_<ver>_<os>_<arch>.tar.gz` containing the static binary
# `envk` (`envk.exe` on Windows) at the archive root, plus a detached
# `.minisig` made with the fork key and verified against the committed
# `minisign-fork.pub`.
#
# Builds are CGO-free (`CGO_ENABLED=0`) for every target, so a single Linux host
# can cross-compile all four. `-trimpath` keeps host paths out of the binary.
#
# FAIL CLOSED: signing is mandatory. No key => exit before any build. A build
# or signature-verification failure leaves nothing in --out: artifacts are
# staged in a temp dir and moved only after `minisign -V` passes. The signing
# key path is read, never printed; the secret itself is never written outside
# the path the caller supplies.
#
# The fork key has an empty passphrase, so minisign's prompt is fed a single
# newline. Set MINISIGN_PASSWORD if a future key is passphrase-protected.
#
# CI: .github/workflows/cli-release.yml writes the MINISIGN_SECRET_KEY repository
# secret to a 0600 temp file and passes it as --key.
set -euo pipefail

REPO_ROOT=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)
CLI_DIR="$REPO_ROOT/public/app/client/cli-go"
CLIENT_GO="$CLI_DIR/internal/coreproc/client.go"
PUBKEY="$REPO_ROOT/minisign-fork.pub"

ALL_TARGETS=(windows/amd64 darwin/amd64 darwin/arm64 linux/amd64)
TARGETS=()
OUT="$REPO_ROOT/dist"
KEY="${MINISIGN_SECRET_KEY_FILE:-}"
VERSION=""
PRINT_VERSION=0

die() { echo "build_cli_artifacts: $*" >&2; exit 1; }
usage() { sed -n '2,/^set -eu/p' "${BASH_SOURCE[0]}" | sed '$d; s/^# \{0,1\}//' >&2; exit 2; }

while [ $# -gt 0 ]; do
  case "$1" in
    --target)       TARGETS+=("${2:?--target needs OS/ARCH}"); shift 2 ;;
    --version)      VERSION="${2:?--version needs a value}"; shift 2 ;;
    --out)          OUT="${2:?--out needs a value}"; shift 2 ;;
    --key)          KEY="${2:?--key needs a value}"; shift 2 ;;
    --print-version) PRINT_VERSION=1; shift ;;
    -h|--help)      usage ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done

# The literal in coreproc.CLIVersion is the single source of the release
# version. It is a var so release builds can also stamp it with
# `-ldflags -X` (the script does exactly that with the value it parsed).
source_version() {
  local v
  v=$(sed -n 's/^var CLIVersion = "\([^"]*\)"$/\1/p' "$CLIENT_GO")
  [ -n "$v" ] || die "cannot parse coreproc.CLIVersion from $CLIENT_GO"
  printf '%s' "$v"
}

[ "$PRINT_VERSION" -eq 1 ] && { source_version; echo; exit 0; }

VERSION=${VERSION:-$(source_version)}
if [ "${#TARGETS[@]}" -eq 0 ]; then TARGETS=("${ALL_TARGETS[@]}"); fi

case "$VERSION" in
  *[!0-9A-Za-z.+-]*) die "invalid version: $VERSION" ;;
esac

# Fail closed before spending a build: no key, no artifacts.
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

STAGE=$(mktemp -d "${TMPDIR:-/tmp}/envk-cli-release.XXXXXX")
trap 'rm -rf "$STAGE"' EXIT

# minisign reads the passphrase from stdin when it is not a TTY.
sign() {
  local file=$1
  printf '%s\n' "${MINISIGN_PASSWORD:-}" | \
    minisign -S -s "$KEY" -m "$file" -t "envk ${VERSION} $(basename "$file")" >/dev/null
}

for target in "${TARGETS[@]}"; do
  IFS=/ read -r goos goarch <<<"$target"
  case "$goos/$goarch" in
    windows/amd64|darwin/amd64|darwin/arm64|linux/amd64) ;;
    *) die "unsupported target: $target (allowed: ${ALL_TARGETS[*]})" ;;
  esac

  bin=envk
  [ "$goos" = windows ] && bin=envk.exe
  name="envk_${VERSION}_${goos}_${goarch}.tar.gz"
  build_dir="$STAGE/$goos-$goarch"
  mkdir -p "$build_dir"

  echo "building $target (CGO_ENABLED=0)" >&2
  (
    cd "$CLI_DIR"
    CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build \
      -trimpath \
      -ldflags "-s -w -X github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc.CLIVersion=$VERSION" \
      -o "$build_dir/$bin" .
  )

  # Native check for the one target this script can execute (CI ubuntu-latest
  # and the local dev host): proves the -X stamp actually took effect. The
  # same assertion runs for the workflow's linux leg.
  if [ "$goos/$goarch" = linux/amd64 ] && [ "$(uname -s)" = Linux ] && [ "$(uname -m)" = x86_64 ]; then
    reported=$("$build_dir/$bin" --version)
    [ "$reported" = "$VERSION" ] \
      || die "$bin reports '$reported', expected '$VERSION' (version stamp failed)"
    echo "runtime: $bin reports $reported" >&2
  fi

  # Archive from the build dir so the binary sits at the archive root.
  tar -czf "$STAGE/$name" -C "$build_dir" "$bin"

  echo "signing $name" >&2
  sign "$STAGE/$name"
  [ -f "$STAGE/$name.minisig" ] || die "minisign produced no signature for $name"
  minisign -V -p "$PUBKEY" -m "$STAGE/$name" >/dev/null \
    || die "signature verification failed for $name (artifact not published)"

  # Only now is the pair allowed into --out.
  mv "$STAGE/$name" "$STAGE/$name.minisig" "$OUT/"

  sha=$(sha256sum "$OUT/$name" | awk '{print $1}')
  sum=$(sha256sum "$OUT/$name.minisig" | awk '{print $1}')
  echo "OK $target -> $name"
  echo "   sha256 $sha"
  echo "   minisig sha256 $sum"
done

echo "artifacts in $OUT:" >&2
ls -1 "$OUT"/envk_"${VERSION}"_*.tar.gz "$OUT"/envk_"${VERSION}"_*.tar.gz.minisig >&2
