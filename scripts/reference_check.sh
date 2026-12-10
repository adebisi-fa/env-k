#!/usr/bin/env bash
# Build the component binaries and verify the configuration reference pages
# against their real --help output and source trees. Run from anywhere.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
GO=${GO:-go}
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

(cd "$ROOT/public/app/client/cli" && "$GO" build -o "$TMP/envk" .)
(cd "$ROOT/public/app/server" && "$GO" build -o "$TMP/envk-server" .)
(cd "$ROOT/public/sdks/envkey-source" && "$GO" build -o "$TMP/envk-source" .)

python3 "$ROOT/scripts/reference_check.py" "$TMP"
