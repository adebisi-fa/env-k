#!/usr/bin/env bash
# Regenerates public/app/client/cli/internal/coreproc/testdata/keyset_fixtures.json
# from the real TS key-distribution implementation (task 7.3b fixture gate).
# Deterministic: the graph and scopes are fixed, so reruns are byte-identical.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TS_NODE="${TS_NODE:-$REPO_ROOT/node_modules/.bin/ts-node}"
TS_NODE_FLAGS=(--transpile-only --compiler-options '{"module":"commonjs","esModuleInterop":true,"target":"es2019"}')

export NODE_PATH="$REPO_ROOT/public/app/node_modules${NODE_PATH:+:$NODE_PATH}"

cd "$REPO_ROOT"
"$TS_NODE" "${TS_NODE_FLAGS[@]}" scripts/parity/gen_keyset_fixtures.ts
