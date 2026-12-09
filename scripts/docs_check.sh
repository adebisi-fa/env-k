#!/usr/bin/env bash
# docs_check.sh — run the documented CLI examples against the Go binary.
#
# Scope: every `envk ...` / `envkey ...` line in fenced ```bash blocks of
# README.md and docs/cli-migration.md, plus the documented text-mode
# `envs commit` behavior. Inline examples (the README notable-commands table)
# and the CLI engineering README are not executed; the skips below say so.
#
# Each extracted line runs with a throwaway sandbox HOME against the parity
# sandbox API (scripts/parity). The DB starts from the committed seed snapshot
# and the snapshot is restored on exit, so writes are reverted and no live
# account or real ~/.config/envkey is touched.
#
# Not executed (printed with a reason): the install one-liner (no cli-v*
# release is published yet) and developer build/test/release commands, which
# are covered by the go build here and the parity/release gates.
#
# Usage: scripts/docs_check.sh
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$HERE/.." && pwd)
CLI_DIR="$ROOT/public/app/client/cli"
TS_CLI="$ROOT/public/app/client/cli-ts/build/envkey-cli.js"
TS_CORE="$ROOT/public/app/client/cli-ts/build/envkey-core.js"
WORKER="$ROOT/public/app/core/build/worker.js"
SEED="$ROOT/scripts/parity/.state/seed.json"
SNAPSHOT="$ROOT/scripts/parity/.state/seed.sql"
CA_ROOT=${CAROOT:-$HOME/.local/share/mkcert}

die() {
  echo "docs_check: $*" >&2
  exit 1
}

# This host's `go` on PATH fails when GOROOT points at a missing brew tree.
GO_BIN=${GO:-}
if [ -z "$GO_BIN" ]; then
  if command -v go >/dev/null 2>&1; then
    GO_BIN=go
  else
    GO_BIN="$HOME/.local/go/bin/go"
  fi
fi
if ! "$GO_BIN" version >/dev/null 2>&1 && [ -d "$HOME/.local/go" ]; then
  export GOROOT="$HOME/.local/go"
fi
"$GO_BIN" version >/dev/null 2>&1 || die "Go toolchain not usable; set GO or GOROOT"

[ -f "$CA_ROOT/rootCA.pem" ] || die "no mkcert CA at $CA_ROOT/rootCA.pem; run scripts/parity/up.sh prerequisites or set CAROOT"
[ -f "$SNAPSHOT" ] || die "no seed snapshot at $SNAPSHOT; run scripts/parity/setup.sh once"

if curl -fsS --max-time 1 http://localhost:19049/alive >/dev/null 2>&1; then
  die "a core process is already running on 19049; stop it first (docs_check manages its own)"
fi

echo "building the Go binary"
(cd "$CLI_DIR" && CGO_ENABLED=0 "$GO_BIN" build -o "$CLI_DIR/envk" .)

# The docs site serves the docker bundle as committed bytes; regenerate and
# compare so a deploy/ change without a sync fails here, not on the live site.
echo "checking the served docker bundle is in sync with deploy/docker"
_b=$(mktemp -d); trap 'rm -rf "$_b"' EXIT
"$HERE/sync_docker_bundle.sh" "$_b" >/dev/null
cmp -s "$_b/envk-docker_latest.tar.gz" "$ROOT/docs-site/public/docker/envk-docker_latest.tar.gz" \
  || die "docs-site/public/docker/envk-docker_latest.tar.gz is stale; run scripts/sync_docker_bundle.sh"
cmp -s "$_b/build.sh" "$ROOT/docs-site/public/docker/build.sh" \
  || die "docs-site/public/docker/build.sh is stale; run scripts/sync_docker_bundle.sh"

echo "bringing up the parity stack"
"$HERE/parity/up.sh" >/dev/null
docker exec -i envkey_community_mysql8 mysql envkey_development_community \
  < "$SNAPSHOT"

if [ ! -f "$TS_CLI" ] || [ ! -f "$TS_CORE" ]; then
  echo "building the frozen TS oracle (parity setup only; it is not shipped)"
  (cd "$ROOT/public/app/client/cli-ts" &&
    NODE_OPTIONS=--openssl-legacy-provider \
      "$ROOT/node_modules/.bin/webpack" --config webpack.cli.ts >/dev/null)
fi
[ -f "$WORKER" ] || die "missing $WORKER; run scripts/parity/setup.sh"

SANDBOX=$(mktemp -d "${TMPDIR:-/tmp}/envk-docs-check.XXXXXX")
mkdir -p "$SANDBOX/bin" "$SANDBOX/home" "$SANDBOX/app-dir"
ln -s "$CLI_DIR/envk" "$SANDBOX/bin/envk"
ln -s "$CLI_DIR/envk" "$SANDBOX/bin/envkey"

# Sandbox before any EnvKey command: no real HOME/XDG/keyring is reachable.
export HOME="$SANDBOX/home"
unset XDG_CONFIG_HOME
export PATH="$SANDBOX/bin:$PATH"
export DBUS_SESSION_BUS_ADDRESS="unix:path=$SANDBOX/no-bus"
export SSL_CERT_FILE="$CA_ROOT/rootCA.pem"
export NODE_EXTRA_CA_CERTS="$CA_ROOT/rootCA.pem"
export ENVKEY_CLOUD_PROD_HOST=localdev-community.envkey.com:2999
export WORKER_PATH="$WORKER"
export NO_TTY=1 TERM=dumb NO_COLOR=1 COLUMNS=100 SHELL=/bin/bash

TS_CORE_PID=""
cleanup() {
  envk core stop >/dev/null 2>&1 || true
  if [ -n "$TS_CORE_PID" ]; then
    kill "$TS_CORE_PID" >/dev/null 2>&1 || true
  fi
  docker exec -i envkey_community_mysql8 mysql envkey_development_community \
    < "$SNAPSHOT" >/dev/null 2>&1 || true
  rm -rf "$SANDBOX"
}
trap cleanup EXIT

# Parity setup: the TS oracle registers the sandbox device and creates the
# quickstart app. These are not documented examples and are not compared.
echo "sandbox setup: starting the frozen TS oracle"
node "$TS_CORE" >"$SANDBOX/ts-core.log" 2>&1 &
TS_CORE_PID=$!
for _ in $(seq 1 60); do
  if curl -fsS --max-time 1 http://localhost:19049/alive >/dev/null 2>&1; then
    break
  fi
  sleep 0.5
done
if ! curl -fsS --max-time 1 http://localhost:19049/alive >/dev/null 2>&1; then
  cat "$SANDBOX/ts-core.log" >&2
  die "the TS oracle core did not come up"
fi

INVITE_TOKEN=$(node -p "require('$SEED').inviteToken")
ENCRYPTION_TOKEN=$(node -p "require('$SEED').encryptionToken")
if ! node "$TS_CLI" accounts accept-invite \
  --invite-token "$INVITE_TOKEN" \
  --encryption-token "$ENCRYPTION_TOKEN" \
  --name docs-device >"$SANDBOX/setup.log" 2>&1; then
  cat "$SANDBOX/setup.log" >&2
  die "accept-invite setup failed"
fi
if ! node "$TS_CLI" apps create my-app --dir "$SANDBOX/app-dir" --json \
  >>"$SANDBOX/setup.log" 2>&1; then
  cat "$SANDBOX/setup.log" >&2
  die "apps create my-app setup failed"
fi
# A new app has no environment keys until its first commit; the TS oracle
# creates them (the Go core only follows an existing key graph).
if ! node "$TS_CLI" envs set my-app development BOOTSTRAP=1 \
  >>"$SANDBOX/setup.log" 2>&1 ||
  ! node "$TS_CLI" envs commit my-app development \
    --message "sandbox seed" --json >>"$SANDBOX/setup.log" 2>&1; then
  cat "$SANDBOX/setup.log" >&2
  die "seeding my-app's first commit failed"
fi
node "$TS_CLI" core stop >/dev/null 2>&1 || true
kill "$TS_CORE_PID" >/dev/null 2>&1 || true
TS_CORE_PID=""
echo "sandbox setup: device registered, my-app created"

# Skips: documented commands that cannot run here, with reasons.
echo
echo "Skipped documented commands:"
echo "  - curl -fsSL https://env-k.dev/cli/install.sh | bash"
echo "    reason: installs to the host outside the sandbox; the release workflows' tag-vs-binary gate proves the published bytes"
grep -Fq 'curl -fsSL https://env-k.dev/cli/install.sh | bash' "$ROOT/README.md" \
  || die "the README install command changed; update docs_check.sh"
echo "  - \$ envkey-source -- any-shell-command"
echo "    reason: envkey-source is a separate tool (unchanged) and not part of this CLI"
echo "  - minisign -V / tar -xzf / ./envk --version in docs/cli-migration.md"
echo "    reason: needs a downloaded signed release artifact; none is published yet"
echo "  - inline \`envk\` examples in README.md's notable-commands table"
echo "    reason: docs_check executes fenced bash-block examples plus the dedicated text-mode commit check; this table is neither"
echo "  - developer build/test/release commands in public/app/client/cli/README.md"
echo "    reason: host tooling, not CLI examples; go build runs here and the parity/release gates cover the rest"

# Extract documented examples in document order. Only lines that start with
# `envk ` or `envkey ` inside ```bash blocks are executed; prose is ignored.
mapfile -t COMMANDS < <(
  for doc in "$ROOT/README.md" "$ROOT/docs/cli-migration.md"; do
    awk '
      /^```bash[[:space:]]*$/ { inblock = 1; next }
      /^```[[:space:]]*$/ { inblock = 0; next }
      inblock && /^envk( |$)/ { print }
      inblock && /^envkey( |$)/ { print }
    ' "$doc"
  done
)
[ "${#COMMANDS[@]}" -gt 0 ] || die "no documented commands found"

PASSES=0
FAILS=0
for cmd in "${COMMANDS[@]}"; do
  printf '\n$ %s\n' "$cmd"
  code=0
  bash -c "$cmd" >"$SANDBOX/command.log" 2>&1 || code=$?
  cat "$SANDBOX/command.log"
  if [ "$code" -eq 0 ]; then
    echo "PASS (exit 0)"
    PASSES=$((PASSES + 1))
  else
    echo "FAIL (exit $code)"
    FAILS=$((FAILS + 1))
  fi
done

# README documents that this release is non-interactive: text-mode
# `envs commit` prints the pending changes and exits 1 (no prompt). Assert it.
echo
echo "checking documented non-interactive commit behavior (text mode)"
TEXT_MODE=fail
if envk core start >/dev/null 2>&1 &&
  envk envs set my-app development DOCS_TEXT_MODE=1 >/dev/null 2>&1; then
  code=0
  printf '\n$ %s\n' 'envk envs commit my-app development --message "text mode"'
  envk envs commit my-app development --message "text mode" \
    >"$SANDBOX/text-mode.out" 2>"$SANDBOX/text-mode.err" || code=$?
  cat "$SANDBOX/text-mode.out" "$SANDBOX/text-mode.err"
  if [ "$code" -eq 1 ] &&
    grep -Fq "Updates pending for" "$SANDBOX/text-mode.out" &&
    grep -Fq "Missing required arguments or flags" "$SANDBOX/text-mode.err"; then
    echo "PASS (exit 1, pending changes printed, no prompt)"
    TEXT_MODE=pass
  else
    echo "FAIL (expected exit 1 + pending output + no-prompt error; got exit $code)"
  fi
else
  echo "FAIL (could not stage the text-mode check)"
fi

echo
echo "docs_check: $PASSES documented commands passed, $FAILS failed; text-mode commit behavior: $TEXT_MODE"
[ "$FAILS" -eq 0 ] && [ "$TEXT_MODE" = pass ]
