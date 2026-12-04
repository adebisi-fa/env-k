#!/usr/bin/env bash
# Generate a Tauri updater feed (`latest.json`) from built bundles: sign every
# recognized bundle in a directory with `tauri signer sign` (fork minisign key)
# and emit the static-format manifest the tauri-plugin-updater consumes
# (`version` / `date` RFC3339 / `notes` / `platforms` keyed by updater target).
#
# Usage:
#   scripts/release/make_update_feed.sh --version X --bundles-dir DIR \
#       --base-url URL --key PATH [--notes TEXT]
#
#   --version      release version announced in the feed (also bound into each
#                  signature's trusted comment via `--app-version`, matching the
#                  plugin's require_signed_version format).
#   --bundles-dir  directory of built bundles; `latest.json` is written here.
#   --base-url     public download base; each bundle url = BASE_URL/<filename>
#                  (a trailing slash is tolerated).
#   --key          path to the fork minisign secret key (e.g.
#                  ~/.minisign-envk/envk-fork.sec). The key is base64-encoded
#                  into TAURI_SIGNING_PRIVATE_KEY for the signer call and is
#                  NEVER printed or copied into the repo.
#   --notes        optional release notes string (default: empty).
#
# Bundle recognition maps Tauri bundle filenames to updater target keys
# (`{os}-{arch}`, verified against tauri-plugin-updater's `target()`:
# os in linux/darwin/windows, arch in i686/x86_64/armv7/aarch64). The fork's
# matrix is windows-x86_64, darwin-x86_64, darwin-aarch64, linux-x86_64.
# Unrecognized files are skipped with a warning; zero recognized bundles is an
# error (an empty feed would silently mean "no update" for every platform).
set -euo pipefail

REPO_ROOT=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)

VERSION="" BUNDLES_DIR="" BASE_URL="" KEY="" NOTES=""

die() { echo "make_update_feed: $*" >&2; exit 1; }
usage() { sed -n '2,26p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//' >&2; exit 2; }

while [ $# -gt 0 ]; do
  case "$1" in
    --version)    VERSION="${2:?--version needs a value}"; shift 2 ;;
    --bundles-dir) BUNDLES_DIR="${2:?--bundles-dir needs a value}"; shift 2 ;;
    --base-url)   BASE_URL="${2:?--base-url needs a value}"; shift 2 ;;
    --key)        KEY="${2:?--key needs a value}"; shift 2 ;;
    --notes)      NOTES="${2:?--notes needs a value}"; shift 2 ;;
    -h|--help)    usage ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done

[ -n "$VERSION" ]     || { echo "make_update_feed: --version is required" >&2; usage; }
[ -n "$BUNDLES_DIR" ] || { echo "make_update_feed: --bundles-dir is required" >&2; usage; }
[ -n "$BASE_URL" ]    || { echo "make_update_feed: --base-url is required" >&2; usage; }
[ -n "$KEY" ]         || { echo "make_update_feed: --key is required" >&2; usage; }
[ -d "$BUNDLES_DIR" ] || die "bundles-dir not a directory: $BUNDLES_DIR"
[ -f "$KEY" ]         || die "key file not found: $KEY"
command -v jq >/dev/null || die "jq is required"
command -v openssl >/dev/null || die "openssl is required"

# Absolute paths (the signer runs from REPO_ROOT, so bundle paths must be absolute).
BUNDLES_DIR=$(cd "$BUNDLES_DIR" && pwd)
KEY=$(cd "$(dirname "$KEY")" && pwd)/$(basename "$KEY")
BASE_URL=${BASE_URL%/}

# Map a bundle filename to its updater target key, or return non-zero when the
# filename carries no recognizable os+arch (caller warns + skips).
platform_for_file() {
  local b=$1 os="" arch=""
  case "$b" in
    *.exe|*.msi) os=windows ;;
    *.app.tar.gz|*.dmg|*.app) os=darwin ;;
    *.AppImage|*.deb|*.rpm) os=linux ;;
    *) return 1 ;;
  esac
  case "$b" in
    *aarch64*|*arm64*) arch=aarch64 ;;
    *x86_64*|*amd64*|*x64*) arch=x86_64 ;;
    *armv7*|*armhf*) arch=armv7 ;;
    *i686*|*i386*|*x86*) arch=i686 ;;
    *) return 1 ;;
  esac
  printf '%s-%s' "$os" "$arch"
}

platforms='{}'
signed_count=0
shopt -s nullglob
for file in "$BUNDLES_DIR"/*; do
  [ -f "$file" ] || continue
  b=$(basename "$file")
  case "$b" in *.sig|latest.json) continue ;; esac   # our own outputs
  platform=$(platform_for_file "$b") || {
    echo "make_update_feed: skipping unrecognized file: $b" >&2; continue; }

  # Sign with the fork key. The key file is base64-encoded into the env var the
  # signer reads (tauri's `-k` wants base64 of the key file); never echoed.
  # `openssl base64 -A` = single-line base64 like GNU `base64 -w0`, but also
  # works on macOS/BSD (all three CI runners ship openssl).
  # `--app-version` binds version:X into the trusted comment.
  ( cd "$REPO_ROOT" && TAURI_SIGNING_PRIVATE_KEY="$(openssl base64 -A -in "$KEY")" \
      npx tauri signer sign -p "" --app-version "$VERSION" "$file" ) >/dev/null
  [ -f "$file.sig" ] || die "signer produced no signature for $b"
  sig=$(cat "$file.sig")

  platforms=$(jq --arg k "$platform" --arg url "$BASE_URL/$b" --arg sig "$sig" \
    '.[$k] = {url: $url, signature: $sig}' <<<"$platforms")
  signed_count=$((signed_count + 1))
  echo "make_update_feed: signed $b -> $platform" >&2
done

[ "$signed_count" -gt 0 ] || die "no recognized bundles in $BUNDLES_DIR (nothing to publish)"

date_rfc3339=$(date -u +%FT%TZ)
jq -n --arg version "$VERSION" --arg date "$date_rfc3339" --arg notes "$NOTES" \
  --argjson platforms "$platforms" \
  '{version: $version, date: $date, pub_date: $date, notes: $notes, platforms: $platforms}' \
  > "$BUNDLES_DIR/latest.json"

echo "make_update_feed: wrote $BUNDLES_DIR/latest.json ($signed_count platform(s))" >&2
