#!/usr/bin/env bash
# Build, sign and verify the envk web UI prebuilt static bundle release artifact.
#
# Usage:
#   scripts/release/build_web_ui.sh [options]
#
#   --version VER   embed VER (default: dev; the release passes the web-ui-v tag)
#   --out DIR       artifact output directory (default: <repo>/dist/web-ui)
#   --key FILE      fork minisign secret key (or MINISIGN_SECRET_KEY_FILE)
#   -h, --help      this help
#
# The artifact is `envk-web-ui_<ver>.tar.gz`: the static bundle (index.html,
# JS, fonts, SPA rewrites, version.txt) at the archive root, plus a detached
# `.minisig` made with the fork key and verified against `minisign-fork.pub`.
# A static bundle has no `--version` to run, so the tag-vs-artifact proof is
# the version.txt written here, re-extracted from the finished tarball and
# compared to the tag before anything is published.
#
# FAIL CLOSED: signing is mandatory. No key => exit before any build.
set -euo pipefail

REPO_ROOT=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)
PUBKEY="$REPO_ROOT/minisign-fork.pub"
OUT="$REPO_ROOT/dist/web-ui"
KEY="${MINISIGN_SECRET_KEY_FILE:-}"
VERSION="dev"

die() { echo "build_web_ui: $*"; exit 1; }
usage() { sed -n '2,/^set -eu/p' "${BASH_SOURCE[0]}" | sed '$d; s/^# \{0,1\}//' >&2; exit 2; }

while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION="${2:?--version needs a value}"; shift 2 ;;
    --out)     OUT="${2:?--out needs a value}"; shift 2 ;;
    --key)     KEY="${2:?--key needs a value}"; shift 2 ;;
    -h|--help) usage ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done

case "$VERSION" in
  *[!0-9A-Za-z.+-]*) die "invalid version: $VERSION" ;;
esac
[ -n "$KEY" ] || die "signing key required: --key FILE or MINISIGN_SECRET_KEY_FILE (refusing to build unsigned artifacts)"
[ -s "$KEY" ] || die "signing key not found or empty: $KEY"
[ -f "$PUBKEY" ] || die "public key not found: $PUBKEY"
command -v minisign >/dev/null || die "minisign is required"
command -v tar >/dev/null || die "tar is required"
command -v npm >/dev/null || die "npm is required"

mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
STAGE=$(mktemp -d "${TMPDIR:-/tmp}/envk-web-ui-release.XXXXXX")
trap 'rm -rf "$STAGE"' EXIT

echo "building web-dist (scripts/build_web_dist.sh)" >&2
# webpack bakes this into the bundle (DefinePlugin) so the UI can show its own
# version; version.txt remains the tarball-vs-tag proof for signing.
export ENVK_UI_VERSION="$VERSION"
bash "$REPO_ROOT/scripts/build_web_dist.sh" >&2
printf '%s\n' "$VERSION" > "$REPO_ROOT/web-dist/version.txt"

name="envk-web-ui_${VERSION}.tar.gz"
tar -czf "$STAGE/$name" -C "$REPO_ROOT/web-dist" .

# The static bundle cannot report its version; prove the tarball carries the
# tag's version.txt before signing it.
mkdir "$STAGE/check"
tar -xzf "$STAGE/$name" -C "$STAGE/check"
[ -f "$STAGE/check/version.txt" ] || die "$name has no version.txt (build is inconsistent, refusing to sign)"
[ "$(tr -d '[:space:]' < "$STAGE/check/version.txt")" = "$VERSION" ] \
  || die "$name carries a version.txt that is not '$VERSION' (build is inconsistent, refusing to sign)"

echo "signing $name" >&2
printf '%s\n' "${MINISIGN_PASSWORD:-}" | \
  minisign -S -s "$KEY" -m "$STAGE/$name" -t "envk-web-ui ${VERSION}" >/dev/null
[ -f "$STAGE/$name.minisig" ] || die "minisign produced no signature for $name"
minisign -V -p "$PUBKEY" -m "$STAGE/$name" >/dev/null \
  || die "signature verification failed for $name (artifact not published)"

mv "$STAGE/$name" "$STAGE/$name.minisig" "$OUT/"
echo "OK -> $OUT/$name"
echo "   sha256 $(sha256sum "$OUT/$name" | awk '{print $1}')" >&2
