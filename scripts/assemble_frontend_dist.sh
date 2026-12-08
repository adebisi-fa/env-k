#!/usr/bin/env bash
# Assemble the Tauri frontend dist: the webpack UI build emits no index.html,
# so copy the build output and add scripts/frontend-index.html (modeled on the
# former Electron shell's page, minus Electron-only bits).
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

# index.html: the page the Electron shell used (retitled when it moved here).
# It is platform-neutral (root div + <script src="index.js"> + preloader);
# it has no Electron-only bits.
cp "$ROOT/scripts/frontend-index.html" "$DEST/index.html"

# favicon: the brand mark referenced by index.html
cp "$ROOT/scripts/favicon.svg" "$DEST/favicon.svg"


echo "assembled frontend dist -> $DEST ($(ls "$DEST" | wc -l) files)"
