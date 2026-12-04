#!/usr/bin/env bash
# Fetch upstream envkey-cli + envkey-source release artifacts, verify each
# artifact's .minisig against the repo-root minisign.pub (fail closed: nothing
# is extracted or installed unless every signature verifies), then install
# target-triple-named sidecar binaries into src-tauri/binaries/ for use as
# Tauri externalBin entries.
#
# Usage: scripts/release/fetch_sidecars.sh [target-triple]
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
CLI_VERSION=2.5.0
SOURCE_VERSION=$(cat "$REPO_ROOT/releases/envkeysource/envkeysource-version.txt")

TARGET=${1:-$(rustc -vV | sed -n 's/^host: //p')}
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
ARTIFACTS=(
  "cli envkey-cli $CLI_VERSION envkey"
  "envkeysource envkey-source $SOURCE_VERSION envkey-source"
)

# Phase 1: fetch + verify everything before installing anything (fail closed).
for entry in "${ARTIFACTS[@]}"; do
  read -r project name version bin <<<"$entry"
  asset="${name}_${version}_${GO}.tar.gz"
  url="https://envkey-releases.s3.amazonaws.com/${project}/release_artifacts/${version}/${asset}"
  if [[ -n ${ENVKEY_ARTIFACTS_DIR:-} ]]; then
    cp "$ENVKEY_ARTIFACTS_DIR/$asset" "$TMP/$asset"
    cp "$ENVKEY_ARTIFACTS_DIR/$asset.minisig" "$TMP/$asset.minisig"
  else
    curl -fsSL --retry 3 -o "$TMP/$asset" "$url"
    curl -fsSL --retry 3 -o "$TMP/$asset.minisig" "$url.minisig"
  fi
  minisign -Vm "$TMP/$asset" -p "$PUBKEY"
done

# Phase 2: every signature verified — extract and install.
mkdir -p "$BIN_DIR"
for entry in "${ARTIFACTS[@]}"; do
  read -r project name version bin <<<"$entry"
  asset="${name}_${version}_${GO}.tar.gz"
  mkdir "$TMP/x-$name"
  tar -xzf "$TMP/$asset" -C "$TMP/x-$name"
  src=$(find "$TMP/x-$name" -type f \( -name "$bin" -o -name "$bin.exe" \) -print -quit)
  [[ -n $src ]] || { echo "fetch_sidecars: $bin not found in $asset" >&2; exit 1; }
  install -m 755 "$src" "$BIN_DIR/$name-$TARGET$EXE"
  echo "installed $BIN_DIR/$name-$TARGET$EXE"
done
