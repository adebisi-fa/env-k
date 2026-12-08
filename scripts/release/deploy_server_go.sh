#!/usr/bin/env bash
# Install a verified envk-server artifact (change server-go-port, 12.2).
#
#   scripts/release/deploy_server_go.sh <artifact.tar.gz> [install-dir]
#
# Verifies the .minisig next to the artifact against minisign-server.pub,
# extracts the tarball and installs the `envk-server` binary, runs `migrate`,
# and (START=1) starts it and waits for /health.
# ALLOW_UNSIGNED=1 is a development escape hatch; production must leave it unset.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
ARTIFACT="${1:?usage: deploy_server_go.sh <artifact> [install-dir]}"
INSTALL_DIR="${2:-/opt/envk-server}"
BIN_NAME="${BIN_NAME:-envk-server}"
if [ -n "${MINISIGN_PUBKEY:-}" ]; then
  PUBKEY="$MINISIGN_PUBKEY"
elif [ -s "$ROOT/minisign-server.pub" ]; then
  PUBKEY="$(sed -n '2p' "$ROOT/minisign-server.pub")"
else
  echo "error: $ROOT/minisign-server.pub missing; set MINISIGN_PUBKEY" >&2
  exit 1
fi
PORT="${PORT:-3000}"
SOCKET_PORT="${SOCKET_PORT:-3002}"

if [ "${ALLOW_UNSIGNED:-}" != "1" ]; then
  if [ ! -f "$ARTIFACT.minisig" ]; then
    echo "error: $ARTIFACT.minisig missing; refusing unsigned deploy" >&2
    exit 1
  fi
  minisign -Vm "$ARTIFACT" -P "$PUBKEY" >/dev/null
  echo "signature verified: $ARTIFACT"
else
  echo "WARNING: ALLOW_UNSIGNED=1, skipping signature verification" >&2
fi

mkdir -p "$INSTALL_DIR"
if [ "${ARTIFACT##*.}" = "gz" ]; then
  stage="$(mktemp -d)"
  trap 'rm -rf "$stage"' EXIT
  tar -xzf "$ARTIFACT" -C "$stage"
  install -m 0755 "$stage/$BIN_NAME" "$INSTALL_DIR/$BIN_NAME"
else
  # raw binary (pre-tarball artifacts or a local build)
  install -m 0755 "$ARTIFACT" "$INSTALL_DIR/$BIN_NAME"
fi
echo "installed $INSTALL_DIR/$BIN_NAME"

# schema first: greenfield/adopt/increments, serialized with GET_LOCK
"$INSTALL_DIR/$BIN_NAME" migrate
echo "migrations applied"

if [ "${START:-}" = "1" ]; then
  setsid "$INSTALL_DIR/$BIN_NAME" -port "$PORT" -socket-port "$SOCKET_PORT" \
    >"${LOG_FILE:-$INSTALL_DIR/server.log}" 2>&1 < /dev/null &
  pid=$!
  for _ in $(seq 1 30); do
    if curl -fsS "http://127.0.0.1:$PORT/health" 2>/dev/null | grep -q '"type":"success"' &&
       kill -0 "$pid" 2>/dev/null; then
      # another server may already answer on $PORT; the new process must still
      # be alive a moment later (a bind failure exits immediately)
      sleep 1
      if kill -0 "$pid" 2>/dev/null; then
        echo "started pid $pid (http :$PORT, socket :$SOCKET_PORT)"
        exit 0
      fi
    fi
    sleep 1
  done
  echo "error: server did not answer /health (or exited on start)" >&2
  kill "$pid" 2>/dev/null || true
  exit 1
fi
