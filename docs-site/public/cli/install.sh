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
#                          hermetic tests (default resolution: the pointer file
#                          https://env-k.dev/cli/version.txt, then the newest
#                          cli-v* release from the GitHub Releases API, then
#                          the version stamped in this script at deploy time)
#   ENVKEY_CLI_INSTALL_DIR install into this directory (default: $HOME/.local/bin
#                          on every platform)
#   ENVKEY_CLI_PATH_EDIT  set to 0 to skip adding the install directory to PATH
#                          in the user's shell startup file
#
# Verification is mandatory: the tarball signature is checked with the fork
# minisign key BEFORE anything is extracted. A missing minisign is bootstrapped
# from the pinned official static release (SHA-256 checked, used for this run
# only) on Linux, macOS and Windows (Git Bash); a failed check or a missing
# signature or a bad signature aborts the install. Upstream-signed artifacts
# are NOT accepted.

set -e

# --- output -----------------------------------------------------------------
TOTAL_STEPS=5
STEP=0
step () {
  STEP=$((STEP + 1))
  printf '\n[%d/%d] %s\n' "$STEP" "$TOTAL_STEPS" "$1"
}
detail () { printf '      %s\n' "$*"; }
warn () { printf '      warning: %s\n' "$*" >&2; }
fail () { printf '\nError: %s\n' "$*" >&2; exit 1; }

[ -n "${HOME:-}" ] || fail "HOME is not set."

# Fork key: signs every envk release artifact. Keep in sync with
# minisign-fork.pub at the repository root.
FORK_MINISIGN_PUBKEY=RWQRY45/0xIMW3fXl1/FMObUEpz52SoCyJp2+bwGEBcsddlnPu12gnpk

RELEASES_API="https://api.github.com/repos/adebisi-fa/env-k/releases?per_page=100"
DEFAULT_BASE_URL=https://github.com/adebisi-fa/env-k/releases/download
MINISIGN_BOOTSTRAP_URL=${ENVK_MINISIGN_BOOTSTRAP_URL:-https://env-k.dev/minisign-bootstrap.sh}

PLATFORM=
ARCH=
INSTALL_DIR=

# Put the install dir on PATH for future shells. Existing startup files get an
# idempotent, marked block; a new terminal picks it up. Opt out with
# ENVKEY_CLI_PATH_EDIT=0.
ensure_path () {
  path_dir=${1%/}
  case ":${PATH}:" in
    *":$path_dir:"*)
      detail "$path_dir is already on PATH"
      return 0
      ;;
  esac
  if [ "${ENVKEY_CLI_PATH_EDIT:-1}" = '0' ]; then
    detail "PATH not modified (ENVKEY_CLI_PATH_EDIT=0)"
    detail "add it: export PATH=\"$path_dir:\$PATH\""
    return 0
  fi
  case "${SHELL##*/}" in
    zsh) rc_file=$HOME/.zshrc ;;
    bash)
      if [ "$PLATFORM" = 'windows' ]; then
        rc_file=$HOME/.bash_profile
      else
        rc_file=$HOME/.bashrc
      fi
      ;;
    *) rc_file=$HOME/.profile ;;
  esac
  marker="# envk CLI tools path: $path_dir"
  if [ -f "$rc_file" ] && grep -Fq "$marker" "$rc_file"; then
    detail "$path_dir is already configured in $rc_file (open a new terminal to use it)"
    return 0
  fi
  if printf '\n%s\ncase ":$PATH:" in\n  *":%s:"*) ;;\n  *) export PATH="%s:$PATH" ;;\nesac\n' \
      "$marker" "$path_dir" "$path_dir" >> "$rc_file" 2>/dev/null; then
    detail "added $path_dir to PATH in $rc_file (open a new terminal to use it)"
  else
    detail "could not update $rc_file; add it: export PATH=\"$path_dir:\$PATH\""
  fi
}

# Earlier installers defaulted to $HOME/bin. When installing into the new
# default ($HOME/.local/bin), remove stale copies left in $HOME/bin and, once
# no envk tool remains there, the installer's marked PATH block for it — that
# block PREPENDS $HOME/bin and would otherwise shadow the new install in every
# new shell. $1: legacy dir; remaining args: this component's legacy files.
cleanup_legacy_install () {
  legacy_dir=${1%/}
  shift
  [ -n "$legacy_dir" ] || return 0
  if [ "$INSTALL_DIR" = "$legacy_dir" ]; then return 0; fi
  for name in "$@"; do
    if [ -e "$legacy_dir/$name" ] || [ -L "$legacy_dir/$name" ]; then
      if rm -f "$legacy_dir/$name" 2>/dev/null; then
        detail "removed previous install at $legacy_dir/$name"
      fi
    fi
  done
  for name in envk envkey envk-source envkey-source; do
    if [ -e "$legacy_dir/$name" ] || [ -L "$legacy_dir/$name" ]; then
      return 0
    fi
  done
  marker="# envk CLI tools path: $legacy_dir"
  for rc in "$HOME/.bashrc" "$HOME/.bash_profile" "$HOME/.zshrc" "$HOME/.profile"; do
    [ -f "$rc" ] || continue
    grep -Fq "$marker" "$rc" 2>/dev/null || continue
    if awk -v marker="$marker" '
        skip > 0 { skip--; next }
        $0 == marker { skip = 4; next }
        { print }
      ' "$rc" > "$rc.envk-tmp" && mv -f "$rc.envk-tmp" "$rc"; then
      detail "removed old $legacy_dir PATH entry from $rc"
    else
      rm -f "$rc.envk-tmp"
    fi
  done
}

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
   fail "unsupported platform $(uname -s). Supported: Linux, macOS, Windows (git-bash)."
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
   fail "unsupported architecture $(uname -m). Supported: x86_64/amd64, arm64/aarch64."
   ;;
esac

# Only targets the release matrix builds: ARM64 ships for macOS only. Linux and
# Windows ARM64 are future targets; fail closed here rather than requesting an
# artifact that does not exist.
case "${PLATFORM}/${ARCH}" in
 linux/amd64|darwin/amd64|darwin/arm64|windows/amd64)
   ;;
 *)
   fail "unsupported target ${PLATFORM}/${ARCH} in this release. Supported targets: linux/amd64, darwin/amd64, darwin/arm64, windows/amd64."
   ;;
esac

INSTALL_DIR=${ENVKEY_CLI_INSTALL_DIR:-$HOME/.local/bin}

printf 'envk CLI installer\n'
printf 'Copyright (c) 2022 Envkey Inc. (upstream), 2026 envk contributors - MIT License\n'
printf 'envk is an independent fork and is not affiliated with or endorsed by Envkey Inc.\n'

step "Resolve release version"
# Set Base URL
if [ -z "${ENVKEY_CLI_BASE_URL:-}" ]; then
  BASE_URL="$DEFAULT_BASE_URL"
else
  BASE_URL=${ENVKEY_CLI_BASE_URL%/}
  detail "custom base url $BASE_URL"
fi

# Set Version: first hit wins — explicit pin; explicit version URL; the pointer
# file env-k.dev serves beside this script; the GitHub release list (newest
# cli-v* tag); the version stamped at deploy time. The pointer file comes first
# because the unauthenticated GitHub API allows only 60 requests per hour per
# IP, which one shared office network burns through; downloads themselves are
# never rate limited. Resolution happens before download; the signature check
# on the downloaded artifact is what actually establishes trust, so an
# unauthenticated lookup adds no risk.
DEFAULT_VERSION_URL=https://env-k.dev/cli/version.txt
# Stamped with the live version by docs-deploy when this script is uploaded;
# the committed value is only the last-resort fallback.
DEFAULT_VERSION=2.9.0
if [ -n "${ENVKEY_CLI_VERSION:-}" ]; then
  VERSION=$ENVKEY_CLI_VERSION
  detail "pinned $VERSION"
elif [ -n "${ENVKEY_CLI_VERSION_URL:-}" ]; then
  VERSION=$(curl -fsSL "$ENVKEY_CLI_VERSION_URL" 2> /dev/null | tr -d '[:space:]')
  if [ -z "$VERSION" ]; then
    fail "could not determine the latest version from $ENVKEY_CLI_VERSION_URL (pass ENVKEY_CLI_VERSION=<version>)."
  fi
  detail "latest $VERSION"
else
  VERSION=$(curl -fsSL "$DEFAULT_VERSION_URL" 2> /dev/null | tr -d '[:space:]')
  if [ -z "$VERSION" ]; then
    auth=()
    if [ -n "${GITHUB_TOKEN:-}" ]; then auth=(-H "Authorization: Bearer $GITHUB_TOKEN"); fi
    VERSION=$(curl -fsSL "${auth[@]}" "$RELEASES_API" 2> /dev/null |
      grep -o '"tag_name":[[:space:]]*"cli-v[0-9][^"]*"' |
      sed 's/.*"cli-v\([^"]*\)".*/\1/' |
      sort -t. -k1,1n -k2,2n -k3,3n | tail -1)
    if [ -z "$VERSION" ]; then
      VERSION=$DEFAULT_VERSION
      warn "version lookup failed (network or GitHub rate limit); installing $VERSION, the version current when this script was last deployed"
    fi
  fi
  detail "$VERSION"
fi
case "$VERSION" in
  ''|*[!0-9A-Za-z.+-]*)
    fail "invalid version '$VERSION'."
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

step "Locate minisign"
# fail closed: no minisign, no install (resolved before any envk download)
if ! command -v minisign > /dev/null 2>&1; then
  detail "minisign not found; fetching the shared bootstrap"
  curl -fsSL -o "$TMP_DIR/minisign-bootstrap.sh" "$MINISIGN_BOOTSTRAP_URL" \
    || fail "failed to download $MINISIGN_BOOTSTRAP_URL"
  . "$TMP_DIR/minisign-bootstrap.sh"
  resolve_minisign
else
  MINISIGN_BIN=$(command -v minisign)
  detail "$MINISIGN_BIN"
fi

step "Download release"
detail "$URL"
if ! curl -fsSL -o "$TMP_DIR/$ARTIFACT" "$URL"; then
  fail "failed to download $URL"
fi
if ! curl -fsSL -o "$TMP_DIR/$ARTIFACT.minisig" "$URL.minisig"; then
  fail "failed to download $URL.minisig -- unsigned artifacts are refused."
fi

step "Verify artifact signature"
# Fork key only. There is no upstream-key fallback.
if ! "$MINISIGN_BIN" -Vm "$TMP_DIR/$ARTIFACT" -P "$FORK_MINISIGN_PUBKEY" > "$TMP_DIR/minisign.log" 2>&1; then
  cat "$TMP_DIR/minisign.log" >&2
  fail "$ARTIFACT signature invalid. Refusing to install."
fi
detail "$ARTIFACT signed by the fork minisign key"

step "Install to $INSTALL_DIR"
mkdir "$TMP_DIR/extract"
tar -xzf "$TMP_DIR/$ARTIFACT" -C "$TMP_DIR/extract"
if [ ! -f "$TMP_DIR/extract/$BINARY" ]; then
  fail "$ARTIFACT does not contain $BINARY."
fi
chmod 0755 "$TMP_DIR/extract/$BINARY"

mkdir -p "$INSTALL_DIR" 2>/dev/null || fail "could not create $INSTALL_DIR."
if [ ! -w "$INSTALL_DIR" ]; then
  if [ "$INSTALL_DIR" = "/usr/local/bin" ] && command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
    sudo mv -f "$TMP_DIR/extract/$BINARY" "$INSTALL_DIR/"
    sudo ln -sfn envk "$INSTALL_DIR/envkey"
    detail "installed with sudo"
  else
    fail "$INSTALL_DIR is not writable. Choose a user directory or set ENVKEY_CLI_INSTALL_DIR."
  fi
elif [ "$PLATFORM" = 'windows' ]; then
  mv -f "$TMP_DIR/extract/envk.exe" "$INSTALL_DIR/"
  # git-bash cannot create symlinks without extra privileges: the ruling is a
  # copy for the envkey alias.
  cp -f "$INSTALL_DIR/envk.exe" "$INSTALL_DIR/envkey.exe"
else
  mv -f "$TMP_DIR/extract/$BINARY" "$INSTALL_DIR/"
  ln -sfn envk "$INSTALL_DIR/envkey"
fi
detail "$BINARY + $ALIAS alias"

if [ -z "${ENVKEY_CLI_INSTALL_DIR:-}" ] && [ "$INSTALL_DIR" != "/usr/local/bin" ] && [ -e /usr/local/bin/envk ]; then
  warn "found an existing system install at /usr/local/bin/envk; this installer uses $INSTALL_DIR. Put it first in PATH or remove the old copy."
fi
if [ "$INSTALL_DIR" = "$HOME/.local/bin" ]; then
  cleanup_legacy_install "$HOME/bin" envk envkey
fi
ensure_path "$INSTALL_DIR"

printf '\nDone. envk %s is installed in %s\n' "$VERSION" "$INSTALL_DIR"
printf '  envk --version:   %s\n' "$("$INSTALL_DIR/$BINARY" --version)"
printf '  envkey --version: %s\n' "$("$INSTALL_DIR/$ALIAS" --version)"
printf "\nRun 'envk --help' (or 'envkey --help') to get started.\n"
