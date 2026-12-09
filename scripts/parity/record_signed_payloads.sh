#!/usr/bin/env bash
# envk parity harness — TS signed-payload request-body recorder.
#
# Records the API request bodies the frozen TS CLI 2.5.0 sends for the two
# signed-payload action classes:
#   - GENERATE_KEY  (access grant; payload.signedTrustedRoot)
#   - UPDATE_ENVS   (config update; payload.encryptedByTrustChain)
#
# Capture point: the local nginx proxy (:2999). The script adds a JSON
# access-log format with $request_body to a COPY of the proxy config in
# .state/ (never the tracked repo file), reloads nginx, runs the scripted CLI
# flow in the throwaway capture container, then removes the recording config.
#
# Writes:
#   .state/signed_payloads/requests.log   raw proxy log lines for the run
#   .state/signed_payloads/_signed_raw/*  CLI stdout/stderr/argv + core auth
# and regenerates the committed fixture:
#   public/sdks/envkey-source/crypto/testdata/signed_payloads.json
#
# Additive mode: capture.sh/replay.sh/cases.json are untouched.
#
# usage: record_signed_payloads.sh
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PUBLIC=$(cd "$HERE/../../public" && pwd)
REPO_ROOT=$(cd "$HERE/../.." && pwd)
STATE="$HERE/.state"
RAW="$STATE/signed_payloads/_signed_raw"
LOG="$STATE/signed_payloads/requests.log"
FIXTURE="$PUBLIC/sdks/envkey-source/crypto/testdata/signed_payloads.json"
PROXY_DIR="$STATE/proxy-config"
SITE_CONF="$PROXY_DIR/localdev-community.envkey.com.conf"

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
  docker exec envkey-parity-record chown -R "$(id -u):$(id -g)" /out >/dev/null 2>&1 || true
  cp "$SITE_BACKUP" "$SITE_CONF" 2>/dev/null || true
  rm -f "$SITE_BACKUP" "$PROXY_DIR/00-record.conf"
  docker exec nginx-https-local rm -f /var/log/nginx/record.log >/dev/null 2>&1 || true
  docker exec nginx-https-local nginx -s reload >/dev/null 2>&1 || true
  docker rm -f envkey-parity-record >/dev/null 2>&1 || true
}
trap cleanup EXIT

# escape=json keeps every log line valid JSON; b is the exact body as sent.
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

mkdir -p "$STATE/signed_payloads"
rm -rf "$RAW"
docker rm -f envkey-parity-record >/dev/null 2>&1 || true
docker run -d --name envkey-parity-record --hostname envkey-parity \
  --add-host localdev-community.envkey.com:host-gateway \
  -v "$CLI_BUILD":/cli:ro \
  -v "$PUBLIC/app/core/build/worker.js":/worker/worker.js:ro \
  -v "$HERE":/parity:ro \
  -v "$REPO_ROOT/node_modules":/nm:ro \
  -v "$STATE/seed.json":/seed.json:ro \
  -v "$CA_ROOT/rootCA.pem":/parity-ca.pem:ro \
  -v "$STATE/signed_payloads":/out \
  -e HOME=/sandbox \
  -e WORKER_PATH=/worker/worker.js \
  -e ENVKEY_CLOUD_PROD_HOST=localdev-community.envkey.com:2999 \
  -e NODE_EXTRA_CA_CERTS=/parity-ca.pem \
  -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" \
  -e NO_TTY=1 -e TERM=dumb -e NO_COLOR=1 -e COLUMNS=100 -e SHELL=/bin/bash \
  node:24 sleep 3600 >/dev/null

docker exec envkey-parity-record node /parity/record_signed_payloads.js setup

# Drop the branch environment's env-part key rows from the synthetic DB so the
# next commit must generate a fresh env key. That key is wrapped for the
# branch's server keyable, which makes UPDATE_ENVS attach encryptedByTrustChain
# (the TS config-update signed payload). The snapshot restores this mutation on
# the next run; the parity corpus is untouched.
BRANCH_SKEY=$(docker exec -i envkey_community_mysql8 mysql -N -B envkey_development_community \
  -e "select skey from objects where skey like 'g|environment|%' and JSON_UNQUOTE(JSON_EXTRACT(body,'\$.subName'))='signed-branch' limit 1")
APP_ID=$(cut -d'|' -f3 <<<"$BRANCH_SKEY")
BRANCH_ENV_ID=$(cut -d'|' -f4 <<<"$BRANCH_SKEY")
[ -n "$APP_ID" ] && [ -n "$BRANCH_ENV_ID" ] || { echo "signed-branch environment not found" >&2; exit 1; }
docker exec -i envkey_community_mysql8 mysql envkey_development_community \
  -e "delete from objects where skey = 'env|$APP_ID|$BRANCH_ENV_ID|env|env'"

docker exec envkey-parity-record node /parity/record_signed_payloads.js write

# Collect the proxy log before cleanup removes the recording config/file.
docker exec nginx-https-local cat /var/log/nginx/record.log > "$LOG"

node "$REPO_ROOT/node_modules/.bin/ts-node" \
  --transpile-only \
  --compiler-options '{"module":"commonjs","esModuleInterop":true,"target":"es2019"}' \
  "$HERE/gen_signed_payloads.ts" "$RAW" "$LOG" "$FIXTURE"

echo "signed payload fixture written to $FIXTURE"
