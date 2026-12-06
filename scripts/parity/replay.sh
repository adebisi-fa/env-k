#!/usr/bin/env bash
# envk parity harness — replay the committed corpus with the TS CLI binary
# (the exact property 1.3's CI enforces for the Go binary).
#
# Reads fixtures/manifest.json + each spec.json (resolved argv, documented
# order), executes them against fresh equivalent API state in a fresh sandbox,
# applies the same normalize.js rules, and diffs the result against the
# committed fixtures. Zero diff = replay contract holds.
#
# usage: replay.sh [FIXTURES_DIR]
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PUBLIC=$(cd "$HERE/../../public" && pwd)
FIXTURES=${1:-$HERE/fixtures}
[ -d "$FIXTURES" ] || { echo "no fixtures dir: $FIXTURES" >&2; exit 1; }
FIXTURES=$(cd "$FIXTURES" && pwd)
REPLAY_OUT=/tmp/envk-parity-replay
rm -rf "$REPLAY_OUT"
mkdir -p "$REPLAY_OUT"

[ -f "$HERE/.state/seed.sql" ] || { echo "no seed snapshot; run setup.sh first" >&2; exit 1; }
"$HERE/up.sh"

docker exec -i envkey_community_mysql8 mysql envkey_development_community \
  < "$HERE/.state/seed.sql"

CLI_BUILD="$PUBLIC/app/client/cli/build"
if [ ! -f "$CLI_BUILD/envkey-cli.js" ]; then
  (cd "$PUBLIC/app/client/cli" &&
    NODE_OPTIONS=--openssl-legacy-provider \
    ../../../../node_modules/.bin/webpack --config webpack.cli.ts >/dev/null)
fi

docker rm -f envkey-parity-replay >/dev/null 2>&1 || true
cleanup() {
  docker exec envkey-parity-replay chown -R "$(id -u):$(id -g)" /out >/dev/null 2>&1 || true
  docker rm -f envkey-parity-replay >/dev/null 2>&1 || true
}
trap cleanup EXIT
docker run -d --name envkey-parity-replay --hostname envkey-parity \
  --add-host localdev-community.envkey.com:host-gateway \
  -v "$CLI_BUILD":/cli:ro \
  -v "$PUBLIC/app/core/build/worker.js":/worker/worker.js:ro \
  -v "$HERE":/parity:ro \
  -v "$FIXTURES":/fixtures:ro \
  -v "$HERE/.state/seed.json":/seed.json:ro \
  -v "$HOME/.local/share/mkcert/rootCA.pem":/parity-ca.pem:ro \
  -v "$REPLAY_OUT":/out \
  -e HOME=/sandbox \
  -e WORKER_PATH=/worker/worker.js \
  -e ENVKEY_CLOUD_PROD_HOST=localdev-community.envkey.com:2999 \
  -e NODE_EXTRA_CA_CERTS=/parity-ca.pem \
  -e NO_TTY=1 -e TERM=dumb -e NO_COLOR=1 -e COLUMNS=100 -e SHELL=/bin/bash \
  node:24 sleep 3600 >/dev/null

docker exec envkey-parity-replay node /parity/run_cases.js --replay
node "$HERE/normalize.js" "$REPLAY_OUT"

if diff -r "$FIXTURES" "$REPLAY_OUT"; then
  echo "REPLAY OK: corpus replayed byte-identically with the TS CLI in documented order"
else
  echo "REPLAY FAIL: fixtures differ from replay (see diff above)"
  exit 1
fi
