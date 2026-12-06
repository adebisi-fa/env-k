#!/usr/bin/env bash
# Verifies a Go-generated recovery-key fixture with the real TS crypto
# (@core/lib/crypto/inline). Exit 0 means Go -> TS interop passed.
#
# Usage: scripts/parity/verify_recovery_go.sh <fixture.json>
#   Produce the fixture with:
#     ENVK_WRITE_GO_RECOVERY_FIXTURE=/tmp/go_recovery.json \
#       go test ./crypto/... -run TestWriteGoRecoveryFixture -count=1
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TS_NODE="${TS_NODE:-$REPO_ROOT/node_modules/.bin/ts-node}"
FIXTURE="${1:?usage: verify_recovery_go.sh <fixture.json>}"

export NODE_PATH="$REPO_ROOT/public/app/node_modules${NODE_PATH:+:$NODE_PATH}"

"$TS_NODE" --transpile-only \
  --compiler-options '{"module":"commonjs","esModuleInterop":true,"target":"es2019"}' \
  "$REPO_ROOT/scripts/parity/verify_recovery_go.ts" "$FIXTURE"
