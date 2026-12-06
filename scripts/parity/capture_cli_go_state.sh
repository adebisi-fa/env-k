#!/usr/bin/env bash
# envk parity harness — capture a TS-CLI-created device state snapshot as the
# cli-go state-compat fixture (task 3.1).
#
# Runs the frozen TS CLI 2.5.0 in the same throwaway sandbox as capture.sh,
# signs the sandbox device into the seeded org, and copies the two files the Go
# CLI must read:
#
#   envkey-file-store.json        conf file store (encrypted local-state)
#   envkey-keystore-fallback.json conf fallback device key (Linux key_store path)
#
# Also records the TS CLI's own `accounts list --json` view (non-secret
# identity fields only: userId/orgId/orgName/hostUrl) as expected.json.
#
# All data is synthetic parity data (local community API + seeded identities).
# The real user ~/.config/envkey and keyring are never mounted or read.
#
# usage: capture_cli_go_state.sh [OUT_DIR]
#        default OUT_DIR = public/app/client/cli-go/testdata/state
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PUBLIC=$(cd "$HERE/../../public" && pwd)
OUT=${1:-$PUBLIC/app/client/cli-go/testdata/state}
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

CLI_BUILD="$PUBLIC/app/client/cli/build"
[ -f "$CLI_BUILD/envkey-cli.js" ] || {
  echo "missing $CLI_BUILD/envkey-cli.js; run capture.sh once to build it" >&2
  exit 1
}

docker rm -f envkey-cli-go-state >/dev/null 2>&1 || true
cleanup() {
  docker exec envkey-cli-go-state chown -R "$(id -u):$(id -g)" /out >/dev/null 2>&1 || true
  docker rm -f envkey-cli-go-state >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker run -d --name envkey-cli-go-state --hostname envkey-parity \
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
  -e NO_TTY=1 -e TERM=dumb -e NO_COLOR=1 -e COLUMNS=100 -e SHELL=/bin/bash \
  node:24 sleep 3600 >/dev/null

# Sandbox core process: fresh HOME -> fresh device key + file store.
docker exec -d envkey-cli-go-state sh -c 'node /cli/envkey-core.js >/tmp/core.log 2>&1'
docker exec envkey-cli-go-state node -e '
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  (async () => {
    for (let i = 0; i < 60; i++) {
      try {
        const res = await fetch("http://localhost:19049/alive");
        if (res.ok) { console.log("core alive:", await res.text()); return; }
      } catch {}
      await sleep(1000);
    }
    console.error("core process did not come up");
    process.exit(1);
  })();
'

SEED_LINE=$(node -p '
  const seed = require(process.argv[1]);
  seed.inviteToken + " " + seed.encryptionToken
' "$HERE/.state/seed.json")
read -r INVITE ENC <<< "$SEED_LINE"

docker exec envkey-cli-go-state node /cli/envkey-cli.js \
  accounts accept-invite \
  --invite-token "$INVITE" \
  --encryption-token "$ENC" \
  --name parity-device

# The TS CLI's own view of the identity it just registered (no secrets).
docker exec envkey-cli-go-state node /cli/envkey-cli.js \
  accounts list --json > "$OUT/expected.json"

docker cp envkey-cli-go-state:/sandbox/.config/envkey/envkey-file-store.json \
  "$OUT/envkey-file-store.json"
docker cp envkey-cli-go-state:/sandbox/.config/envkey/envkey-keystore-fallback.json \
  "$OUT/envkey-keystore-fallback.json"

# Keep only non-secret identity fields in the provenance file.
node -e '
  const fs = require("fs");
  const p = process.argv[1];
  const j = JSON.parse(fs.readFileSync(p, "utf8"));
  fs.writeFileSync(p, JSON.stringify(j, null, 2) + "\n");
' "$OUT/expected.json"

echo "state snapshot written to $OUT"
ls -l "$OUT"
