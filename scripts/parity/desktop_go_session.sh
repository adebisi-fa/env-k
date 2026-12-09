#!/usr/bin/env bash
# Task 4.3 acceptance: run the real Tauri desktop app with the Go CLI as its
# only sidecar, in a sandbox HOME, and drive a full session:
#   sign-in/bootstrap -> select app/env -> read vars -> edit a var -> commit
#   -> observe the result; then a second-client write proves the WS push
#   updates the open UI without a manual refresh.
#
# Safety rules (task 4.2 incident-informed; do not weaken):
#   - sandbox HOME under /tmp/opencode only; the real ~/.config/envkey is
#     hashed before/after, never written;
#   - refuse to start if 19047/19048/19049 are busy;
#   - the app is killed BEFORE the core in every cleanup path (a live app with
#     a dead core respawns the sidecar — the incident's root cause);
#   - the sidecar is restored and no listeners may remain;
#   - the real TS CLI is not on the session's candidate path and no TS CLI is
#     started; the app sees only the Go binary (as `envkey` in the sandbox
#     candidate dir).
#
# usage: scripts/parity/desktop_go_session.sh [OUT_DIR]
#
# Preconditions: parity stack up (scripts/parity/up.sh + setup.sh), mkcert CA,
# node 24 + ws, Xvfb + xdotool + scrot, a debug Tauri build newer than
# src-tauri/src/core_proc.rs.
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
OUT=${1:-"/tmp/opencode/envk-desktop-go-$(date +%Y%m%d-%H%M%S)"}
CA=${CAROOT:-$HOME/.local/share/mkcert}/rootCA.pem
GO=${GO:-/home/adebisi-fa/.local/go/bin/go}
export GOROOT=/home/adebisi-fa/.local/go
export PATH="$(dirname "$GO"):$PATH"
APP="$REPO/src-tauri/target/debug/envk"
SIDECAR="$REPO/src-tauri/target/debug/envk-cli"
SIDECAR_BAK="$OUT/envk-cli.ts.bak"
HOME_DIR="$OUT/home"
CONFIG_DIR="$HOME_DIR/.config/envkey"
DISPLAY_NUM=${ENVK_SESSION_DISPLAY:-:19}

CORE_PID=""
APP_PID=""
PROBE_PID=""
XVFB_PID=""
FRONTEND_PID=""
STARTED_XVFB=0
MOVED_TS=()
CLEANED=0

say() { printf '%s\n' "$*" | tee -a "$OUT/session.log"; }

# --- preflight -------------------------------------------------------------
case "$(realpath -m "$OUT")" in
  /tmp/opencode/*) ;;
  *) echo "refusing OUT outside /tmp/opencode: $OUT" >&2; exit 1 ;;
esac
[ -f "$REPO/scripts/parity/.state/seed.json" ] || {
  echo "run scripts/parity/setup.sh first" >&2; exit 1
}
[ -f "$CA" ] || { echo "missing mkcert CA: $CA" >&2; exit 1; }
[ -x "$APP" ] || { echo "missing debug app: $APP" >&2; exit 1; }
[ -f "$SIDECAR" ] || { echo "missing debug sidecar: $SIDECAR" >&2; exit 1; }
# The app must include the HOME-preserving spawn (task 4.3). A stale debug
# binary would silently pass the session with the 4.1 passwd fallback.
[ "$APP" -nt "$REPO/src-tauri/src/core_proc.rs" ] || {
  echo "$APP is older than core_proc.rs — rebuild: (cd src-tauri && cargo build)" >&2
  exit 1
}

mkdir -p "$OUT" "$OUT/bin" "$HOME_DIR"
OUT=$(cd "$OUT" && pwd)
SIDECAR_BAK="$OUT/envk-cli.ts.bak"

# The debug app's devUrl is 127.0.0.1:1430 (src-tauri/frontend-dist). Serve it
# here if nothing already is, so the session is self-contained; cleanup stops
# only a server this script started.
if curl -fsS --max-time 1 http://127.0.0.1:1430/ >/dev/null 2>&1; then
  echo "using the UI server already on 127.0.0.1:1430"
else
  python3 -m http.server 1430 --bind 127.0.0.1 \
    --directory "$REPO/src-tauri/frontend-dist" > "$OUT/frontend.log" 2>&1 &
  FRONTEND_PID=$!
  for _ in $(seq 1 30); do
    curl -fsS --max-time 1 http://127.0.0.1:1430/ >/dev/null 2>&1 && break
    sleep 0.1
  done
  curl -fsS --max-time 1 http://127.0.0.1:1430/ >/dev/null 2>&1 || {
    echo "could not start the UI server on 127.0.0.1:1430" >&2
    exit 1
  }
  echo "started UI server on 127.0.0.1:1430 (pid $FRONTEND_PID)"
fi

assert_ports_free() {
  if ss -ltn 2>/dev/null | awk 'NR > 1 {print $4}' \
      | grep -Eq ':(19047|19048|19049)$'; then
    echo "refusing to start: core ports 19047/19048/19049 are busy" >&2
    exit 1
  fi
}

real_config_hashes() {
  for f in "$HOME/.config/envkey/envkey-keystore-fallback.json" \
           "$HOME/.config/envkey/envkey-file-store.json"; do
    if [ -f "$f" ]; then sha256sum "$f"; else echo "MISSING $f"; fi
  done
}

cleanup() {
  local rc=$?
  # INT/TERM handlers call exit, which would also run the EXIT trap; only the
  # first pass may touch processes/hashes.
  if [ "$CLEANED" = 1 ]; then
    return "$rc"
  fi
  CLEANED=1
  set +e
  # 1. App first: a live app with a dead core respawns the sidecar with a
  #    fresh environment (the task 4.2 incident).
  if [ -n "$APP_PID" ]; then
    kill "$APP_PID" 2>/dev/null
    for _ in $(seq 1 50); do
      kill -0 "$APP_PID" 2>/dev/null || break
      sleep 0.1
    done
    kill -9 "$APP_PID" 2>/dev/null
    wait "$APP_PID" 2>/dev/null
    APP_PID=""
  fi
  # 2. The core the app started (and any detached leftover).
  if curl -fsS --max-time 2 http://127.0.0.1:19047/stop >/dev/null 2>&1; then
    for _ in $(seq 1 70); do
      curl -fsS --max-time 1 http://127.0.0.1:19049/alive >/dev/null 2>&1 || break
      sleep 0.1
    done
  fi
  pkill -f "$SIDECAR core serve" 2>/dev/null
  # 3. Session helpers and the UI server this script started.
  [ -n "$PROBE_PID" ] && kill "$PROBE_PID" 2>/dev/null
  if [ -n "$FRONTEND_PID" ]; then
    kill "$FRONTEND_PID" 2>/dev/null
    wait "$FRONTEND_PID" 2>/dev/null
    FRONTEND_PID=""
  fi
  # 4. Xvfb only if this script started it.
  if [ "$STARTED_XVFB" = 1 ] && [ -n "$XVFB_PID" ]; then
    kill "$XVFB_PID" 2>/dev/null
    wait "$XVFB_PID" 2>/dev/null
  fi
  # 5. Restore the TS sidecar artifact (never leave the repo pointed at the
  #    ephemeral Go build) and any TS CLI bundle moved aside for the session.
  if [ -f "$SIDECAR_BAK" ]; then
    cp "$SIDECAR_BAK" "$SIDECAR" && chmod 755 "$SIDECAR"
  fi
  for f in "${MOVED_TS[@]:-}"; do
    [ -n "$f" ] && [ -f "$f.task43-disabled" ] && mv "$f.task43-disabled" "$f"
  done
  if ss -ltn 2>/dev/null | awk 'NR > 1 {print $4}' \
      | grep -Eq ':(19047|19048|19049)$'; then
    echo "WARNING: listeners remain on 19047/19048/19049" >&2
    rc=1
  fi
  real_config_hashes > "$OUT/real-config-after.sha256"
  if ! diff -q "$OUT/real-config-before.sha256" "$OUT/real-config-after.sha256" >/dev/null 2>&1; then
    echo "WARNING: real ~/.config/envkey hashes changed" >&2
    rc=1
  fi
  say "cleanup done (exit $rc)"
  exit "$rc"
}
trap cleanup EXIT INT TERM

say "== task 4.3 desktop Go-sidecar session =="
say "out: $OUT"
say "app: $APP"
say "sandbox HOME: $HOME_DIR"

assert_ports_free
real_config_hashes > "$OUT/real-config-before.sha256"
say "real config hashes captured (before)"

# --- API state + device state ---------------------------------------------
# Same committed post-invite DB snapshot and synthetic device state as the
# task 4.2 replay: the session starts signed in, so no CLI sign-in command is
# needed (Go does not port accept-invite/sign-in; fresh-device bootstrap stays
# out of scope, documented in the report).
node -e '
const { restoreDbSnapshot, prepareHome } = require(process.argv[1]);
(async () => {
  await restoreDbSnapshot();
  prepareHome(process.argv[2]);
})().catch((err) => { console.error(err.stack || err.message); process.exit(1); });
' "$HERE/ui_session/lib/replay_core.js" "$HOME_DIR" | tee "$OUT/prepare.log"

# --- build + swap the sidecar ---------------------------------------------
say "building Go CLI (CGO-free)"
(cd "$REPO/public/app/client/cli" && CGO_ENABLED=0 "$GO" build -trimpath -o "$OUT/envk" .)
sha256sum "$OUT/envk" "$SIDECAR" | tee "$OUT/binaries-before.sha256"
file "$OUT/envk" > "$OUT/go-binary.txt"
cp "$SIDECAR" "$SIDECAR_BAK"
cp "$OUT/envk" "$SIDECAR"
chmod 755 "$SIDECAR"
# The app's startup CLI check (debug builds) must see only Go tools: symlink
# the Go binary as `envkey` in a private candidate dir, so it never inspects
# the real /usr/local/bin/envkey or installs the bundled TS sidecar.
ln -sf "$OUT/envk" "$OUT/bin/envkey"
if [ -x "$REPO/src-tauri/target/debug/envkey-source" ]; then
  ln -sf "$REPO/src-tauri/target/debug/envkey-source" "$OUT/bin/envkey-source"
fi
file "$SIDECAR" | tee "$OUT/sidecar-go.txt"
say "sidecar swapped to the Go build"

# Move the TS CLI/core bundles out of the picture for the session (restored in
# cleanup). Nothing in the desktop path loads them; this makes the "Go is the
# only CLI" claim checkable on disk instead of assumed.
for f in "$REPO/public/app/client/cli-ts/build/envkey-cli.js" \
         "$REPO/public/app/client/cli-ts/build/envkey-core.js"; do
  if [ -f "$f" ]; then
    mv "$f" "$f.task43-disabled"
    MOVED_TS+=("$f")
  fi
done
say "TS CLI/core bundles disabled for the session (${#MOVED_TS[@]} files)"

# --- display + app ---------------------------------------------------------
if [ -e "/tmp/.X11-unix/X${DISPLAY_NUM#:}" ]; then
  echo "display $DISPLAY_NUM already in use; set ENVK_SESSION_DISPLAY" >&2
  exit 1
fi
Xvfb "$DISPLAY_NUM" -screen 0 1440x1000x24 > "$OUT/xvfb.log" 2>&1 &
XVFB_PID=$!
STARTED_XVFB=1
sleep 1

DISPLAY="$DISPLAY_NUM" HOME="$HOME_DIR" XDG_CONFIG_HOME="$HOME_DIR/.config" \
  XDG_DATA_HOME="$HOME_DIR/.local/share" SSL_CERT_FILE="$CA" \
  ENVK_CANDIDATE_DIRS="$OUT/bin" NO_AT_BRIDGE=1 \
  WEBKIT_DISABLE_DMABUF_RENDERER=1 WEBKIT_DISABLE_COMPOSITING_MODE=1 \
  GDK_BACKEND=x11 \
  "$APP" > "$OUT/app.log" 2>&1 &
APP_PID=$!
say "app started pid $APP_PID"

wait_alive() {
  for _ in $(seq 1 120); do
    if curl -fsS --max-time 1 http://127.0.0.1:19049/alive >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.5
  done
  echo "core process did not become alive" >&2
  return 1
}
wait_alive
say "core alive"

# The detached core process argv is `<sidecar> core serve`.
CORE_PID=$(pgrep -f "$SIDECAR core serve" | head -1 || true)
if [ -z "$CORE_PID" ]; then
  echo "could not find the sidecar-spawned core process" >&2
  exit 1
fi
readlink "/proc/$CORE_PID/exe" > "$OUT/core-exe.txt"
tr '\0' '\n' < "/proc/$CORE_PID/environ" \
  | grep -E '^(HOME|XDG_CONFIG_HOME|XDG_DATA_HOME|SSL_CERT_FILE|LOG_REQUESTS)=' \
  > "$OUT/core-environ.txt" || true
cat "$OUT/core-environ.txt" | tee -a "$OUT/session.log"
grep -qx "HOME=$HOME_DIR" "$OUT/core-environ.txt" || {
  echo "core process did not receive the sandbox HOME" >&2
  exit 1
}
say "HOME preservation proven for the sidecar-spawned core"

# --- UI session ------------------------------------------------------------
shot() { DISPLAY="$DISPLAY_NUM" scrot -o "$OUT/$1"; }
say "waiting for UI bootstrap"
sleep 15
shot "shot-1-bootstrap.png"

# Same window geometry/coordinates as the task 4.2 recording (1440x1000).
DISPLAY="$DISPLAY_NUM" xdotool mousemove 1009 198 click 1 # Staging tab
sleep 2
# Show values (the default view masks them) so the read/write evidence is
# visible rather than dots. Toggles the header eye control.
DISPLAY="$DISPLAY_NUM" xdotool mousemove 526 197 click 1
DISPLAY="$DISPLAY_NUM" xdotool mousemove 700 500
sleep 1
shot "shot-2-read-vars.png"

DISPLAY="$DISPLAY_NUM" xdotool mousemove 1009 321 click 1 # PARITY_KEY3 Staging value
sleep 1
DISPLAY="$DISPLAY_NUM" xdotool key ctrl+a
DISPLAY="$DISPLAY_NUM" xdotool type --delay 20 'parity-value-3-staging-go'
DISPLAY="$DISPLAY_NUM" xdotool key Return
sleep 3
shot "shot-3-edited.png"
# The pending footer is only visible after the edit; coordinates are the
# 1440x1000 window's footer (task 4.3 build).
DISPLAY="$DISPLAY_NUM" xdotool mousemove 913 866 click 1 # Commit all changes
sleep 2
DISPLAY="$DISPLAY_NUM" xdotool type --delay 20 'ui-session commit go'
DISPLAY="$DISPLAY_NUM" xdotool mousemove 1272 866 click 1 # confirm commit
sleep 6
shot "shot-4-committed.png"
grep -q '"data":"envkey/client/UPDATE_ENTRY_VAL"' "$OUT/app.log" || {
  echo "the UI did not dispatch UPDATE_ENTRY_VAL" >&2
  exit 1
}
grep -q '"data":"envkey/client/COMMIT_ENVS"' "$OUT/app.log" || {
  echo "the UI did not dispatch COMMIT_ENVS" >&2
  exit 1
}
say "UI edit + commit dispatched to the Go core"

# --- second-client change -> WS push (no manual refresh) -------------------
WS_APPLIES_BEFORE=$(grep -c "socket message diffs" "$OUT/app.log" || true)
node "$HERE/ui_session/desktop_ws.js" --home "$HOME_DIR" \
  --probe-out "$OUT/ws-frames.jsonl" --seconds 18 \
  > "$OUT/ws-probe.log" 2>&1 &
PROBE_PID=$!
sleep 2
node "$HERE/ui_session/desktop_ws.js" --home "$HOME_DIR" \
  > "$OUT/ws-change.log" 2>&1
sleep 4
shot "shot-5-ws-push.png"
wait "$PROBE_PID" 2>/dev/null || true
PROBE_PID=""

grep -q '"type":"diffs"' "$OUT/ws-frames.jsonl" || {
  echo "no diffs frame reached the WS probe" >&2
  exit 1
}
grep -q '"hasEnvs":true' "$OUT/ws-frames.jsonl" || {
  echo "WS diffs did not carry environment state" >&2
  exit 1
}
grep -F "received" "$OUT/app.log" | grep -F "socket message diffs" \
  > "$OUT/app-ws-apply.txt" || true
grep -F "applied socket message diffs" "$OUT/app.log" \
  >> "$OUT/app-ws-apply.txt" || true
[ "$(wc -l < "$OUT/app-ws-apply.txt")" -ge 2 ] || {
  echo "the UI did not log applying a WS diffs push" >&2
  exit 1
}
WS_APPLIES_AFTER=$(grep -c "socket message diffs" "$OUT/app.log" || true)
[ "$WS_APPLIES_AFTER" -gt "$WS_APPLIES_BEFORE" ] || {
  echo "no new WS diffs were applied during the external change" >&2
  exit 1
}
say "WS push delivered env diffs; the open UI applied them without a refresh"

# --- evidence checks -------------------------------------------------------
grep -F "spawning sidecar" "$OUT/app.log" | tee "$OUT/app-sidecar-lines.txt"
grep -F "core process alive" "$OUT/app.log" | tee -a "$OUT/app-sidecar-lines.txt"
grep -F "user agent set" "$OUT/app.log" | tee -a "$OUT/app-sidecar-lines.txt"

if pgrep -af "envkey-cli\.js|envkey-core\.js" | grep -v pgrep >/dev/null; then
  echo "a TS CLI/core process was running during the session" >&2
  pgrep -af "envkey-cli\.js|envkey-core\.js" >&2
  exit 1
fi
for f in "$REPO/public/app/client/cli-ts/build/envkey-cli.js" \
         "$REPO/public/app/client/cli-ts/build/envkey-core.js"; do
  if [ -e "$f" ]; then
    echo "TS CLI/core bundle still on disk during the session: $f" >&2
    exit 1
  fi
done
say "no TS CLI/core process ran and no TS CLI bundle was on disk"

{
  echo "== app log =="
  cat "$OUT/app.log"
  echo "== core log =="
  grep -E '(GET|POST) /' "$HOME_DIR/.envkey/logs/core.log" 2>/dev/null || true
} > "$OUT/session-requests.log"

say "session complete"
