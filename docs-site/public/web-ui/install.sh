#!/usr/bin/env bash

# Downloads the signed, prebuilt static bundle of the envk web UI and extracts
# it to ./envk-web-ui, ready to deploy to any static host (index.html, one JS
# file, fonts, SPA rewrites). The bundle talks to the local core process on
# each operator's machine; nothing here needs git, node, or a build.
# Canonical copy: served at https://env-k.dev/web-ui/install.sh
#
# Overrides:
#   ENVK_WEB_UI_VERSION     pin a version explicitly (skips version resolution)
#   ENVK_WEB_UI_VERSION_URL URL of a plain-text version string, for mirrors and
#                           hermetic tests (default resolution: the pointer file
#                           https://env-k.dev/web-ui/version.txt, then the
#                           newest web-ui-v* release from the GitHub Releases
#                           API, then the version stamped in this script at
#                           deploy time)
#   ENVK_WEB_UI_BASE_URL    release download root, containing web-ui-v<version>/
#                           (default: the fork's GitHub Releases)
#   WEB_UI_OUT              extraction directory (default: ./envk-web-ui)
#
# Verification is mandatory: the tarball signature is checked with the fork
# minisign key BEFORE anything is extracted. A missing minisign, a missing
# signature or a bad signature aborts the install.

set -e

# Fork key: signs every envk release artifact. Keep in sync with
# minisign-fork.pub at the repository root.
FORK_MINISIGN_PUBKEY=RWQRY45/0xIMW3fXl1/FMObUEpz52SoCyJp2+bwGEBcsddlnPu12gnpk
RELEASES_API="https://api.github.com/repos/adebisi-fa/env-k/releases?per_page=100"
DEFAULT_BASE_URL=https://github.com/adebisi-fa/env-k/releases/download

OUT=${WEB_UI_OUT:-$PWD/envk-web-ui}

for tool in curl tar; do
  if ! command -v "$tool" > /dev/null 2>&1; then
    echo "Error: $tool is required." >&2
    exit 1
  fi
done

MINISIGN_BOOTSTRAP_URL=${ENVK_MINISIGN_BOOTSTRAP_URL:-https://env-k.dev/minisign-bootstrap.sh}
TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/envk-web-ui-install.XXXXXX")
cleanup () {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

BASE_URL=${ENVK_WEB_UI_BASE_URL:-$DEFAULT_BASE_URL}
BASE_URL=${BASE_URL%/}

# Version resolution, first hit wins: explicit pin; explicit version URL; the
# pointer file env-k.dev serves beside this script; the GitHub release list
# (newest web-ui-v* tag); the version stamped at deploy time. The pointer file
# comes first because the unauthenticated GitHub API allows only 60 requests
# per hour per IP, which one shared office network burns through; downloads
# themselves are never rate limited. The signature check on the artifact
# establishes trust however the version was picked.
DEFAULT_VERSION_URL=https://env-k.dev/web-ui/version.txt
# Stamped with the live version by docs-deploy when this script is uploaded;
# the committed value is only the last-resort fallback.
DEFAULT_VERSION=1.0.8
if [ -n "${ENVK_WEB_UI_VERSION}" ]; then
  VERSION=$ENVK_WEB_UI_VERSION
elif [ -n "${ENVK_WEB_UI_VERSION_URL}" ]; then
  VERSION=$(curl -fsSL "$ENVK_WEB_UI_VERSION_URL" 2> /dev/null | tr -d '[:space:]')
  if [ -z "$VERSION" ]; then
    echo "Error: could not determine the version from $ENVK_WEB_UI_VERSION_URL." >&2
    exit 1
  fi
else
  VERSION=$(curl -fsSL "$DEFAULT_VERSION_URL" 2> /dev/null | tr -d '[:space:]')
  if [ -z "$VERSION" ]; then
    auth=()
    if [ -n "${GITHUB_TOKEN:-}" ]; then auth=(-H "Authorization: Bearer $GITHUB_TOKEN"); fi
    VERSION=$(curl -fsSL "${auth[@]}" "$RELEASES_API" 2> /dev/null |
      grep -o '"tag_name":[[:space:]]*"web-ui-v[0-9][^"]*"' |
      head -1 | sed 's/.*"web-ui-v\([^"]*\)".*/\1/')
    if [ -z "$VERSION" ]; then
      VERSION=$DEFAULT_VERSION
      echo "Warning: version lookup failed (network or GitHub rate limit); installing $VERSION, the version current when this script was last deployed." >&2
    fi
  fi
fi
case "$VERSION" in
  ''|*[!0-9A-Za-z.+-]*)
    echo "Error: invalid version '$VERSION'." >&2
    exit 1
    ;;
esac

ARTIFACT="envk-web-ui_${VERSION}.tar.gz"
URL="$BASE_URL/web-ui-v$VERSION/$ARTIFACT"

# fail closed: no minisign, no install (checked before any download)
  if ! command -v minisign > /dev/null 2>&1; then
    echo "minisign not found; fetching the shared bootstrap"
    curl -fsSL -o "$TMP_DIR/minisign-bootstrap.sh" "$MINISIGN_BOOTSTRAP_URL" \
      || { echo "Error: failed to download $MINISIGN_BOOTSTRAP_URL" >&2; exit 1; }
    . "$TMP_DIR/minisign-bootstrap.sh"
    resolve_minisign
  else
    MINISIGN_BIN=$(command -v minisign)
  fi

echo "envk web UI $VERSION"
echo "Downloading $URL"
if ! curl -fsSL -o "$TMP_DIR/$ARTIFACT" "$URL"; then
  echo "Error: failed to download $URL" >&2
  exit 1
fi
if ! curl -fsSL -o "$TMP_DIR/$ARTIFACT.minisig" "$URL.minisig"; then
  echo "Error: failed to download $URL.minisig -- unsigned artifacts are refused." >&2
  exit 1
fi
if ! "$MINISIGN_BIN" -Vm "$TMP_DIR/$ARTIFACT" -P "$FORK_MINISIGN_PUBKEY"; then
  echo "Error: $ARTIFACT signature invalid. Refusing to install." >&2
  exit 1
fi
echo "$ARTIFACT verified"

mkdir -p "$TMP_DIR/extract"
tar -xzf "$TMP_DIR/$ARTIFACT" -C "$TMP_DIR/extract"
if [ ! -f "$TMP_DIR/extract/index.html" ]; then
  echo "Error: $ARTIFACT does not contain index.html." >&2
  exit 1
fi

rm -rf "$OUT"
mkdir -p "$OUT"
cp -r "$TMP_DIR/extract/." "$OUT/"

echo ""
echo "web UI bundle ready in $OUT — deploy it anywhere static:"
echo "  surge:    npx surge $OUT --domain envk.surge.sh"
echo "  cf pages: npx wrangler pages deploy $OUT"
echo "  netlify:  npx netlify deploy --dir $OUT --prod"
echo "  vercel:   npx vercel deploy $OUT --prod"
echo ""
echo "Then pair each operator's core with the deployed origin:"
echo "  export ENVK_CORE_AUTH_MODE=token ENVK_CORE_ALLOWED_ORIGINS=<the UI's origin>"
echo "  envk core start && envk core token   # paste the token into the pairing form"
