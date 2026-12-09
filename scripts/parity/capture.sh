#!/usr/bin/env bash
# envk parity harness — capture run.
#   1. ensure stack up (up.sh)
#   2. reset API state to the seed snapshot (.state/seed.sql)
#   3. run TS CLI 2.5.0 in a throwaway container (isolated ports + fresh HOME)
#   4. normalize raw captures -> fixtures + manifest
# usage: capture.sh [OUT_DIR]   (default: scripts/parity/fixtures)
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PUBLIC=$(cd "$HERE/../../public" && pwd)
OUT=${1:-$HERE/fixtures}
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)

[ -f "$HERE/.state/seed.sql" ] || { echo "no seed snapshot; run setup.sh first" >&2; exit 1; }
CA_ROOT=${CAROOT:-$HOME/.local/share/mkcert}
[ -f "$CA_ROOT/rootCA.pem" ] || {
  echo "no mkcert CA at $CA_ROOT/rootCA.pem; run up.sh prerequisites or set CAROOT" >&2
  exit 1
}
"$HERE/up.sh"

docker exec -i envkey_community_mysql8 mysql envkey_development_community \
  < "$HERE/.state/seed.sql"

CLI_BUILD="$PUBLIC/app/client/cli-ts/build"
if [ ! -f "$CLI_BUILD/envkey-cli.js" ]; then
  (cd "$PUBLIC/app/client/cli-ts" &&
    NODE_OPTIONS=--openssl-legacy-provider \
    ../../../../node_modules/.bin/webpack --config webpack.cli.ts >/dev/null)
fi

# Throwaway capture container. Why a container: the CLI client hardcodes the
# core-proc ports 19047/19049 (core/src/lib/core_proc), and this host runs a
# live user core process there. The container gives the capture its own port
# space and a fresh HOME (sandbox state); the host user's ~/.envkey and core
# process are never reachable from it.
docker rm -f envkey-parity-capture >/dev/null 2>&1 || true
cleanup() {
  docker exec envkey-parity-capture chown -R "$(id -u):$(id -g)" /out >/dev/null 2>&1 || true
  docker rm -f envkey-parity-capture >/dev/null 2>&1 || true
}
trap cleanup EXIT
docker run -d --name envkey-parity-capture --hostname envkey-parity \
  --add-host localdev-community.envkey.com:host-gateway \
  -v "$CLI_BUILD":/cli:ro \
  -v "$PUBLIC/app/core/build/worker.js":/worker/worker.js:ro \
  -v "$HERE":/parity:ro \
  -v "$HERE/.state/seed.json":/seed.json:ro \
  -v "$CA_ROOT/rootCA.pem":/parity-ca.pem:ro \
  -v "$OUT":/out \
  -e HOME=/sandbox \
  -e WORKER_PATH=/worker/worker.js \
  -e ENVKEY_CLOUD_PROD_HOST=localdev-community.envkey.com:2999 \
  -e NODE_EXTRA_CA_CERTS=/parity-ca.pem \
  -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" \
  -e NO_TTY=1 -e TERM=dumb -e NO_COLOR=1 -e COLUMNS=100 -e SHELL=/bin/bash \
  node:24 sleep 3600 >/dev/null

docker exec envkey-parity-capture node /parity/run_cases.js

node "$HERE/normalize.js" "$OUT"
echo "fixtures written to $OUT"
