#!/usr/bin/env bash
# Fetch upstream envkey-source (and, without --source-only, the frozen TS CLI
# 2.5.0 fallback) release artifacts, verify each artifact's committed sha256
# pin and .minisig signature (fail closed: nothing is installed unless every
# hash and signature verifies), then install target-triple-named sidecar
# binaries into src-tauri/binaries/ for use as Tauri externalBin entries.
#
# Since task 5.2 (port-cli-to-go) the desktop no longer fetches the CLI from
# upstream: scripts/release/build_sidecar.sh builds it from public/app/client/cli.
# The source sidecar moved the same way: scripts/release/build_source_sidecar.sh
# builds envk-source from public/sdks/envkey-source, so no CI path calls this
# script any more — desktop-release.yml builds both sidecars. What is left here
# is a local-dev convenience: fetching the upstream 2.4.3 binary (pinned, the
# only target whose bytes were ever recoverable) and the frozen TS CLI 2.5.0
# fallback. The TS CLI is retained only as the parity oracle
# (task 6.1, docs/ci-cli-producers.md).
#
# Usage: scripts/release/fetch_sidecars.sh [--source-only] [target-triple]
#   --source-only     fetch only the upstream source sidecar (installed as envk-source); skip the CLI
#                     (both desktop sidecars are built from Go, not fetched)
#   Default target: host triple reported by rustc.
#
# Env overrides (for mirrors / air-gapped use; verification cannot be skipped):
#   ENVKEY_ARTIFACTS_DIR  directory containing <asset> and <asset>.minisig
#                         files instead of downloading them from S3
#   MINISIGN_PUB          public key file (default: repo-root minisign.pub)
set -euo pipefail

REPO_ROOT=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)

# Pinned upstream versions (upstream project is archived; artifacts are frozen).
# Asset names were taken from the GitHub release bodies for tags cli-v2.5.0 and
# envkeysource-v2.4.3: <name>_<version>_<goos>_<goarch>.tar.gz (+ .minisig).
# The sidecars are INSTALLED under the fork names (envk-cli / envk-source);
# the pin keys are those installed sidecar names — the bytes are upstream's.
CLI_VERSION=2.5.0
SOURCE_VERSION=$(cat "$REPO_ROOT/releases/envkeysource/envkeysource-version.txt")

# Committed sha256 anchors — no unpinned bytes are ever installed. Tarball pins
# are checked before minisign; sidecar binary pins after extraction, before
# install. Provenance:
#  - CLI tarball: equals the AUR envkey-cli-bin 2.5.0 sha256sums_x86_64
#    (independent third-party record of the upstream asset).
#  - envkey-source: the canonical 2.4.3 tarball is unrecoverable (the upstream
#    S3 bucket was deleted after the project wound down), so the binary bytes
#    are pinned instead — identical to /usr/local/bin/envkey-source 2.4.3,
#    installed by the upstream installer (minisign-verified at install time).
#    Tarball layout evidence: public/sdks/envkey-source/install.sh extracts
#    envkey-source(.exe) at the tarball root.
# Add pins for other targets when artifacts surface; unpinned = refuse to install.
TARBALL_PINS=(
  "envkey-cli_2.5.0_linux_amd64.tar.gz=bd23f646dbc1fa2c87ad4586338fffe3c09ea42b64237031c5f3a580c27f30dd"
)
BINARY_PINS=(
  "envk-cli-x86_64-unknown-linux-gnu=1e92f5ff8fd3fc9701f10a1fa0e7a1ea5306758608de9d7d2d124f86f5980691"
  "envk-source-x86_64-unknown-linux-gnu=76a356adccc1c97ca9495143e872d03a77885e7178437544fc7ec0786508d0a1"
)

TARGET=""
SOURCE_ONLY=0
while [ $# -gt 0 ]; do
  case "$1" in
    --source-only) SOURCE_ONLY=1; shift ;;
    -h|--help) sed -n '2,/^set -eu/p' "${BASH_SOURCE[0]}" | sed '$d; s/^# \{0,1\}//' >&2; exit 0 ;;
    -*) echo "fetch_sidecars: unknown argument: $1" >&2; exit 1 ;;
    *) TARGET=$1; shift ;;
  esac
done
TARGET=${TARGET:-$(rustc -vV | sed -n 's/^host: //p')}
EXE=""
case "$TARGET" in
  x86_64-unknown-linux-gnu)  GO=linux_amd64 ;;
  aarch64-unknown-linux-gnu) GO=linux_arm64 ;;
  x86_64-apple-darwin)       GO=darwin_amd64 ;;
  aarch64-apple-darwin)      GO=darwin_arm64 ;;
  x86_64-pc-windows-msvc)    GO=windows_amd64; EXE=.exe ;;
  *) echo "fetch_sidecars: unsupported target triple: $TARGET" >&2; exit 1 ;;
esac

PUBKEY=${MINISIGN_PUB:-$REPO_ROOT/minisign.pub}
BIN_DIR="$REPO_ROOT/src-tauri/binaries"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

# "<s3 project path> <sidecar name> <version> <binary name in tarball>"
ARTIFACTS=()
if [ "$SOURCE_ONLY" -eq 0 ]; then
  ARTIFACTS+=("cli envk-cli $CLI_VERSION envkey")
fi
ARTIFACTS+=("envkeysource envk-source $SOURCE_VERSION envkey-source")

get_pin() { # get_pin <key> <pin entries...> — print the pinned hash for <key>
  local key=$1 entry
  shift
  for entry in "$@"; do
    [[ $entry == "$key="* ]] && { echo "${entry#*=}"; return 0; }
  done
  return 1
}

check_sha256() { # check_sha256 <file> <expected hash>
  echo "$2  $1" | sha256sum -c - \
    || { echo "fetch_sidecars: sha256 mismatch: $1" >&2; exit 1; }
}

# Phase 1: fetch + verify everything before installing anything (fail closed).
SPECS=()
for entry in "${ARTIFACTS[@]}"; do
  read -r project name version bin <<<"$entry"
  asset="${name}_${version}_${GO}.tar.gz"
  sidecar="$name-$TARGET$EXE"
  url="https://envkey-releases.s3.amazonaws.com/${project}/release_artifacts/${version}/${asset}"
  if [[ -n ${ENVKEY_ARTIFACTS_DIR:-} ]]; then
    cp "$ENVKEY_ARTIFACTS_DIR/$asset" "$TMP/$asset"
    cp "$ENVKEY_ARTIFACTS_DIR/$asset.minisig" "$TMP/$asset.minisig"
  else
    curl -fsSL --retry 3 -o "$TMP/$asset" "$url"
    curl -fsSL --retry 3 -o "$TMP/$asset.minisig" "$url.minisig"
  fi
  if pin=$(get_pin "$asset" "${TARBALL_PINS[@]}"); then
    check_sha256 "$TMP/$asset" "$pin"
  fi
  minisign -Vm "$TMP/$asset" -p "$PUBKEY"
  pin=$(get_pin "$sidecar" "${BINARY_PINS[@]}") \
    || { echo "fetch_sidecars: no sha256 pin for $sidecar; refusing unpinned artifact" >&2; exit 1; }
  mkdir "$TMP/x-$name"
  tar -xzf "$TMP/$asset" -C "$TMP/x-$name"
  src=$(find "$TMP/x-$name" -type f \( -name "$bin" -o -name "$bin.exe" \) -print -quit)
  [[ -n $src ]] || { echo "fetch_sidecars: $bin not found in $asset" >&2; exit 1; }
  check_sha256 "$src" "$pin"
  SPECS+=("$src|$BIN_DIR/$sidecar")
done

# Phase 2: every hash and signature verified — install.
mkdir -p "$BIN_DIR"
for spec in "${SPECS[@]}"; do
  install -m 755 "${spec%%|*}" "${spec##*|}"
  echo "installed ${spec##*|}"
done
