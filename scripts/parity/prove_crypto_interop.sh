#!/usr/bin/env bash
# One-command proof of the config-envelope write path:
#   1. TS -> Go: Go decrypts committed TS fixtures
#   2. Go -> TS: generate a fresh Go fixture, TS decrypts it
#   3. full envkey-source test suite
#
# Host note: envkey-source's machines may need
#   GO=/home/adebisi-fa/.local/go/bin/go GOROOT=/home/adebisi-fa/.local/go
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TS_NODE="${TS_NODE:-$REPO_ROOT/node_modules/.bin/ts-node}"
GO="${GO:-go}"
MODULE_DIR="$REPO_ROOT/public/sdks/envkey-source"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

export NODE_PATH="$REPO_ROOT/public/app/node_modules${NODE_PATH:+:$NODE_PATH}"

echo "== 1. TS -> Go: decrypt committed TS fixtures =="
(
  cd "$MODULE_DIR"
  "$GO" test ./crypto/... -run TestTSInteropFixtures -count=1 -v
)

echo "== 2. Go -> TS: generate fresh Go ciphertexts =="
(
  cd "$MODULE_DIR"
  ENVK_WRITE_GO_CRYPTO_FIXTURE="$TMP_DIR/go_to_ts.json" \
    "$GO" test ./crypto/... -run TestWriteGoInteropFixture -count=1 -v
)

echo "== 2b. Go -> TS: decrypt them with @core/lib/crypto/inline =="
"$REPO_ROOT/scripts/parity/verify_go_crypto.sh" "$TMP_DIR/go_to_ts.json"

echo "== 3. envkey-source test suite =="
(
  cd "$MODULE_DIR"
  "$GO" test ./...
)
