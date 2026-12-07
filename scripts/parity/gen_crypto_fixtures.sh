#!/usr/bin/env bash
# Regenerates the committed Go <-> TS crypto interop fixtures:
#   - ts_to_go.json: produced by the real TS implementation
#   - go_to_ts.json: produced by the Go write path (via a gated Go test)
#
# Nonces, PBKDF2 salts and per-config keys are random by design, so rerunning
# this changes ciphertext bytes while the deterministic parts (keypairs, KDF
# vectors, plaintexts) stay byte-identical. Rerun deliberately, then re-run
# the Go tests.
#
# Host note: envkey-source's machines may need
#   GO=/home/adebisi-fa/.local/go/bin/go GOROOT=/home/adebisi-fa/.local/go
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TS_NODE="${TS_NODE:-$REPO_ROOT/node_modules/.bin/ts-node}"
GO="${GO:-go}"
TS_NODE_FLAGS=(--transpile-only --compiler-options '{"module":"commonjs","esModuleInterop":true,"target":"es2019"}')

export NODE_PATH="$REPO_ROOT/public/app/node_modules${NODE_PATH:+:$NODE_PATH}"

cd "$REPO_ROOT"
"$TS_NODE" "${TS_NODE_FLAGS[@]}" scripts/parity/gen_crypto_fixtures.ts

(
  cd "$REPO_ROOT/public/sdks/envkey-source"
  ENVK_WRITE_GO_CRYPTO_FIXTURE="$REPO_ROOT/public/sdks/envkey-source/crypto/testdata/go_to_ts.json" \
    "$GO" test ./crypto/... -run TestWriteGoInteropFixture -count=1 -v
)
