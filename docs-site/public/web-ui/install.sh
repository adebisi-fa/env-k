#!/usr/bin/env bash

# Builds a deployable static bundle of the envk web UI into ./web-dist
# (index.html + index.js + fonts + favicon — any static host can serve it).
# Canonical copy: served at https://env-k.dev/web-ui/install.sh
#
# The web UI has no binary to install: it is a static bundle that talks to the
# local core process on each operator's machine. This script automates the
# documented build (git clone + npm ci + scripts/build_web_dist.sh).
#
# Overrides:
#   WEB_UI_OUT   output directory (default: ./web-dist)
#   WEB_UI_REF   repo ref to build (default: main)

set -e

for tool in git node npm; do
  if ! command -v "$tool" > /dev/null 2>&1; then
    echo "Error: $tool is required to build the web UI bundle." >&2
    exit 1
  fi
done

OUT=${WEB_UI_OUT:-$PWD/web-dist}
REF=${WEB_UI_REF:-main}
case "$REF" in
  *[!A-Za-z0-9._/-]*) echo "Error: invalid ref '$REF'." >&2; exit 1 ;;
esac

TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/envk-web-ui.XXXXXX")
cleanup () {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

echo "Cloning env-k @ $REF and building the web UI bundle (needs a few minutes)..."
git clone --depth 1 --branch "$REF" https://github.com/adebisi-fa/env-k "$TMP_DIR/env-k"
(
  cd "$TMP_DIR/env-k"
  npm ci
  bash scripts/build_web_dist.sh
)

rm -rf "$OUT"
cp -r "$TMP_DIR/env-k/web-dist" "$OUT"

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
