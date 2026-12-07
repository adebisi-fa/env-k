#!/usr/bin/env bash
# Decrypts a Go-generated crypto fixture with the real TS implementation
# (@core/lib/crypto/inline). Exit 0 means Go -> TS interop passed.
#
# Usage: scripts/parity/verify_go_crypto.sh [fixture.json]
#   default fixture: public/sdks/envkey-source/crypto/testdata/go_to_ts.json
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TS_NODE="${TS_NODE:-$REPO_ROOT/node_modules/.bin/ts-node}"
FIXTURE="${1:-$REPO_ROOT/public/sdks/envkey-source/crypto/testdata/go_to_ts.json}"

export NODE_PATH="$REPO_ROOT/public/app/node_modules${NODE_PATH:+:$NODE_PATH}"

"$TS_NODE" --transpile-only \
  --compiler-options '{"module":"commonjs","esModuleInterop":true,"target":"es2019"}' \
  "$REPO_ROOT/scripts/parity/verify_go_crypto.ts" "$FIXTURE"
