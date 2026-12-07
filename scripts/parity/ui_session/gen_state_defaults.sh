#!/usr/bin/env bash
# Regenerate the Go core's default state key set from the frozen TS types.
# Writes public/app/client/cli-go/internal/coreproc/server/state_defaults.json
# and a provenance copy in scripts/parity/ui_session/state/default-state.json.
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../../.." && pwd)
TESTS="$REPO/public/app/tests"
OUT="$REPO/public/app/client/cli-go/internal/coreproc/server/state_defaults.json"

TMP=$(mktemp "${TMPDIR:-/tmp}/envk-defaults.XXXXXX.ts")
trap 'rm -f "$TMP"' EXIT
cat > "$TMP" <<'EOF'
import { Client } from "@core/types";
console.log(
  JSON.stringify(
    {
      account: Client.defaultAccountState,
      client: Client.defaultClientState,
      proc: Client.defaultProcState,
    },
    null,
    2
  )
);
EOF

(cd "$TESTS" &&
  NODE_OPTIONS=--openssl-legacy-provider TS_NODE_PROJECT=tsconfig.json \
    npx ts-node --transpile-only -r tsconfig-paths/register "$TMP") > "$OUT"
echo "wrote $OUT"
