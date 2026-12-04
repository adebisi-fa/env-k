#!/usr/bin/env bash
# Assemble the Tauri frontend dist: the webpack UI build emits no index.html,
# so copy the build output and generate one modeled on the Electron shell's
# index.html (public/app/client/electron/src/index.html), minus Electron-only bits.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SRC="$ROOT/public/app/client/ui/dist"
DEST="$ROOT/src-tauri/frontend-dist"

if [ ! -f "$SRC/index.js" ]; then
  echo "error: $SRC/index.js not found — build the UI first:" >&2
  echo "  (cd public/app/client/ui && NODE_OPTIONS=--openssl-legacy-provider npx webpack)" >&2
  exit 1
fi

rm -rf "$DEST"
mkdir -p "$DEST"
cp -r "$SRC"/. "$DEST"/

# index.html: the Electron shell's page, retitled. It is platform-neutral
# (root div + <script src="index.js"> + preloader); it has no Electron-only bits.
sed 's|<title>EnvKey</title>|<title>envk</title>|' \
  "$ROOT/public/app/client/electron/src/index.html" > "$DEST/index.html"


echo "assembled frontend dist -> $DEST ($(ls "$DEST" | wc -l) files)"
