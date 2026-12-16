#!/usr/bin/env bash

# Installs envk-source (the runtime secret fetcher) and creates the
# `envkey-source` compatibility alias next to it. The upstream name keeps
# existing launch lines (`envkey-source -- your-app`) working.
# Canonical copy: served at https://env-k.dev/source/install.sh
#
# Overrides:
#   ENVK_SOURCE_BASE_URL  release download root, containing source-v<version>/
#                         (default: the fork's GitHub Releases)
#   ENVK_SOURCE_VERSION     pin a version explicitly (skips version resolution)
#   ENVK_SOURCE_VERSION_URL URL of a plain-text version string, for mirrors and
#                           hermetic tests (default resolution: the pointer file
#                           https://env-k.dev/source/version.txt, then the
#                           GitHub Releases API, then the version stamped in
#                           this script at deploy time)
#   ENVK_SOURCE_INSTALL_DIR  install into this directory (default: $HOME/.local/bin
#                           on every platform)
#   ENVK_SOURCE_PATH_EDIT   set to 0 to skip adding the install directory to
#                           PATH in the user's shell startup file
#
# Verification is mandatory (minisign required, fail closed). Trust policy
# matches the desktop's download path: the pinned version may be signed by the
# fork key or the upstream key (re-hosted upstream bytes); any other version
# must carry the fork key.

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

# Put the install dir on PATH for future shells. Existing startup files get an
# idempotent, marked block; a new terminal picks it up. Opt out with
# ENVK_SOURCE_PATH_EDIT=0.
ensure_path () {
  path_dir=${1%/}
  case ":${PATH}:" in
    *":$path_dir:"*)
      detail "$path_dir is already on PATH"
      return 0
      ;;
  esac
  if [ "${ENVK_SOURCE_PATH_EDIT:-1}" = '0' ]; then
    detail "PATH not modified (ENVK_SOURCE_PATH_EDIT=0)"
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

FORK_MINISIGN_PUBKEY=RWQRY45/0xIMW3fXl1/FMObUEpz52SoCyJp2+bwGEBcsddlnPu12gnpk
UPSTREAM_MINISIGN_PUBKEY=RWQ5lgVbbidOxaoIEsqZjbI6hHdS5Ri/SrDk9rNFFgiQZ4COuk6Li2HK
# Trust anchor, not a "latest" default: only these upstream bytes may be
# verified with the upstream key. Everything else must carry the fork key.
# Keep in sync with releases/envkeysource/envkeysource-version.txt.
PINNED_VERSION=2.4.3
RELEASES_API="https://api.github.com/repos/adebisi-fa/env-k/releases?per_page=100"
DEFAULT_BASE_URL=https://github.com/adebisi-fa/env-k/releases/download

MINISIGN_BOOTSTRAP_URL=${ENVK_MINISIGN_BOOTSTRAP_URL:-https://env-k.dev/minisign-bootstrap.sh}
PLATFORM=
ARCH=

TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/envk-source-install.XXXXXX")
cleanup () {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

case "$(uname -s)" in
 Darwin)  PLATFORM='darwin' ;;
 Linux)   PLATFORM='linux' ;;
 CYGWIN*|MINGW*|MSYS*) PLATFORM='windows' ;;
 *)
   fail "unsupported platform $(uname -s). Supported: Linux, macOS, Windows (git-bash)."
   ;;
esac

case "$(uname -m)" in
 x86_64|amd64) ARCH='amd64' ;;
 arm64|aarch64) ARCH='arm64' ;;
 *)
   fail "unsupported architecture $(uname -m). Supported: x86_64/amd64, arm64/aarch64."
   ;;
esac

case "${PLATFORM}/${ARCH}" in
 linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64)
   ;;
 *)
   fail "unsupported target ${PLATFORM}/${ARCH} in this release. Supported targets: linux/amd64, linux/arm64, darwin/amd64, darwin/arm64, windows/amd64."
   ;;
esac

INSTALL_DIR=${ENVK_SOURCE_INSTALL_DIR:-$HOME/.local/bin}

printf 'envk-source installer\n'

step "Resolve release version"
BASE_URL=${ENVK_SOURCE_BASE_URL:-$DEFAULT_BASE_URL}
BASE_URL=${BASE_URL%/}
# Version resolution, first hit wins: explicit pin; explicit version URL; the
# pointer file env-k.dev serves beside this script; the GitHub release list
# (newest source-v* tag); the version stamped at deploy time. The pointer file
# comes first because the unauthenticated GitHub API allows only 60 requests
# per hour per IP, which one shared office network burns through; downloads
# themselves are never rate limited. The signature check on the artifact
# establishes trust however the version was picked.
DEFAULT_VERSION_URL=https://env-k.dev/source/version.txt
# Stamped with the live version by docs-deploy when this script is uploaded;
# the committed value is only the last-resort fallback.
DEFAULT_VERSION=2.5.1
if [ -n "${ENVK_SOURCE_VERSION:-}" ]; then
  VERSION=$ENVK_SOURCE_VERSION
  detail "pinned $VERSION"
elif [ -n "${ENVK_SOURCE_VERSION_URL:-}" ]; then
  VERSION=$(curl -fsSL "$ENVK_SOURCE_VERSION_URL" 2> /dev/null | tr -d '[:space:]')
  if [ -z "$VERSION" ]; then
    fail "could not determine the version from $ENVK_SOURCE_VERSION_URL."
  fi
  detail "latest $VERSION"
else
  VERSION=$(curl -fsSL "$DEFAULT_VERSION_URL" 2> /dev/null | tr -d '[:space:]')
  if [ -z "$VERSION" ]; then
    auth=()
    if [ -n "${GITHUB_TOKEN:-}" ]; then auth=(-H "Authorization: Bearer $GITHUB_TOKEN"); fi
    VERSION=$(curl -fsSL "${auth[@]}" "$RELEASES_API" 2> /dev/null |
      grep -o '"tag_name":[[:space:]]*"source-v[0-9][^"]*"' |
      sed 's/.*"source-v\([^"]*\)".*/\1/' |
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

BINARY=envk-source
ALIAS=envkey-source
[ "$PLATFORM" = 'windows' ] && { BINARY=envk-source.exe; ALIAS=envkey-source.exe; }
ARTIFACT="envk-source_${VERSION}_${PLATFORM}_${ARCH}.tar.gz"
URL="$BASE_URL/source-v$VERSION/$ARTIFACT"

step "Locate minisign"
# fail closed: no minisign, no install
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
  fail "failed to download $URL -- has the source-v$VERSION release been published yet?"
fi
if ! curl -fsSL -o "$TMP_DIR/$ARTIFACT.minisig" "$URL.minisig"; then
  fail "failed to download $URL.minisig -- unsigned artifacts are refused."
fi

step "Verify artifact signature"
verify () { "$MINISIGN_BIN" -Vm "$TMP_DIR/$ARTIFACT" -P "$1" > /dev/null 2>&1; }
if verify "$FORK_MINISIGN_PUBKEY"; then
  detail "$ARTIFACT signed by the fork minisign key"
elif [ "$VERSION" = "$PINNED_VERSION" ] && verify "$UPSTREAM_MINISIGN_PUBKEY"; then
  detail "$ARTIFACT signed by the upstream minisign key (pinned $PINNED_VERSION)"
else
  fail "$ARTIFACT signature invalid against the trusted keys. Refusing to install."
fi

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
    sudo ln -sfn "$BINARY" "$INSTALL_DIR/$ALIAS"
    detail "installed with sudo"
  else
    fail "$INSTALL_DIR is not writable. Choose a user directory or set ENVK_SOURCE_INSTALL_DIR."
  fi
elif [ "$PLATFORM" = 'windows' ]; then
  mv -f "$TMP_DIR/extract/$BINARY" "$INSTALL_DIR/"
  cp -f "$INSTALL_DIR/$BINARY" "$INSTALL_DIR/$ALIAS"
else
  mv -f "$TMP_DIR/extract/$BINARY" "$INSTALL_DIR/"
  ln -sfn "$BINARY" "$INSTALL_DIR/$ALIAS"
fi
detail "$BINARY + $ALIAS alias"

if [ -z "${ENVK_SOURCE_INSTALL_DIR:-}" ] && [ "$INSTALL_DIR" != "/usr/local/bin" ] && [ -e /usr/local/bin/envk-source ]; then
  warn "found an existing system install at /usr/local/bin/envk-source; this installer uses $INSTALL_DIR. Put it first in PATH or remove the old copy."
fi
if [ "$INSTALL_DIR" = "$HOME/.local/bin" ]; then
  cleanup_legacy_install "$HOME/bin" envk-source envkey-source
fi
ensure_path "$INSTALL_DIR"

printf '\nDone. envk-source %s is installed in %s\n' "$VERSION" "$INSTALL_DIR"
printf "\nRun 'envk-source -- your-app-command' (or 'envkey-source -- ...' for existing scripts) to get started.\n"
