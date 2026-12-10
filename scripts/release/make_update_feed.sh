#!/usr/bin/env bash
# Generate a Tauri updater feed (`latest.json`) from built bundles: sign every
# updater-installable artifact found under a bundle directory tree with
# `tauri signer sign` (fork minisign key) and emit the static-format manifest
# the tauri-plugin-updater consumes (`version` / `date` RFC3339 / `notes` /
# `platforms` keyed by updater target).
#
# Usage:
#   scripts/release/make_update_feed.sh --version X --bundles-dir DIR \
#       --base-url URL --key PATH [--target-triple TRIPLE] [--notes TEXT]
#
#   --version      release version announced in the feed (also bound into each
#                  signature's trusted comment via `--app-version`, matching the
#                  plugin's require_signed_version format).
#   --bundles-dir  tauri bundle root (e.g. target/<triple>/release/bundle),
#                  scanned one level deep (tauri 2.13 emits into
#                  bundle/appimage/, bundle/macos/, bundle/nsis/, ...);
#                  `latest.json` is written here.
#   --base-url     public download base; each feed url = BASE_URL/<basename>
#                  (the CI publish job uploads bundles FLAT to that directory;
#                  a trailing slash is tolerated).
#   --target-triple  rust target triple of this bundle dir. macOS tauri names
#                  the updater artifact envk.app.tar.gz (no arch token), so the
#                  platform arch is taken from the triple when the filename
#                  does not carry one.
#   --key          path to the fork minisign secret key (e.g.
#                  ~/.minisign-envk/envk-fork.sec). The key is base64-encoded
#                  into TAURI_SIGNING_PRIVATE_KEY for the signer call and is
#                  NEVER printed or copied into the repo.
#   --notes        optional release notes string (default: empty).
#
# Only artifacts the updater can INSTALL become feed entries (7.1 finding: the
# plugin cannot install raw .dmg/.deb). Names VERIFIED against tauri-cli
# 2.13.0 (local build 2026-12-05) + tauri-plugin-updater 2.14 sources:
#   linux   <name>_<version>_<arch>.AppImage  (with createUpdaterArtifacts the
#           v2 bundler signs the RAW AppImage — no .tar.gz is emitted; the
#           plugin's install_appimage accepts the ELF directly)
#   darwin  <name>_<version>_<arch>.app.tar.gz (the only format the mac
#           updater can install; .dmg is download-only)
#   windows <name>_<version>_<arch>-setup.exe / .msi (the installer IS the
#           updater artifact)
# Platform keys are `{os}-{arch}` (tauri-plugin-updater get_urls looks up
# `{os}-{arch}-{installer}` first, then falls back to `{os}-{arch}` — the plain
# key serves every installer). Download-only bundles (.dmg, .deb, .app.zip)
# are skipped here but still uploaded to S3 by the publish job — they just
# never become feed URLs. Unrecognized files are skipped with a warning; zero
# recognized bundles is an error (an empty feed would silently mean "no
# update" for every platform).
set -euo pipefail

REPO_ROOT=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)

VERSION="" BUNDLES_DIR="" BASE_URL="" KEY="" NOTES="" TARGET_TRIPLE="" DEFAULT_ARCH=""

die() { echo "make_update_feed: $*" >&2; exit 1; }
usage() { sed -n '2,/^set -eu/p' "${BASH_SOURCE[0]}" | sed '$d; s/^# \{0,1\}//' >&2; exit 2; }

while [ $# -gt 0 ]; do
  case "$1" in
    --version)    VERSION="${2:?--version needs a value}"; shift 2 ;;
    --bundles-dir) BUNDLES_DIR="${2:?--bundles-dir needs a value}"; shift 2 ;;
    --base-url)   BASE_URL="${2:?--base-url needs a value}"; shift 2 ;;
    --key)        KEY="${2:?--key needs a value}"; shift 2 ;;
    --notes)      NOTES="${2:?--notes needs a value}"; shift 2 ;;
    --target-triple) TARGET_TRIPLE="${2:?--target-triple needs a value}"; shift 2 ;;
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
case "$TARGET_TRIPLE" in
  "") ;;
  aarch64-*|arm64-*) DEFAULT_ARCH=aarch64 ;;
  x86_64-*|amd64-*)  DEFAULT_ARCH=x86_64 ;;
  armv7-*)           DEFAULT_ARCH=armv7 ;;
  i686-*|i386-*)     DEFAULT_ARCH=i686 ;;
  *) die "unsupported --target-triple: $TARGET_TRIPLE" ;;
esac
command -v jq >/dev/null || die "jq is required"
command -v openssl >/dev/null || die "openssl is required"

# Absolute paths (the signer runs from REPO_ROOT, so bundle paths must be absolute).
BUNDLES_DIR=$(cd "$BUNDLES_DIR" && pwd)
KEY=$(cd "$(dirname "$KEY")" && pwd)/$(basename "$KEY")
BASE_URL=${BASE_URL%/}

# Map a bundle filename to its updater target key, or return non-zero when the
# file is not an updater-installable artifact (caller warns + skips). See the
# header for the exact tauri v2 updater artifact names per platform.
platform_for_file() {
  local b=$1 os arch
  case "$b" in
    *.app.tar.gz) os=darwin ;;
    *.AppImage) os=linux ;;
    *.exe|*.msi) os=windows ;;
    *) return 1 ;;
  esac
  case "$b" in
    *aarch64*|*arm64*) arch=aarch64 ;;
    *x86_64*|*amd64*|*x64*) arch=x86_64 ;;
    *armv7*|*armhf*) arch=armv7 ;;
    *i686*|*i386*|*x86*) arch=i686 ;;
    *) [ -n "$DEFAULT_ARCH" ] && arch="$DEFAULT_ARCH" || return 1 ;;
  esac
  printf '%s-%s' "$os" "$arch"
}

platforms='{}'
signed_count=0
# Recursive scan: tauri 2.13 emits bundles one level under the bundle root
# (bundle/appimage/, bundle/macos/, bundle/nsis/, bundle/deb/). maxdepth 2 is
# deliberate: bundle/appimage/tools/ holds the bundler's own linuxdeploy
# *.AppImage helpers, which must never be signed into the feed.
while IFS= read -r file; do
  b=$(basename "$file")
  case "$b" in *.sig|latest.json) continue ;; esac   # our own outputs
  platform=$(platform_for_file "$b") || {
    echo "make_update_feed: not an updater artifact, skipping: $b" >&2; continue; }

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
done < <(find "$BUNDLES_DIR" -maxdepth 2 -type f | sort)

[ "$signed_count" -gt 0 ] || die "no recognized bundles in $BUNDLES_DIR (nothing to publish)"

date_rfc3339=$(date -u +%FT%TZ)
jq -n --arg version "$VERSION" --arg date "$date_rfc3339" --arg notes "$NOTES" \
  --argjson platforms "$platforms" \
  '{version: $version, date: $date, pub_date: $date, notes: $notes, platforms: $platforms}' \
  > "$BUNDLES_DIR/latest.json"

echo "make_update_feed: wrote $BUNDLES_DIR/latest.json ($signed_count platform(s))" >&2
