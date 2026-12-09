#!/usr/bin/env bash
# Task 4.2 — desktop UI session recorder.
#
# Records the real Tauri UI's HTTP session against the frozen TS core process
# (login/bootstrap -> select env -> read vars -> write one var -> commit) and
# writes a fresh fixture set. The committed trace in `fixtures/` was produced
# with these exact steps; re-running this script writes a NEW recording to the
# given output directory (it never overwrites the committed trace).
#
# Preconditions (host facts from the port ledger):
#   - parity stack up: scripts/parity/up.sh ; seed snapshot exists
#   - node 24, docker, python3
#   - Xvfb + xdotool + scrot
#   - src-tauri/target/debug/envk is the Tauri debug build whose devUrl is
#     127.0.0.1:1430 (task 4.1 shell)
#   - mkcert CA at ~/.local/share/mkcert/rootCA.pem
#
# usage: record_ui_session.sh OUT_DIR
#
# Output:
#   OUT/raw-trace.jsonl         recorder output (never committed)
#   OUT/state/envkey-*.json     synthetic sandbox device state (commit with a
#                               trace so replay starts from the same device)
#   OUT/state/db-after-invite.sql  API snapshot after accept-invite
#   OUT/fixtures/               finalized HTTP trace + WS log + manifest
set -euo pipefail

OUT=${1:?usage: record_ui_session.sh OUT_DIR}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../../.." && pwd)
PUBLIC="$REPO/public"
SEED_JSON="$HERE/../.state/seed.json"
SEED_SQL="$HERE/../.state/seed.sql"
CA=${CAROOT:-$HOME/.local/share/mkcert}/rootCA.pem
[ -f "$SEED_JSON" ] && [ -f "$SEED_SQL" ] || {
  echo "run scripts/parity/setup.sh first" >&2
  exit 1
}
[ -f "$CA" ] || { echo "missing mkcert CA: $CA" >&2; exit 1; }

case "$OUT" in
  "$HOME"|/) echo "refusing to record into $OUT" >&2; exit 1 ;;
esac
mkdir -p "$OUT" "$OUT/home/.config/envkey" "$OUT/state"
OUT=$(cd "$OUT" && pwd)
HOME_DIR="$OUT/home"
CONFIG_DIR="$HOME_DIR/.config/envkey"

CORE_PID=""
APP_PID=""
HTTP_PID=""
XVFB_PID=""

core_env() {
  env HOME="$HOME_DIR" XDG_CONFIG_HOME="$CONFIG_DIR" \
    WORKER_PATH="$PUBLIC/app/core/build/worker.js" \
    ENVKEY_CLOUD_PROD_HOST=localdev-community.envkey.com:2999 \
    NODE_EXTRA_CA_CERTS="$CA" SSL_CERT_FILE="$CA" \
    NO_TTY=1 NO_COLOR=1 TERM=dumb "$@"
}

wait_alive() {
  for _ in $(seq 1 120); do
    if curl -fsS http://127.0.0.1:19049/alive >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.5
  done
  echo "core process did not become alive" >&2
  return 1
}

stop_core() {
  curl -fsS http://127.0.0.1:19047/stop >/dev/null 2>&1 || true
  for _ in $(seq 1 60); do
    curl -fsS http://127.0.0.1:19049/alive >/dev/null 2>&1 || return 0
    sleep 0.1
  done
  echo "core process did not stop" >&2
  return 1
}

assert_ports_free() {
  if ss -ltn 2>/dev/null | awk 'NR > 1 {print $4}' \
      | grep -Eq ':(19047|19048|19049)$'; then
    echo "refusing to record: core ports 19047/19048/19049 are busy" >&2
    exit 1
  fi
}

# Kill the UI before the core. If the core dies first, the Tauri shell's crash
# monitor respawns a sidecar with its cleared environment (the real HOME) — the
# exact failure mode behind the task 4.2 stale-core incident.
cleanup() {
  if [ -n "$APP_PID" ]; then
    kill "$APP_PID" 2>/dev/null || true
    wait "$APP_PID" 2>/dev/null || true
    APP_PID=""
  fi
  if [ -n "$CORE_PID" ]; then
    stop_core || true
    kill "$CORE_PID" 2>/dev/null || true
    wait "$CORE_PID" 2>/dev/null || true
    CORE_PID=""
  fi
  if [ -n "$HTTP_PID" ]; then
    kill "$HTTP_PID" 2>/dev/null || true
    HTTP_PID=""
  fi
  if [ -n "$XVFB_PID" ]; then
    kill "$XVFB_PID" 2>/dev/null || true
    XVFB_PID=""
  fi
}

trap cleanup EXIT INT TERM

# --- 1. fresh equivalent API state + sign-in context -----------------------
assert_ports_free
docker exec -i envkey_community_mysql8 mysql envkey_development_community \
  < "$SEED_SQL"

core_env node "$PUBLIC/app/client/cli-ts/build/envkey-core.js" \
  > "$OUT/core-signin.log" 2>&1 &
CORE_PID=$!
wait_alive

INVITE=$(node -p "require('$SEED_JSON').inviteToken")
ENCRYPTION=$(node -p "require('$SEED_JSON').encryptionToken")
core_env node "$PUBLIC/app/client/cli-ts/build/envkey-cli.js" accounts accept-invite \
  --invite-token "$INVITE" --encryption-token "$ENCRYPTION" \
  --name parity-device < /dev/null > "$OUT/accept-invite.log" 2>&1
stop_core
kill "$CORE_PID" 2>/dev/null || true
wait "$CORE_PID" 2>/dev/null || true
CORE_PID=""

cp "$CONFIG_DIR/envkey-file-store.json" "$CONFIG_DIR/envkey-keystore-fallback.json" \
  "$OUT/state/"
docker exec envkey_community_mysql8 mysqldump --single-transaction \
  envkey_development_community > "$OUT/state/db-after-invite.sql"

# --- 2. start the TS core with the recorder enabled ------------------------
assert_ports_free
TRACE="$OUT/raw-trace.jsonl"
core_env ENVK_UI_TRACE_FILE="$TRACE" \
  node "$PUBLIC/app/client/cli-ts/build/envkey-core.js" > "$OUT/core-record.log" 2>&1 &
CORE_PID=$!
wait_alive
: > "$TRACE" # drop startup socket chatter; seq is renumbered by finalize

# --- 3. drive the real Tauri UI -------------------------------------------
python3 -m http.server 1430 --bind 127.0.0.1 \
  --directory "$REPO/src-tauri/frontend-dist" > "$OUT/http.log" 2>&1 &
HTTP_PID=$!
Xvfb :9 -screen 0 1440x1000x24 > "$OUT/xvfb.log" 2>&1 &
XVFB_PID=$!
sleep 1

DISPLAY=:9 HOME="$HOME_DIR" XDG_CONFIG_HOME="$CONFIG_DIR" \
  XDG_DATA_HOME="$HOME_DIR/.local/share" NO_AT_BRIDGE=1 \
  WEBKIT_DISABLE_DMABUF_RENDERER=1 WEBKIT_DISABLE_COMPOSITING_MODE=1 \
  GDK_BACKEND=x11 "$REPO/src-tauri/target/debug/envk" \
  > "$OUT/app.log" 2>&1 &
APP_PID=$!

# The UI adopts the already-running core (same version), bootstraps /state,
# REFRESH_SESSION and FETCH_ENVS automatically, and selects the first app/env.
sleep 15
DISPLAY=:9 scrot -o "$OUT/shot-bootstrap.png"
DISPLAY=:9 xdotool mousemove 1060 237 click 1 # select Staging
sleep 1
DISPLAY=:9 xdotool mousemove 766 237 click 1  # select Development
sleep 1
DISPLAY=:9 xdotool mousemove 1060 237 click 1 # back to Staging (recorded env)
sleep 1
DISPLAY=:9 xdotool mousemove 765 358 click 1  # edit PARITY_KEY3 value cell
sleep 1
DISPLAY=:9 xdotool key ctrl+a
DISPLAY=:9 xdotool type --delay 20 'parity-value-3-staging-edited'
DISPLAY=:9 xdotool key Return
sleep 3
DISPLAY=:9 scrot -o "$OUT/shot-written.png"
DISPLAY=:9 xdotool mousemove 836 903 click 1 # Commit all changes
sleep 2
DISPLAY=:9 xdotool type --delay 20 'ui-session commit'
DISPLAY=:9 xdotool mousemove 1116 902 click 1 # confirm commit
sleep 4
DISPLAY=:9 scrot -o "$OUT/shot-committed.png"

cleanup
trap - EXIT INT TERM

# --- 4. finalize ----------------------------------------------------------
node "$HERE/finalize_trace.js" "$TRACE" "$OUT/fixtures"
echo "recording written: $OUT"
echo "move state/ + fixtures/ into scripts/parity/ui_session/ to make it the committed fixture"
