#!/usr/bin/env bash

# Installs the envk CLI from the fork's signed Go release artifacts and creates
# the `envkey` compatibility alias next to it (a symlink where symlinks work).
# Canonical copy: served at https://env-k.dev/cli/install.sh
#
# Overrides:
#   ENVKEY_CLI_BASE_URL    release download root, containing cli-v<version>/
#                          (default: the fork's GitHub Releases)
#   ENVKEY_CLI_VERSION     pin a version explicitly (skips version resolution)
#   ENVKEY_CLI_VERSION_URL URL of a plain-text version string, for mirrors and
#                          hermetic tests (default: resolve the newest cli-v*
#                          release from the GitHub Releases API)
#
# Verification is mandatory: the tarball signature is checked with the fork
# minisign key BEFORE anything is extracted. A missing minisign is bootstrapped
# from the pinned official static release (SHA-256 checked, used for this run
# only) on Linux, macOS and Windows (Git Bash); a failed check or a missing
# signature or a bad signature aborts the install. Upstream-signed artifacts
# are NOT accepted.

set -e

# Fork key: signs every envk release artifact. Keep in sync with
# minisign-fork.pub at the repository root.
FORK_MINISIGN_PUBKEY=RWQRY45/0xIMW3fXl1/FMObUEpz52SoCyJp2+bwGEBcsddlnPu12gnpk

# Bootstrap fallback for platforms without a minisign package (e.g. Ubuntu 22.04).
# Pinned release + SHA-256, official GitHub asset, extracted into TMP_DIR and
# used for this run only (nothing system-wide is installed).
MINISIGN_VERSION=2.0.1
MINISIGN_LINUX_URL="https://github.com/jedisct1/minisign/releases/download/${MINISIGN_VERSION}/minisign-${MINISIGN_VERSION}-linux.tar.gz"
MINISIGN_LINUX_SHA256=a6e6f0eb5affcd13b730fcd04acc0537c9260ef03eee0b510af2c35255c4273d
MINISIGN_MACOS_URL="https://github.com/jedisct1/minisign/releases/download/${MINISIGN_VERSION}/minisign-${MINISIGN_VERSION}-macos.zip"
MINISIGN_MACOS_SHA256=ee31659a00637be255009ebfe056a3cd99d7fce08bc4e48dfdabf7e89c95aea6
MINISIGN_WIN64_URL="https://github.com/jedisct1/minisign/releases/download/${MINISIGN_VERSION}/minisign-${MINISIGN_VERSION}-win64.zip"
MINISIGN_WIN64_SHA256=c96dba875b7b8ad9c0e5f1341182ee1854f03f8b0315dfd7faa39a9770297bf9
RELEASES_API="https://api.github.com/repos/adebisi-fa/env-k/releases?per_page=100"
DEFAULT_BASE_URL=https://github.com/adebisi-fa/env-k/releases/download

PLATFORM=
ARCH=
IS_DOCKER=false
INSTALL_DIR=

TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/envk-install.XXXXXX")
cleanup () {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

# Set platform
case "$(uname -s)" in
 Darwin)
   PLATFORM='darwin'
   ;;

 Linux)
   PLATFORM='linux'
   ;;

 CYGWIN*|MINGW*|MSYS*)
   PLATFORM='windows'
   ;;

 *)
   echo "Error: unsupported platform $(uname -s). Supported: Linux, macOS, Windows (git-bash)." >&2
   exit 1
   ;;
esac

# Set architecture. Only the cross-compiled Go release targets are supported.
case "$(uname -m)" in
 x86_64|amd64)
   ARCH='amd64'
   ;;
 arm64|aarch64)
   ARCH='arm64'
   ;;
 *)
   echo "Error: unsupported architecture $(uname -m). Supported: x86_64/amd64, arm64/aarch64." >&2
   exit 1
   ;;
esac

# Only targets the release matrix builds: ARM64 ships for macOS only. Linux and
# Windows ARM64 are future targets; fail closed here rather than requesting an
# artifact that does not exist.
case "${PLATFORM}/${ARCH}" in
 linux/amd64|darwin/amd64|darwin/arm64|windows/amd64)
   ;;
 *)
   echo "Error: unsupported target ${PLATFORM}/${ARCH} in this release. Supported targets: linux/amd64, darwin/amd64, darwin/arm64, windows/amd64." >&2
   exit 1
   ;;
esac

if [ -f /.dockerenv ] || grep -qs docker /proc/1/cgroup 2> /dev/null; then
  IS_DOCKER=true
fi

# Set Base URL
if [ -z "${ENVKEY_CLI_BASE_URL}" ]; then
  BASE_URL="$DEFAULT_BASE_URL"
else
  BASE_URL=${ENVKEY_CLI_BASE_URL%/}
  echo "Using custom base URL $BASE_URL"
fi

# Set Version: an explicit pin wins, otherwise ask GitHub which cli-v* release
# is newest — the release list is the pointer, so nothing has to be regenerated
# or pushed when a release lands. Resolution happens before download; the
# signature check on the downloaded artifact is what actually establishes
# trust, so an unauthenticated lookup adds no risk.
if [ -n "${ENVKEY_CLI_VERSION}" ]; then
  VERSION=$ENVKEY_CLI_VERSION
  echo "Using custom version $VERSION"
else
  if [ -n "${ENVKEY_CLI_VERSION_URL}" ]; then
    VERSION=$(curl -fsSL "$ENVKEY_CLI_VERSION_URL" 2> /dev/null | tr -d '[:space:]')
    SRC=$ENVKEY_CLI_VERSION_URL
  else
    VERSION=$(curl -fsSL "$RELEASES_API" 2> /dev/null |
      grep -o '"tag_name":[[:space:]]*"cli-v[0-9][^"]*"' |
      head -1 | sed 's/.*"cli-v\([^"]*\)".*/\1/')
    SRC="the GitHub releases list"
  fi
  if [ -z "$VERSION" ]; then
    echo "Error: could not determine the latest version from $SRC." >&2
    echo "Pass it explicitly: ENVKEY_CLI_VERSION=<version> bash install.sh" >&2
    exit 1
  fi
fi
case "$VERSION" in
  ''|*[!0-9A-Za-z.+-]*)
    echo "Error: invalid version '$VERSION'." >&2
    exit 1
    ;;
esac

BINARY=envk
ALIAS=envkey
if [ "$PLATFORM" = 'windows' ]; then
  BINARY=envk.exe
  ALIAS=envkey.exe
fi
ARTIFACT="envk_${VERSION}_${PLATFORM}_${ARCH}.tar.gz"
URL="$BASE_URL/cli-v$VERSION/$ARTIFACT"

# sha256_verify FILE EXPECTED — coreutils on Linux/Git Bash, shasum on macOS.
sha256_verify () {
  if command -v sha256sum > /dev/null 2>&1; then
    printf '%s  %s\n' "$2" "$1" | sha256sum -c - > /dev/null
  elif command -v shasum > /dev/null 2>&1; then
    printf '%s  %s\n' "$2" "$1" | shasum -a 256 -c - > /dev/null
  else
    echo "Error: sha256sum or shasum is required to verify the minisign bootstrap." >&2
    return 1
  fi
}

# resolve_minisign sets MINISIGN_BIN. Existing installations win; otherwise
# fetch the pinned official static binary, verify its SHA-256, and use it for
# this run only (nothing system-wide is installed).
resolve_minisign () {
  if command -v minisign > /dev/null 2>&1; then
    MINISIGN_BIN=$(command -v minisign)
    return 0
  fi
  echo "minisign not found; fetching the pinned static binary ${MINISIGN_VERSION}"
  case "$PLATFORM" in
    linux)
      case "$ARCH" in
        amd64) MINISIGN_ARCH=x86_64 ;;
        arm64) MINISIGN_ARCH=aarch64 ;;
        *) echo "Error: no pinned minisign binary for linux/$ARCH." >&2; exit 1 ;;
      esac
      MS_FILE="$TMP_DIR/minisign-linux.tar.gz"
      curl -fsSL -o "$MS_FILE" "$MINISIGN_LINUX_URL" \
        || { echo "Error: failed to download $MINISIGN_LINUX_URL" >&2; exit 1; }
      sha256_verify "$MS_FILE" "$MINISIGN_LINUX_SHA256" \
        || { echo "Error: minisign bootstrap checksum mismatch -- refusing to continue." >&2; exit 1; }
      tar -xzf "$MS_FILE" -C "$TMP_DIR"
      MINISIGN_BIN="$TMP_DIR/minisign-linux/$MINISIGN_ARCH/minisign"
      ;;
    darwin)
      # The macOS asset is a universal x86_64+arm64 binary.
      MS_FILE="$TMP_DIR/minisign-macos.zip"
      curl -fsSL -o "$MS_FILE" "$MINISIGN_MACOS_URL" \
        || { echo "Error: failed to download $MINISIGN_MACOS_URL" >&2; exit 1; }
      sha256_verify "$MS_FILE" "$MINISIGN_MACOS_SHA256" \
        || { echo "Error: minisign bootstrap checksum mismatch -- refusing to continue." >&2; exit 1; }
      command -v unzip > /dev/null 2>&1 || { echo "Error: unzip is required to extract the minisign bootstrap." >&2; exit 1; }
      unzip -q -o "$MS_FILE" -d "$TMP_DIR/minisign-macos"
      MINISIGN_BIN="$TMP_DIR/minisign-macos/minisign"
      ;;
    windows)
      case "$ARCH" in
        amd64) MINISIGN_ARCH=x86_64 ;;
        arm64) MINISIGN_ARCH=aarch64 ;;
        *) echo "Error: no pinned minisign binary for windows/$ARCH." >&2; exit 1 ;;
      esac
      MS_FILE="$TMP_DIR/minisign-win64.zip"
      curl -fsSL -o "$MS_FILE" "$MINISIGN_WIN64_URL" \
        || { echo "Error: failed to download $MINISIGN_WIN64_URL" >&2; exit 1; }
      sha256_verify "$MS_FILE" "$MINISIGN_WIN64_SHA256" \
        || { echo "Error: minisign bootstrap checksum mismatch -- refusing to continue." >&2; exit 1; }
      command -v unzip > /dev/null 2>&1 || { echo "Error: unzip is required to extract the minisign bootstrap." >&2; exit 1; }
      unzip -q -o "$MS_FILE" -d "$TMP_DIR/minisign-win64"
      MINISIGN_BIN="$TMP_DIR/minisign-win64/minisign-win64/$MINISIGN_ARCH/minisign.exe"
      ;;
    *)
      echo "Error: unsupported platform for the minisign bootstrap: $PLATFORM" >&2
      exit 1
      ;;
  esac
  chmod 0755 "$MINISIGN_BIN"
  if ! "$MINISIGN_BIN" -v > /dev/null 2>&1; then
    echo "Error: the downloaded minisign binary does not run." >&2
    exit 1
  fi
}

welcome_envkey () {
  echo "envk CLI $VERSION Quick Install"
  echo "Copyright (c) 2022 Envkey Inc. - MIT License"
  echo ""
}

download_envkey () {
  # fail closed: no minisign, no install (resolved before any envk download)
  resolve_minisign

  echo "Downloading envk CLI binary for ${PLATFORM}-${ARCH}"
  echo "Downloading CLI tarball from ${URL}"

  echo "verifying artifact signature with $MINISIGN_BIN"

  if ! curl -fsSL -o "$TMP_DIR/$ARTIFACT" "$URL"; then
    echo "Error: failed to download $URL" >&2
    exit 1
  fi
  if ! curl -fsSL -o "$TMP_DIR/$ARTIFACT.minisig" "$URL.minisig"; then
    echo "Error: failed to download $URL.minisig -- unsigned artifacts are refused." >&2
    exit 1
  fi

  # Fork key only. There is no upstream-key fallback.
  if ! "$MINISIGN_BIN" -Vm "$TMP_DIR/$ARTIFACT" -P "$FORK_MINISIGN_PUBKEY"; then
    echo "Error: $ARTIFACT signature invalid. Refusing to install." >&2
    exit 1
  fi
  echo "$ARTIFACT verified"

  mkdir "$TMP_DIR/extract"
  tar -xzf "$TMP_DIR/$ARTIFACT" -C "$TMP_DIR/extract"
  if [ ! -f "$TMP_DIR/extract/$BINARY" ]; then
    echo "Error: $ARTIFACT does not contain $BINARY." >&2
    exit 1
  fi
  chmod 0755 "$TMP_DIR/extract/$BINARY"

  if [ "$PLATFORM" = 'darwin' ] || [ "$IS_DOCKER" = true ]; then
    if [ ! -d /usr/local/bin ]; then
      echo >&2 'Error: /usr/local/bin does not exist. Create this directory with appropriate permissions, then re-install.'
      exit 1
    fi
    mv -f "$TMP_DIR/extract/$BINARY" /usr/local/bin/
    ln -sfn envk /usr/local/bin/envkey
    INSTALL_DIR=/usr/local/bin
    echo "envk CLI is installed in /usr/local/bin"
  elif [ "$PLATFORM" = 'windows' ]; then
    # ensure $HOME/bin exists (it's in PATH but not present in default git-bash install)
    mkdir -p "$HOME/bin"
    mv -f "$TMP_DIR/extract/envk.exe" "$HOME/bin/"
    # git-bash cannot create symlinks without extra privileges: the ruling is a
    # copy for the envkey alias.
    cp -f "$HOME/bin/envk.exe" "$HOME/bin/envkey.exe"
    INSTALL_DIR=$HOME/bin
    echo "envk CLI is installed in $HOME/bin (envkey.exe is a copy, not a symlink)"
  else
    if sudo -n true 2> /dev/null; then
      sudo mv -f "$TMP_DIR/extract/$BINARY" /usr/local/bin/
      sudo ln -sfn envk /usr/local/bin/envkey
    else
      mv -f "$TMP_DIR/extract/$BINARY" /usr/local/bin/
      ln -sfn envk /usr/local/bin/envkey
    fi
    INSTALL_DIR=/usr/local/bin
    echo "envk CLI is installed in /usr/local/bin"
  fi
}

welcome_envkey
download_envkey

echo "stat $INSTALL_DIR/$BINARY"
stat "$INSTALL_DIR/$BINARY"
echo "stat $INSTALL_DIR/$ALIAS"
stat "$INSTALL_DIR/$ALIAS"

echo "Installation complete. Info:"
echo "envk --version:   $("$INSTALL_DIR/$BINARY" --version)"
echo "envkey --version: $("$INSTALL_DIR/$ALIAS" --version)"
echo "Run 'envk --help' (or 'envkey --help') to get started."
