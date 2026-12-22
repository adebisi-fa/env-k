#!/usr/bin/env bash
# Core-contract harness: run the same scenarios against the frozen TS core and
# the Go core, then diff the normalized transcripts and decrypted API payloads.
#
# Local only. Usage:
#   scripts/core-contract/run.sh --tier=1
#   scripts/core-contract/run.sh --scenario scripts/core-contract/scenarios/tier1/locals.json
#   scripts/core-contract/run.sh --tier=1 --ts-only|--go-only|--no-compare
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
PARITY="$REPO/scripts/parity"
STATE="$HERE/.state"
OUT="$STATE/out"
CA_ROOT=${CAROOT:-$HOME/.local/share/mkcert}
CA_FILE="$CA_ROOT/rootCA.pem"
SEED="$PARITY/.state/seed.json"
TS_CONTAINER=envkey-core-contract-ts
GO_MAIN_PORT=${CORE_CONTRACT_GO_MAIN_PORT:-19147}
GO_WS_PORT=${CORE_CONTRACT_GO_WS_PORT:-19148}
GO_STATUS_PORT=${CORE_CONTRACT_GO_STATUS_PORT:-19149}

tier=""
scenario_files=()
ts_only=0
go_only=0
no_compare=0
for arg in "$@"; do
  case "$arg" in
    --tier=*) tier="${arg#--tier=}" ;;
    --scenario=*) scenario_files+=("${arg#--scenario=}") ;;
    --scenario) echo "use --scenario=FILE" >&2; exit 2 ;;
    --ts-only) ts_only=1 ;;
    --go-only) go_only=1 ;;
    --no-compare) no_compare=1 ;;
    -h|--help) sed -n '2,10p' "$0"; exit 0 ;;
    *) echo "unknown argument: $arg" >&2; exit 2 ;;
  esac
done

if [ ${#scenario_files[@]} -eq 0 ]; then
  if [ -z "$tier" ]; then tier="1"; fi
  if [ "$tier" = "all" ]; then
    mapfile -t files < <(find "$HERE/scenarios" -name '*.json' | sort)
  else
    mapfile -t files < <(find "$HERE/scenarios/tier$tier" -name '*.json' 2>/dev/null | sort)
  fi
  [ ${#files[@]} -gt 0 ] || { echo "no scenarios for tier $tier" >&2; exit 2; }
  scenario_files=("${files[@]}")
fi

scenario_args=()
ts_scenario_args=()
for file in "${scenario_files[@]}"; do
  # --scenario may be relative to the caller's cwd; the TS leg needs a path
  # relative to /contract, so normalize before mapping.
  file=$(cd "$(dirname "$file")" && pwd)/$(basename "$file")
  scenario_args+=(--scenario "$file")
  rel=${file#"$HERE"/}
  case "$rel" in
    scenarios/*) ts_scenario_args+=(--scenario "/contract/$rel") ;;
    *) ts_scenario_args+=(--scenario "$file") ;;
  esac
done

[ -f "$SEED" ] || { echo "no $SEED; run scripts/parity/setup.sh first" >&2; exit 1; }
[ -f "$CA_FILE" ] || { echo "no mkcert CA at $CA_FILE" >&2; exit 1; }

mkdir -p "$STATE" "$OUT"
if [ -f "$STATE/token.pid" ]; then
  kill "$(cat "$STATE/token.pid")" >/dev/null 2>&1 || true
  rm -f "$STATE/token.pid"
fi
pkill -f "$HERE/token_server.js" >/dev/null 2>&1 || true
node "$HERE/token_server.js" >"$OUT/token-server.log" 2>&1 &
echo $! > "$STATE/token.pid"
export CAROOT="$CA_ROOT"
# up.sh blocks on its API child on some hosts; skip the bring-up when the stack
# is already healthy.
if ! (curl -sf --max-time 5 http://localhost:3014/ | grep -q "API OK" &&
      docker ps --format '{{.Names}}' | grep -qx envkey_community_mysql8 &&
      docker ps --format '{{.Names}}' | grep -qx nginx-https-local); then
  "$PARITY/up.sh"
fi

kill_api_connections() {
  # A sleeping API connection can hold a metadata lock and block the seed's
  # DROP TABLEs forever. The API reconnects on demand.
  docker exec envkey_community_mysql8 mysql -N -e \
    "SELECT ID FROM information_schema.PROCESSLIST
     WHERE DB='envkey_development_community' AND ID <> CONNECTION_ID()" |
    while read -r id; do
      [ -n "$id" ] && docker exec envkey_community_mysql8 mysql -e "KILL $id" >/dev/null 2>&1 || true
    done
}

reset_api() {
  kill_api_connections
  docker exec -i envkey_community_mysql8 mysql envkey_development_community \
    < "$PARITY/.state/seed.sql"
}

reset_api_with_device() {
  kill_api_connections
  docker exec -i envkey_community_mysql8 mysql envkey_development_community \
    < "$STATE/seed-with-device.sql"
}

build_ts() {
  local build="$REPO/public/app/client/cli-ts/build"
  local newer=""
  if [ -f "$build/envkey-core.js" ]; then
    newer=$(find "$REPO/public/app/client/cli-ts/src" "$REPO/public/app/core/src" \
      -newer "$build/envkey-core.js" -print -quit 2>/dev/null || true)
  fi
  if [ ! -f "$build/envkey-core.js" ] || [ ! -f "$build/envkey-cli.js" ] || [ -n "$newer" ]; then
    (cd "$REPO/public/app/client/cli-ts" &&
      NODE_OPTIONS=--openssl-legacy-provider \
      "$REPO/node_modules/.bin/webpack" --config webpack.cli.ts >/dev/null)
  fi
}

build_fetch_oracle() {
  (cd "$REPO/public/sdks/envkey-source" &&
    env -u GOROOT go build -o "$STATE/fetch-oracle" ./cmd/contract-fetch)
}

build_go() {
  (cd "$REPO/public/app/client/cli" &&
    env -u GOROOT go build -o "$STATE/envk" .)
}

record_setup() {
  local site="$PARITY/.state/proxy-config/localdev-community.envkey.com.conf"
  [ -f "$site" ] || { echo "missing proxy config $site" >&2; exit 1; }
  # A previous interrupted run may have left the injected access_log line.
  sed -i '/contract-record\.log contract_body/d' "$site"
  rm -f "$PARITY/.state/proxy-config/00-contract-record.conf"
  cp "$site" "$STATE/site.conf.bak"
  cat > "$PARITY/.state/proxy-config/00-contract-record.conf" <<'EOF'
log_format contract_body escape=json '{"t":"$time_iso8601","m":"$request_method","u":"$request_uri","b":"$request_body"}';
client_body_buffer_size 32m;
EOF
  python3 - "$site" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
marker = "    client_max_body_size 0;\n"
if "contract-record.log" not in s:
    s = s.replace(marker, marker + "    access_log /var/log/nginx/contract-record.log contract_body;\n", 1)
    open(p, "w").write(s)
PY
  docker exec nginx-https-local nginx -t >/dev/null
  docker exec nginx-https-local nginx -s reload >/dev/null
  docker exec nginx-https-local sh -c ': > /var/log/nginx/contract-record.log'
}

record_collect() {
  local dest=$1
  docker exec nginx-https-local cat /var/log/nginx/contract-record.log > "$dest"
}

record_cleanup() {
  local site="$PARITY/.state/proxy-config/localdev-community.envkey.com.conf"
  if [ -f "$site" ]; then
    sed -i '/contract-record\.log contract_body/d' "$site"
  fi
  rm -f "$PARITY/.state/proxy-config/00-contract-record.conf" "$STATE/site.conf.bak"
  docker exec nginx-https-local nginx -s reload >/dev/null 2>&1 || true
}

cleanup() {
  if [ -f "$STATE/token.pid" ]; then kill "$(cat "$STATE/token.pid")" >/dev/null 2>&1 || true; rm -f "$STATE/token.pid"; fi
  docker rm -f "$TS_CONTAINER" >/dev/null 2>&1 || true
  if [ -f "$STATE/go.pid" ]; then kill "$(cat "$STATE/go.pid")" >/dev/null 2>&1 || true; rm -f "$STATE/go.pid"; fi
  record_cleanup
}
trap cleanup EXIT

run_ts() {
  build_ts
  build_fetch_oracle
  reset_api
  docker rm -f "$TS_CONTAINER" >/dev/null 2>&1 || true
  docker run -d --name "$TS_CONTAINER" --hostname core-contract \
    --add-host localdev-community.envkey.com:host-gateway \
    -v "$REPO/public/app/client/cli-ts/build":/cli:ro \
    -v "$REPO/public/app/core/build/worker.js":/worker/worker.js:ro \
    -v "$HERE":/contract:ro \
    -v "$REPO/node_modules":/nm:ro \
    -v "$PARITY/.state/seed.json":/seed.json:ro \
    -v "$CA_FILE":/contract-ca.pem:ro \
    -v "$STATE/fetch-oracle":/contract-fetch:ro \
    -v "$OUT":/out \
    -e HOME=/sandbox \
    -e NODE_PATH=/nm \
    -e WORKER_PATH=/worker/worker.js \
    -e ENVKEY_CLOUD_PROD_HOST=localdev-community.envkey.com:2999 \
    -e NODE_EXTRA_CA_CERTS=/contract-ca.pem \
    node:24 sleep 3600 >/dev/null

  docker exec -d "$TS_CONTAINER" node /cli/envkey-core.js
  for _ in $(seq 1 30); do
    if docker exec "$TS_CONTAINER" node -e 'fetch("http://localhost:19049/alive").then(r=>process.exit(r.ok?0:1)).catch(()=>process.exit(1))' >/dev/null 2>&1; then break; fi
    sleep 1
  done
  local token encryption
  token=$(node -e 'console.log(require(process.argv[1]).inviteToken)' "$SEED")
  encryption=$(node -e 'console.log(require(process.argv[1]).encryptionToken)' "$SEED")
  docker exec "$TS_CONTAINER" node /cli/envkey-cli.js accounts accept-invite \
    --invite-token "$token" --encryption-token "$encryption" --name contract-sandbox >/dev/null
  # accept-invite stores auth; a normal read command refreshes the core graph.
  docker exec "$TS_CONTAINER" node /cli/envkey-cli.js apps list --json >/dev/null
  # Seed one inheritance relation through the CLI (which fetches envs). The
  # server blob is the oracle; /state only stores the override key.
  docker exec "$TS_CONTAINER" node /cli/envkey-cli.js set parity-app staging \
    PARITY_INHERIT=base-value --commit --json >/dev/null
  docker exec "$TS_CONTAINER" node /cli/envkey-cli.js set parity-app development \
    PARITY_INHERIT=inherits:staging --commit --json >/dev/null
  # Both runners must start from the same DB state, including this sandbox
  # device. Snapshot before any scenario writes.
  docker exec envkey_community_mysql8 mysqldump --single-transaction \
    envkey_development_community > "$STATE/seed-with-device.sql"
  docker exec nginx-https-local sh -c ': > /var/log/nginx/contract-record.log'
  mkdir -p "$STATE/ts-config"
  docker cp "$TS_CONTAINER:/sandbox/.config/envkey/." "$STATE/ts-config/" >/dev/null

  docker exec "$TS_CONTAINER" node /contract/runner.js \
    --core-url http://127.0.0.1:19047 --auth ua --home /sandbox \
    --out /out/ts-transcript.json --state-out /out/ts-state.json \
    --fetch-helper /contract-fetch --ws-url ws://127.0.0.1:19048 \
    --seed-url http://localdev-community.envkey.com:19200 \
    "${ts_scenario_args[@]}" | tee "$OUT/ts-run.log"
  record_collect "$STATE/ts-requests.log"
  docker exec nginx-https-local sh -c ': > /var/log/nginx/contract-record.log'
}

run_go() {
  build_go
  [ -f "$STATE/seed-with-device.sql" ] || { echo "missing seed-with-device.sql; run the TS leg first" >&2; exit 2; }
  reset_api_with_device
  # A prior interrupted run can leave its core holding the alternate ports.
  pkill -f "$STATE/envk core serve" >/dev/null 2>&1 || true
  sleep 0.5
  if ss -ltn 2>/dev/null | grep -q ":$GO_MAIN_PORT "; then
    echo "port $GO_MAIN_PORT is still in use" >&2
    exit 2
  fi
  rm -rf "$STATE/go-home"
  mkdir -p "$STATE/go-home/.config"
  cp -a "$STATE/ts-config" "$STATE/go-home/.config/envkey"
  # GitHub runners set XDG_CONFIG_HOME; pin it so the Go core reads the
  # same copied device key as the harness runner.
  HOME="$STATE/go-home" \
    XDG_CONFIG_HOME="$STATE/go-home/.config" \
    ENVK_CORE_PROC_MAIN_PORT="$GO_MAIN_PORT" \
    ENVK_CORE_PROC_WS_PORT="$GO_WS_PORT" \
    ENVK_CORE_PROC_STATUS_PORT="$GO_STATUS_PORT" \
    SSL_CERT_FILE="$CA_FILE" \
    "$STATE/envk" core serve --auth-mode ua >"$OUT/go-core.log" 2>&1 &
  echo $! > "$STATE/go.pid"
  local ready=0
  for _ in $(seq 1 30); do
    if curl -fsS "http://127.0.0.1:$GO_MAIN_PORT/alive" >/dev/null 2>&1; then ready=1; break; fi
    sleep 1
  done
  if [ "$ready" -ne 1 ]; then
    echo "Go core did not become ready on port $GO_MAIN_PORT" >&2
    exit 2
  fi
  docker exec nginx-https-local sh -c ': > /var/log/nginx/contract-record.log'
  NODE_EXTRA_CA_CERTS="$CA_FILE" node "$HERE/runner.js" --core-url "http://127.0.0.1:$GO_MAIN_PORT" --auth ua \
    --home "$STATE/go-home" --out "$OUT/go-transcript.json" --state-out "$OUT/go-state.json" \
    --fetch-helper "$STATE/fetch-oracle" --ws-url "ws://127.0.0.1:$GO_WS_PORT" \
    --seed-url http://localdev-community.envkey.com:19200 \
    "${scenario_args[@]}" | tee "$OUT/go-run.log"
  record_collect "$STATE/go-requests.log"
  kill "$(cat "$STATE/go.pid")" >/dev/null 2>&1 || true
  rm -f "$STATE/go.pid"
}

if [ "$go_only" -eq 1 ] && [ ! -d "$STATE/ts-config" ]; then
  echo "--go-only needs a prior TS run (missing $STATE/ts-config)" >&2
  exit 2
fi
if [ "$go_only" -eq 0 ]; then
  record_setup
  run_ts
fi
if [ "$ts_only" -eq 0 ]; then
  [ "$go_only" -eq 1 ] && record_setup
  run_go
fi
if [ "$go_only" -eq 0 ]; then record_cleanup; fi

[ "$no_compare" -eq 1 ] && exit 0
[ "$ts_only" -eq 1 ] || [ "$go_only" -eq 1 ] && exit 0

rm -f "$OUT/ts-api.json" "$OUT/go-api.json" "$OUT/ts-api.norm.json" "$OUT/go-api.norm.json"
node "$HERE/decrypt_capture.js" --requests "$STATE/ts-requests.log" --state "$OUT/ts-state.json" --out "$OUT/ts-api.json"
node "$HERE/decrypt_capture.js" --requests "$STATE/go-requests.log" --state "$OUT/go-state.json" --out "$OUT/go-api.json"
jq -e '.requests | length > 0' "$OUT/ts-api.json" >/dev/null
jq -e '.requests | length > 0' "$OUT/go-api.json" >/dev/null
node "$HERE/align_captures.js" "$OUT/ts-api.json" "$OUT/go-api.json"
node "$HERE/normalize.js" "$OUT/ts-transcript.json" "$OUT/ts.norm.json"
node "$HERE/normalize.js" "$OUT/go-transcript.json" "$OUT/go.norm.json"
node "$HERE/compare.js" "$OUT/ts.norm.json" "$OUT/go.norm.json"
node "$HERE/normalize.js" "$OUT/ts-api.json" "$OUT/ts-api.norm.json"
node "$HERE/normalize.js" "$OUT/go-api.json" "$OUT/go-api.norm.json"
node "$HERE/compare.js" "$OUT/ts-api.norm.json" "$OUT/go-api.norm.json"
echo "core-contract: PASS"
