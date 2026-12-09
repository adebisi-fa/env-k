#!/usr/bin/env bash
# envk parity harness — TS recovery-key / trust-chain fixture recorder.
#
# Captures a real TS CLI 2.5.0 CREATE_RECOVERY_KEY request (sent by
# `accounts accept-invite` when the user has org_generate_recovery_key) and
# turns it into the committed Go fixtures:
#   public/sdks/envkey-source/crypto/testdata/recovery.json
#   public/sdks/envkey-source/crypto/testdata/trust_chains.json
#
# Capture point: the local nginx proxy (:2999). The script adds a JSON
# access-log format with $request_body to a COPY of the proxy config in
# .state/ (never the tracked repo file), reloads nginx, runs the scripted CLI
# flow in the throwaway capture container, then removes the recording config.
#
# Reuses record_signed_payloads.js (stage "setup") for the isolated CLI run:
# accept-invite prints the recovery phrase and sends CREATE_RECOVERY_KEY.
# Its follow-up branch/server creation is harmless and keeps one battle-tested
# sandbox driver instead of a second copy.
#
# Additive mode: capture.sh/replay.sh/cases.json and the 2.2 signed-payload
# fixture are untouched. Synthetic parity data only.
#
# usage: record_recovery.sh
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PUBLIC=$(cd "$HERE/../../public" && pwd)
REPO_ROOT=$(cd "$HERE/../.." && pwd)
STATE="$HERE/.state"
RUN_DIR="$STATE/recovery"
RAW="$RUN_DIR/_signed_raw"
LOG="$RUN_DIR/requests.log"
OUT="$PUBLIC/sdks/envkey-source/crypto/testdata"
PROXY_DIR="$STATE/proxy-config"
SITE_CONF="$PROXY_DIR/localdev-community.envkey.com.conf"
CONTAINER=envkey-parity-recovery

[ -f "$STATE/seed.sql" ] || { echo "no seed snapshot; run setup.sh first" >&2; exit 1; }
CA_ROOT=${CAROOT:-$HOME/.local/share/mkcert}
[ -f "$CA_ROOT/rootCA.pem" ] || {
  echo "no mkcert CA at $CA_ROOT/rootCA.pem; run up.sh prerequisites or set CAROOT" >&2
  exit 1
}
"$HERE/up.sh"

# Fresh equivalent API state, same contract as capture.sh.
docker exec -i envkey_community_mysql8 mysql envkey_development_community \
  < "$STATE/seed.sql"

CLI_BUILD="$PUBLIC/app/client/cli-ts/build"
if [ ! -f "$CLI_BUILD/envkey-cli.js" ]; then
  (cd "$PUBLIC/app/client/cli-ts" &&
    NODE_OPTIONS=--openssl-legacy-provider \
    ../../../../node_modules/.bin/webpack --config webpack.cli.ts >/dev/null)
fi

# --- recording config (proxy-config copy only) ------------------------------
SITE_BACKUP=$(mktemp)
cp "$SITE_CONF" "$SITE_BACKUP"
cleanup() {
  docker exec "$CONTAINER" chown -R "$(id -u):$(id -g)" /out >/dev/null 2>&1 || true
  cp "$SITE_BACKUP" "$SITE_CONF" 2>/dev/null || true
  rm -f "$SITE_BACKUP" "$PROXY_DIR/00-record.conf"
  docker exec nginx-https-local rm -f /var/log/nginx/record.log >/dev/null 2>&1 || true
  docker exec nginx-https-local nginx -s reload >/dev/null 2>&1 || true
  docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
}
trap cleanup EXIT

cat > "$PROXY_DIR/00-record.conf" <<'EOF'
log_format signed_body escape=json '{"t":"$time_iso8601","m":"$request_method","u":"$request_uri","b":"$request_body"}';
client_body_buffer_size 32m;
EOF
python3 - "$SITE_CONF" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
marker = "    client_max_body_size 0;\n"
assert marker in s, "proxy conf shape changed"
needle = marker + "    access_log /var/log/nginx/record.log signed_body;\n"
if "record.log" not in s:
    s = s.replace(marker, needle, 1)
    open(p, "w").write(s)
PY
docker exec nginx-https-local nginx -t >/dev/null
docker exec nginx-https-local nginx -s reload >/dev/null
sleep 1
docker exec nginx-https-local sh -c ': > /var/log/nginx/record.log'

mkdir -p "$RUN_DIR"
rm -rf "$RAW"
rm -f "$LOG"
docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
docker run -d --name "$CONTAINER" --hostname envkey-parity \
  --add-host localdev-community.envkey.com:host-gateway \
  -v "$CLI_BUILD":/cli:ro \
  -v "$PUBLIC/app/core/build/worker.js":/worker/worker.js:ro \
  -v "$HERE":/parity:ro \
  -v "$REPO_ROOT/node_modules":/nm:ro \
  -v "$STATE/seed.json":/seed.json:ro \
  -v "$CA_ROOT/rootCA.pem":/parity-ca.pem:ro \
  -v "$RUN_DIR":/out \
  -e HOME=/sandbox \
  -e WORKER_PATH=/worker/worker.js \
  -e ENVKEY_CLOUD_PROD_HOST=localdev-community.envkey.com:2999 \
  -e NODE_EXTRA_CA_CERTS=/parity-ca.pem \
  -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" \
  -e NO_TTY=1 -e TERM=dumb -e NO_COLOR=1 -e COLUMNS=100 -e SHELL=/bin/bash \
  node:24 sleep 3600 >/dev/null

docker exec "$CONTAINER" node /parity/record_signed_payloads.js setup

# Collect the proxy log before cleanup removes the recording config/file.
docker exec nginx-https-local cat /var/log/nginx/record.log > "$LOG"

NODE_PATH="$PUBLIC/app/node_modules${NODE_PATH:+:$NODE_PATH}" \
  node "$REPO_ROOT/node_modules/.bin/ts-node" \
  --transpile-only \
  --compiler-options '{"module":"commonjs","esModuleInterop":true,"target":"es2019"}' \
  "$HERE/gen_recovery_fixtures.ts" "$RAW" "$LOG" "$STATE/seed.json" "$OUT"

echo "recovery fixtures written to $OUT/recovery.json and $OUT/trust_chains.json"
