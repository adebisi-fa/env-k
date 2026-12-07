#!/usr/bin/env bash
# One-command proof of the recovery-key / trust-chain flows (task 2.3):
#   1. TS -> Go: Go decrypts the committed TS CREATE_RECOVERY_KEY artifacts and
#      verifies the captured signed trusted root + replacement chains.
#   2. Go -> TS: generate a fresh Go recovery artifact, TS decrypts/verifies it.
#   3. full envkey-source test suite.
#
# Host note: envkey-source's machines may need
#   GO=/home/adebisi-fa/.local/go/bin/go GOROOT=/home/adebisi-fa/.local/go
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
GO="${GO:-go}"
if [ -z "${GOROOT:-}" ] || [ ! -d "${GOROOT}" ]; then
  GOROOT="$(cd "$(dirname "$(command -v "$GO")")/.." && pwd)"
fi
export GOROOT
MODULE_DIR="$REPO_ROOT/public/sdks/envkey-source"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "== 1. TS -> Go: decrypt/verify committed TS recovery artifacts =="
(
  cd "$MODULE_DIR"
  GOROOT="$GOROOT" "$GO" test ./crypto/... ./trust/... -count=1 -v \
    -run 'TestRecovery|TestVerify|TestPublicKeyHash'
)

echo "== 2. Go -> TS: generate a fresh Go recovery artifact =="
(
  cd "$MODULE_DIR"
  GOROOT="$GOROOT" ENVK_WRITE_GO_RECOVERY_FIXTURE="$TMP_DIR/go_recovery.json" \
    "$GO" test ./crypto/... -run TestWriteGoRecoveryFixture -count=1 -v
)

echo "== 2b. Go -> TS: decrypt/verify it with @core/lib/crypto/inline =="
"$REPO_ROOT/scripts/parity/verify_recovery_go.sh" "$TMP_DIR/go_recovery.json"

echo "== 3. envkey-source test suite =="
(
  cd "$MODULE_DIR"
  GOROOT="$GOROOT" "$GO" test ./...
)
