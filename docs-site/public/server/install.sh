#!/usr/bin/env bash

# Installs the envk API server from the fork's signed release artifacts
# (envk-server_<version>_<os>_<arch>.tar.gz, tag server-v<version>).
# Canonical copy: served at https://env-k.dev/server/install.sh
#
# Overrides:
#   ENVK_SERVER_BASE_URL   release download root, containing server-v<version>/
#                          (default: the fork's GitHub Releases)
#   ENVK_SERVER_VERSION    pin a version explicitly (skips version resolution)
#   ENVK_SERVER_VERSION_URL URL of a plain-text version string, for mirrors and
#                          hermetic tests (default resolution: the pointer file
#                          https://env-k.dev/server/version.txt, then the
#                          newest server-v* release from the GitHub Releases
#                          API, then the version stamped in this script at
#                          deploy time)
#   INSTALL_DIR            install target directory (default: /opt/envk-server)
#
# Verification is mandatory: the tarball signature is checked with the server
# minisign key BEFORE anything is extracted. A missing minisign, a missing
# signature or a bad signature aborts the install.
#
# The server does not run migrations at startup; the installer prints the
# migrate + start steps at the end.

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

# Server key: signs every envk-server release artifact. Keep in sync with
# minisign-server.pub at the repository root.
SERVER_MINISIGN_PUBKEY=RWTf9lsdjEYnFf405Af4EEVw7Y1gvbNcyUiM/F3wkWuNwI+VO3IpZ/TU
RELEASES_API="https://api.github.com/repos/adebisi-fa/env-k/releases?per_page=100"
DEFAULT_BASE_URL=https://github.com/adebisi-fa/env-k/releases/download

MINISIGN_BOOTSTRAP_URL=${ENVK_MINISIGN_BOOTSTRAP_URL:-https://env-k.dev/minisign-bootstrap.sh}
PLATFORM=
ARCH=

TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/envk-server-install.XXXXXX")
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

# The release matrix (scripts/release/build_server.sh TARGETS).
case "${PLATFORM}/${ARCH}" in
 linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64)
   ;;
 *)
   fail "unsupported target ${PLATFORM}/${ARCH} in this release. Supported targets: linux/amd64, linux/arm64, darwin/amd64, darwin/arm64, windows/amd64."
   ;;
esac

INSTALL_DIR=${INSTALL_DIR:-/opt/envk-server}

printf 'envk server installer\n'

step "Resolve release version"
BASE_URL=${ENVK_SERVER_BASE_URL:-$DEFAULT_BASE_URL}
BASE_URL=${BASE_URL%/}
# Version resolution, first hit wins: explicit pin; explicit version URL; the
# pointer file env-k.dev serves beside this script; the GitHub release list
# (newest server-v* tag); the version stamped at deploy time. The pointer file
# comes first because the unauthenticated GitHub API allows only 60 requests
# per hour per IP, which one shared office network burns through; downloads
# themselves are never rate limited. The signature check on the artifact
# establishes trust however the version was picked.
DEFAULT_VERSION_URL=https://env-k.dev/server/version.txt
# Stamped with the live version by docs-deploy when this script is uploaded;
# the committed value is only the last-resort fallback.
DEFAULT_VERSION=2.5.0
if [ -n "${ENVK_SERVER_VERSION:-}" ]; then
  VERSION=$ENVK_SERVER_VERSION
  detail "pinned $VERSION"
elif [ -n "${ENVK_SERVER_VERSION_URL:-}" ]; then
  VERSION=$(curl -fsSL "$ENVK_SERVER_VERSION_URL" 2> /dev/null | tr -d '[:space:]')
  if [ -z "$VERSION" ]; then
    fail "could not determine the version from $ENVK_SERVER_VERSION_URL."
  fi
  detail "latest $VERSION"
else
  VERSION=$(curl -fsSL "$DEFAULT_VERSION_URL" 2> /dev/null | tr -d '[:space:]')
  if [ -z "$VERSION" ]; then
    auth=()
    if [ -n "${GITHUB_TOKEN:-}" ]; then auth=(-H "Authorization: Bearer $GITHUB_TOKEN"); fi
    VERSION=$(curl -fsSL "${auth[@]}" "$RELEASES_API" 2> /dev/null |
      grep -o '"tag_name":[[:space:]]*"server-v[0-9][^"]*"' |
      sed 's/.*"server-v\([^"]*\)".*/\1/' |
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

BINARY=envk-server
[ "$PLATFORM" = 'windows' ] && BINARY=envk-server.exe
ARTIFACT="envk-server_${VERSION}_${PLATFORM}_${ARCH}.tar.gz"
URL="$BASE_URL/server-v$VERSION/$ARTIFACT"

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
  fail "failed to download $URL -- has the server-v$VERSION release been published yet?"
fi
if ! curl -fsSL -o "$TMP_DIR/$ARTIFACT.minisig" "$URL.minisig"; then
  fail "failed to download $URL.minisig -- unsigned artifacts are refused."
fi

step "Verify artifact signature"
if ! "$MINISIGN_BIN" -Vm "$TMP_DIR/$ARTIFACT" -P "$SERVER_MINISIGN_PUBKEY" > "$TMP_DIR/minisign.log" 2>&1; then
  cat "$TMP_DIR/minisign.log" >&2
  fail "$ARTIFACT signature invalid. Refusing to install."
fi
detail "$ARTIFACT signed by the server minisign key"

step "Install to $INSTALL_DIR"
mkdir "$TMP_DIR/extract"
tar -xzf "$TMP_DIR/$ARTIFACT" -C "$TMP_DIR/extract"
if [ ! -f "$TMP_DIR/extract/$BINARY" ]; then
  fail "$ARTIFACT does not contain $BINARY."
fi
chmod 0755 "$TMP_DIR/extract/$BINARY"

if mkdir -p "$INSTALL_DIR" 2> /dev/null; then
  :
else
  sudo -n mkdir -p "$INSTALL_DIR" || fail "could not create $INSTALL_DIR."
fi
if [ -w "$INSTALL_DIR" ]; then
  mv -f "$TMP_DIR/extract/$BINARY" "$INSTALL_DIR/$BINARY" || fail "could not write $INSTALL_DIR/$BINARY."
else
  sudo -n mv -f "$TMP_DIR/extract/$BINARY" "$INSTALL_DIR/$BINARY" || fail "could not write $INSTALL_DIR/$BINARY (requires sudo)."
  detail "installed with sudo"
fi
detail "$BINARY"

printf '\nDone. envk-server %s is installed at %s/%s\n' "$VERSION" "$INSTALL_DIR" "$BINARY"
printf '\nNext steps (configure DATABASE_* / COMMUNITY_AUTH_HASH first, see docs):\n\n'
printf '  %s/%s migrate\n' "$INSTALL_DIR" "$BINARY"
printf '  %s/%s -port 3000 -socket-port 3002\n' "$INSTALL_DIR" "$BINARY"
printf '  curl -fsS http://127.0.0.1:3000/health\n'
