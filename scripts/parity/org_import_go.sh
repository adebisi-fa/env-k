#!/usr/bin/env bash
# Go IMPORT_ORG e2e replay: restore the oracle's source_state.sql, register the
# target org against the local API, run the Go import, write go_snapshot.json.
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
export GOROOT="$HOME/.local/go"
export PATH="$GOROOT/bin:$PATH"
cd "$REPO/public/app/client/cli"
ORGK_E2E=1 go test ./internal/coreproc/server -run TestImportOrgE2E -tags e2e -count=1 -v

STATE="$REPO/scripts/parity/.state/org_import"
node "$REPO/scripts/parity/decrypt_archive.js" \
  "$STATE/go_export.json" "$STATE/go_export_key.txt" "import-app" "IMPORT_KEY1" \
  > "$STATE/go_export_decrypted.json"
echo "OK: TS decrypts the Go-written archive (import-app + IMPORT_KEY1 present)"
