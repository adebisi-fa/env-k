#!/usr/bin/env bash
# envk drop-in gate — a device registered by the frozen TS CLI must accept the
# Go CLI with no re-login and no re-registration.
#
# This is the release gate for the CLI port (task 6.3). It runs on Linux against
# the parity stack and the *signed release artifact* from the same build pipeline
# the curl installer serves:
#
#   1. throwaway container = the "machine"; fresh HOME=/sandbox
#   2. register the sandbox device with the frozen TS CLI 2.5.0 (accept-invite,
#      the same registration the parity corpus uses) and record its view
#   3. stop the TS core, snapshot the config dir hashes
#   4. install the Go CLI with the 5.3 installer (curl | bash) from a local
#      artifact mirror; the installer replaces the TS `envkey` on PATH
#   5. prove the Go CLI reads the TS state: whoami / accounts list / envs read
#      with the same account, org and device identity, no login/registration
#   6. prove a write (envs set + commit) and an independent read-back after a
#      core restart
#   7. assert the device keystore is byte-identical before/after, the file
#      store still reads with the TS reader (Go writes are TS-compatible), and
#      the real host config was never touched
#
# The container has its own network namespace, so the host's live core process
# on 19047/19049 is never involved. All identities are synthetic parity data.
#
# usage: dropin_gate.sh [options]
#
#   --artifact-dir DIR  use prebuilt signed artifacts in DIR
#                       (envk_<ver>_linux_amd64.tar.gz + .minisig; e.g. dist)
#   --key FILE          fork minisign secret key for a fresh build
#                       (default: $MINISIGN_SECRET_KEY_FILE, else
#                       ~/.minisign-envk/envk-fork.sec if present)
#   --out DIR           keep raw evidence in DIR (default: a temp dir)
#   --keep              keep the container after the run (debugging)
#   -h, --help          this help
#
# Without --artifact-dir the script builds a linux/amd64 artifact from the
# current checkout with scripts/release/build_cli_artifacts.sh, so the gate
# proves the code under test. CI has the signing key as a repository secret.
#
# Exit codes: 0 = gate passed, 1 = assertion/failure, 2 = bad invocation.
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
PUBLIC="$REPO/public"
CA_ROOT=${CAROOT:-$HOME/.local/share/mkcert}
MIRROR_PORT=18080
BASE_URL="http://127.0.0.1:$MIRROR_PORT"
CONTAINER=envkey-dropin-gate
DEVICE_NAME=dropin-device
GATE_KEY=DROPIN_GATE_KEY
GATE_VALUE=dropin-gate-value

ARTIFACT_DIR=${ENVK_GATE_ARTIFACT_DIR:-}
KEY=${MINISIGN_SECRET_KEY_FILE:-}
OUT=""
KEEP=0

usage() {
  sed -n '2,/^set -eu/p' "${BASH_SOURCE[0]}" | sed '$d; s/^# \{0,1\}//' >&2
}

die() { echo "dropin_gate: $*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --artifact-dir) ARTIFACT_DIR=${2:?--artifact-dir needs a directory}; shift 2 ;;
    --key)          KEY=${2:?--key needs a file}; shift 2 ;;
    --out)          OUT=${2:?--out needs a directory}; shift 2 ;;
    --keep)         KEEP=1; shift ;;
    -h|--help)      usage; exit 0 ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done

command -v docker >/dev/null || die "docker is required"
command -v node >/dev/null || die "node is required (parity stack prerequisite)"
[ -f "$HERE/.state/seed.sql" ] || die "no seed snapshot; run scripts/parity/setup.sh first"
[ -f "$HERE/.state/seed.json" ] || die "no seed state; run scripts/parity/setup.sh first"
[ -f "$CA_ROOT/rootCA.pem" ] || die "no mkcert CA at $CA_ROOT/rootCA.pem (set CAROOT)"

VERSION=$("$REPO/scripts/release/build_cli_artifacts.sh" --print-version)
[ -n "$VERSION" ] || die "cannot read the CLI version"
ARTIFACT="envk_${VERSION}_linux_amd64.tar.gz"

WORK=$(mktemp -d "${TMPDIR:-/tmp}/envk-dropin-gate.XXXXXX")
if [ -z "$OUT" ]; then
  OUT="$WORK/out"
fi
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
MIRROR="$WORK/mirror"
mkdir -p "$MIRROR/cli-v$VERSION"

cleanup() {
  local code=$?
  docker exec "$CONTAINER" chown -R "$(id -u):$(id -g)" /out >/dev/null 2>&1 || true
  if [ "$KEEP" -eq 1 ]; then
    echo "dropin_gate: kept container $CONTAINER (docker rm -f $CONTAINER when done)" >&2
  else
    docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  fi
  if [ "$code" -eq 0 ]; then
    echo "dropin_gate: raw evidence in $OUT"
  fi
  exit "$code"
}
trap cleanup EXIT

# --- signed artifact -------------------------------------------------------
if [ -z "$ARTIFACT_DIR" ]; then
  if [ -z "$KEY" ] && [ -f "$HOME/.minisign-envk/envk-fork.sec" ]; then
    KEY="$HOME/.minisign-envk/envk-fork.sec"
  fi
  [ -n "$KEY" ] && [ -f "$KEY" ] || die "no signed artifact dir and no fork signing key: pass --artifact-dir DIR or --key FILE (or set MINISIGN_SECRET_KEY_FILE)"
  command -v go >/dev/null || die "go is required to build the gate artifact"
  go env GOROOT >/dev/null 2>&1 || die "go cannot resolve GOROOT (host toolchain misconfigured)"
  echo "dropin_gate: building signed linux/amd64 artifact from the checkout"
  "$REPO/scripts/release/build_cli_artifacts.sh" \
    --target linux/amd64 --out "$WORK/artifacts" --key "$KEY" >"$OUT/build-artifact.log" 2>&1 ||
    { cat "$OUT/build-artifact.log" >&2; die "artifact build failed"; }
  ARTIFACT_DIR="$WORK/artifacts"
fi
[ -f "$ARTIFACT_DIR/$ARTIFACT" ] || die "missing $ARTIFACT_DIR/$ARTIFACT"
[ -f "$ARTIFACT_DIR/$ARTIFACT.minisig" ] || die "missing $ARTIFACT_DIR/$ARTIFACT.minisig (unsigned artifacts are refused by the installer)"
cp "$ARTIFACT_DIR/$ARTIFACT" "$ARTIFACT_DIR/$ARTIFACT.minisig" "$MIRROR/cli-v$VERSION/"
cp "$REPO/docs-site/public/cli/install.sh" "$MIRROR/install.sh"
printf '%s\n' "$VERSION" > "$MIRROR/cli-version.txt"
sha256sum "$MIRROR/cli-v$VERSION/$ARTIFACT" "$MIRROR/cli-v$VERSION/$ARTIFACT.minisig" >"$OUT/artifact.sha256"

# The oracle CLI bundle (same build the parity harness uses).
CLI_BUILD="$PUBLIC/app/client/cli-ts/build"
if [ ! -f "$CLI_BUILD/envkey-cli.js" ]; then
  (cd "$PUBLIC/app/client/cli-ts" &&
    NODE_OPTIONS=--openssl-legacy-provider \
    ../../../../node_modules/.bin/webpack --config webpack.cli.ts >/dev/null)
fi
[ -f "$CLI_BUILD/envkey-cli.js" ] || die "missing $CLI_BUILD/envkey-cli.js"
[ -f "$PUBLIC/app/core/build/worker.js" ] || die "missing public/app/core/build/worker.js (run scripts/parity/up.sh once)"

# Real host config must not change. Contents are never printed.
host_state() {
  local f
  for f in "$HOME/.config/envkey/envkey-keystore-fallback.json" \
           "$HOME/.config/envkey/envkey-file-store.json"; do
    if [ -e "$f" ]; then
      printf '%s  %s\n' "$(sha256sum "$f" | cut -d' ' -f1)" "$(basename "$f")"
    else
      printf 'absent  %s\n' "$(basename "$f")"
    fi
  done
}
host_state >"$OUT/host-state-before.txt"
HOST_BEFORE=$(cat "$OUT/host-state-before.txt")
host_core_alive() {
  curl -sf -o /dev/null --max-time 2 http://localhost:19047/alive 2>/dev/null && echo alive || echo absent
}
HOST_CORE_BEFORE=$(host_core_alive)

# --- fresh API state + sandbox --------------------------------------------
echo "dropin_gate: bringing up the parity stack and restoring the seed snapshot"
"$HERE/up.sh" >"$OUT/up.log" 2>&1 || { tail -20 "$OUT/up.log" >&2; die "parity stack bring-up failed"; }
docker exec -i envkey_community_mysql8 mysql envkey_development_community <"$HERE/.state/seed.sql"

docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
docker run -d --name "$CONTAINER" --hostname envkey-dropin \
  --add-host localdev-community.envkey.com:host-gateway \
  -v "$CLI_BUILD":/cli:ro \
  -v "$PUBLIC/app/core/build/worker.js":/worker/worker.js:ro \
  -v "$HERE/.state/seed.json":/seed.json:ro \
  -v "$CA_ROOT/rootCA.pem":/parity-ca.pem:ro \
  -v "$MIRROR":/mirror:ro \
  -v "$OUT":/out \
  -e HOME=/sandbox \
  -e WORKER_PATH=/worker/worker.js \
  -e ENVKEY_CLOUD_PROD_HOST=localdev-community.envkey.com:2999 \
  -e NODE_EXTRA_CA_CERTS=/parity-ca.pem \
  -e SSL_CERT_FILE=/parity-ca.pem \
  -e NO_TTY=1 -e TERM=dumb -e NO_COLOR=1 -e COLUMNS=100 -e SHELL=/bin/bash \
  -e NODE_NO_WARNINGS=1 \
  node:24 sleep 7200 >/dev/null

# The 5.3 installer verifies signatures, so minisign must exist before it runs.
# Same setup as the clean-machine installer proof (apt in the throwaway image).
echo "dropin_gate: installing minisign in the sandbox"
docker exec "$CONTAINER" sh -c 'apt-get update -qq && apt-get install -y -qq minisign' \
  >"$OUT/minisign-install.log" 2>&1 || { tail -20 "$OUT/minisign-install.log" >&2; die "could not install minisign in the sandbox"; }

wait_core_alive() {
  docker exec "$CONTAINER" node -e '
    const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
    (async () => {
      for (let i = 0; i < 90; i++) {
        try {
          const res = await fetch("http://localhost:19049/alive");
          if (res.ok) return;
        } catch {}
        await sleep(1000);
      }
      process.exit(1);
    })();
  '
}

wait_core_dead() {
  docker exec "$CONTAINER" node -e '
    const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
    (async () => {
      for (let i = 0; i < 40; i++) {
        let alive = false;
        for (const url of ["http://localhost:19049/alive", "http://localhost:19047/alive"]) {
          try {
            const res = await fetch(url);
            if (res.ok) alive = true;
          } catch {}
        }
        if (!alive) return;
        await sleep(250);
      }
      process.exit(1);
    })();
  '
}

# TS CLI on PATH, exactly as a machine registered by the old release would have
# it. The installer replaces this file with the envkey -> envk symlink later.
docker exec -i "$CONTAINER" sh -c 'mkdir -p /usr/local/bin && cat >/usr/local/bin/envkey && chmod 0755 /usr/local/bin/envkey' <<'WRAPPER'
#!/bin/sh
exec node /cli/envkey-cli.js "$@"
WRAPPER

echo "dropin_gate: starting the TS core and registering the sandbox device with the TS CLI"
docker exec -d "$CONTAINER" sh -c 'node /cli/envkey-core.js >/tmp/ts-core.log 2>&1'
wait_core_alive || die "TS core did not come up"

# Seed tokens stay inside the container flow; they are never echoed.
read -r INVITE ENC <<<"$(docker exec "$CONTAINER" node -p 'const s=require("/seed.json"); s.inviteToken+" "+s.encryptionToken')"
docker exec "$CONTAINER" envkey accounts accept-invite \
  --invite-token "$INVITE" --encryption-token "$ENC" --name "$DEVICE_NAME" \
  >"$OUT/ts-accept-invite.log" 2>&1 || { tail -20 "$OUT/ts-accept-invite.log" >&2; die "TS accept-invite failed"; }
unset INVITE ENC

docker exec "$CONTAINER" envkey accounts list --json >"$OUT/ts-accounts.json"
docker exec "$CONTAINER" envkey accounts list >"$OUT/ts-accounts.txt"
docker exec "$CONTAINER" envkey envs list parity-app --json >"$OUT/ts-envs-list.json"
docker exec "$CONTAINER" envkey envs show parity-app development --json >"$OUT/ts-envs-show.json"

echo "dropin_gate: stopping the TS core and snapshotting the registered state"
docker exec "$CONTAINER" envkey core stop >"$OUT/ts-core-stop.log" 2>&1 || true
wait_core_dead || die "TS core did not stop (ports still answered)"
sleep 1

# The device key must never change across the swap. The file store is the
# writable half: the Go core legitimately rewrites it (the TS core does too),
# so its compatibility is asserted semantically below, not by hash.
STATE_FILES=(
  /sandbox/.config/envkey/envkey-keystore-fallback.json
)
FILE_STORE=/sandbox/.config/envkey/envkey-file-store.json
docker exec "$CONTAINER" sha256sum "${STATE_FILES[@]}" >"$OUT/state-before.sha256"
docker exec "$CONTAINER" stat -c '%n %s %Y' "${STATE_FILES[@]}" >"$OUT/state-before.stat"

# --- install the Go CLI with the 5.3 installer -----------------------------
echo "dropin_gate: serving the signed artifact locally and running the installer"
docker exec -d "$CONTAINER" node -e '
  const http = require("http");
  const fs = require("fs");
  const path = require("path");
  const root = "/mirror";
  http.createServer((req, res) => {
    const rel = decodeURIComponent(req.url.split("?")[0]);
    const file = path.join(root, rel);
    if (!file.startsWith(root + path.sep)) {
      res.writeHead(403);
      return res.end();
    }
    fs.readFile(file, (err, data) => {
      if (err) {
        res.writeHead(404);
        return res.end();
      }
      res.writeHead(200);
      res.end(data);
    });
  }).listen('"$MIRROR_PORT"', "127.0.0.1");
'
for _ in $(seq 1 50); do
  docker exec "$CONTAINER" curl -fsS "$BASE_URL/install.sh" >/dev/null 2>&1 && break
  sleep 0.2
done
docker exec "$CONTAINER" sh -c "curl -fsSL $BASE_URL/install.sh | ENVKEY_CLI_BASE_URL=$BASE_URL ENVKEY_CLI_VERSION_URL=$BASE_URL/cli-version.txt ENVKEY_CLI_INSTALL_DIR=/usr/local/bin bash" \
  >"$OUT/install.log" 2>&1 || { tail -30 "$OUT/install.log" >&2; die "installer failed"; }

echo "dropin_gate: asserting the installed executables"
docker exec "$CONTAINER" sh -c '
  set -eu
  test "$(command -v envk)" = /usr/local/bin/envk
  test "$(command -v envkey)" = /usr/local/bin/envkey
  test -L /usr/local/bin/envkey
  test "$(readlink /usr/local/bin/envkey)" = envk
  # ELF magic follows the symlink: the old TS wrapper script is gone.
  test "$(od -An -tx1 -N4 /usr/local/bin/envkey | tr -d " \n")" = 7f454c46
  echo "envk --version:   $(envk --version)"
  echo "envkey --version: $(envkey --version)"
  echo "envkey -> $(readlink /usr/local/bin/envkey)"
  # The TS CLI artifacts are not on PATH after the swap.
  for d in $(echo "$PATH" | tr ":" " "); do
    test ! -e "$d/envkey-cli.js"
    test ! -e "$d/envkey-core.js"
  done
  echo "TS CLI artifacts on PATH: none"
  expected=$(tar -xOzf /mirror/cli-v'"$VERSION"'/'"$ARTIFACT"' envk | sha256sum | cut -d" " -f1)
  actual=$(sha256sum /usr/local/bin/envk | cut -d" " -f1)
  test "$expected" = "$actual"
  echo "installed envk sha256: $actual (matches the signed tarball member)"
' >"$OUT/post-install-paths.log" 2>&1 || { cat "$OUT/post-install-paths.log" >&2; die "installed executable assertions failed"; }

# --- Go CLI against the TS-registered state --------------------------------
echo "dropin_gate: Go CLI identity, reads, and write on the TS-registered state"
docker exec "$CONTAINER" envk whoami --json >"$OUT/go-whoami.json"
docker exec "$CONTAINER" envkey accounts list --json >"$OUT/go-accounts.json"
# No core was running after the install/stop: this command auto-started it.
docker exec "$CONTAINER" envk core status >"$OUT/go-core-status-after-accounts.txt" 2>&1
grep -q "is running" "$OUT/go-core-status-after-accounts.txt" || die "core did not auto-start for the first core-backed Go command"
docker exec "$CONTAINER" envk envs list parity-app --json >"$OUT/go-envs-list.json"
docker exec "$CONTAINER" envk envs show parity-app development --json >"$OUT/go-envs-show-before.json"
docker exec "$CONTAINER" envk envs set parity-app development "$GATE_KEY=$GATE_VALUE" \
  >"$OUT/go-envs-set.log" 2>&1 || { tail -30 "$OUT/go-envs-set.log" >&2; die "envs set failed"; }
docker exec "$CONTAINER" envk envs commit parity-app development --json >"$OUT/go-envs-commit.json"
docker exec "$CONTAINER" envk envs show parity-app development --json >"$OUT/go-envs-show-after.json"
docker exec "$CONTAINER" envk core restart >"$OUT/go-core-restart.log" 2>&1
docker exec "$CONTAINER" envk envs show parity-app development --json >"$OUT/go-envs-show-restarted.json"
docker exec "$CONTAINER" envkey whoami --json >"$OUT/go-whoami-symlink.json"
docker exec "$CONTAINER" envk core stop >"$OUT/go-core-stop.log" 2>&1 || true

# --- state integrity -------------------------------------------------------
echo "dropin_gate: checking state integrity"
docker exec "$CONTAINER" sha256sum "${STATE_FILES[@]}" >"$OUT/state-after.sha256"
docker exec "$CONTAINER" stat -c '%n %s %Y' "${STATE_FILES[@]}" >"$OUT/state-after.stat"
if ! diff -u "$OUT/state-before.sha256" "$OUT/state-after.sha256" >"$OUT/state.diff"; then
  cat "$OUT/state.diff" >&2
  die "device keystore changed during the swap (the device key must be identical)"
fi

# The Go core persisted local state during envs set/commit. Prove the frozen TS
# reader still reads it: start the TS core explicitly (the CLI's own autostart
# path is not part of this check) against the Go-written file store, run the TS
# CLI's accounts list, and compare its view with the TS capture from before the
# swap.
echo "dropin_gate: TS reader must accept the Go-written file store"
docker exec -d "$CONTAINER" sh -c 'node /cli/envkey-core.js >/tmp/ts-reader-core.log 2>&1'
wait_core_alive || die "TS reader core did not come up on the Go-written file store"
docker exec "$CONTAINER" node /cli/envkey-cli.js accounts list --json >"$OUT/go-written-ts-reader-accounts.json" \
  || die "the TS CLI reader could not read the Go-written file store"
node -e '
  const fs = require("fs");
  const before = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
  const after = JSON.parse(fs.readFileSync(process.argv[2], "utf8"));
  const key = (v) => JSON.stringify(v);
  if (key(before) !== key(after)) {
    console.error("TS reader account view changed:", before, after);
    process.exit(1);
  }
' "$OUT/ts-accounts.json" "$OUT/go-written-ts-reader-accounts.json" \
  || die "the TS reader sees a different account view after the Go-written state"
docker exec "$CONTAINER" node /cli/envkey-cli.js core stop >/dev/null 2>&1 || true
wait_core_dead || die "TS core did not stop after the TS-reader check"
docker exec "$CONTAINER" stat -c '%n %s %Y' "$FILE_STORE" >"$OUT/file-store-after.stat" || true

host_state >"$OUT/host-state-after.txt"
HOST_AFTER=$(cat "$OUT/host-state-after.txt")
if [ "$HOST_BEFORE" != "$HOST_AFTER" ]; then
  diff -u "$OUT/host-state-before.txt" "$OUT/host-state-after.txt" >&2 || true
  die "the real host config changed during the gate"
fi
HOST_CORE_AFTER=$(host_core_alive)
if [ "$HOST_CORE_BEFORE" != "$HOST_CORE_AFTER" ]; then
  die "the host core process state changed (before=$HOST_CORE_BEFORE after=$HOST_CORE_AFTER)"
fi

# --- assertions ------------------------------------------------------------
cat >"$OUT/assert.js" <<'NODE'
const fs = require("fs");
const path = require("path");
const dir = process.argv[2];
const read = (name) => JSON.parse(fs.readFileSync(path.join(dir, name), "utf8"));
const fail = (msg) => {
  console.error("ASSERT FAIL: " + msg);
  process.exit(1);
};
const stable = (v) => {
  if (Array.isArray(v)) return v.map(stable);
  if (v && typeof v === "object") {
    const out = {};
    for (const k of Object.keys(v).sort()) out[k] = stable(v[k]);
    return out;
  }
  return v;
};
const eq = (a, b, msg) => {
  if (JSON.stringify(stable(a)) !== JSON.stringify(stable(b))) {
    fail(msg + "\n  got:  " + JSON.stringify(stable(a)) + "\n  want: " + JSON.stringify(stable(b)));
  }
};

const tsAccounts = read("ts-accounts.json");
const goAccounts = read("go-accounts.json");
if (!tsAccounts.ok || !goAccounts.ok) fail("accounts list did not succeed on both sides");
if (!tsAccounts.accounts || tsAccounts.accounts.length !== 1) fail("unexpected TS account count");
eq(goAccounts.accounts, tsAccounts.accounts, "account identity changed across the swap");

const ts = tsAccounts.accounts[0];
const who = read("go-whoami.json");
if (!who.ok || !who.signedIn) fail("whoami is not signed in after the swap");
eq(
  [who.userId, who.orgId, who.orgName, who.hostUrl],
  [ts.userId, ts.orgId, ts.orgName, ts.hostUrl],
  "whoami identity differs from the TS registration"
);
if (who.email !== "parity-admin@parity.local") fail("whoami email = " + who.email);
if (who.deviceName !== "dropin-device") fail("whoami deviceName = " + who.deviceName);
if (!who.deviceId) fail("whoami has no deviceId");
const whoSymlink = read("go-whoami-symlink.json");
eq(whoSymlink, who, "envkey symlink whoami differs from envk whoami");

const tsText = fs.readFileSync(path.join(dir, "ts-accounts.txt"), "utf8");
if (!tsText.includes("dropin-device")) fail("TS account view does not show the registered device");
if (!tsText.includes("parity-admin@parity.local")) fail("TS account view does not show the account email");

eq(read("go-envs-list.json"), read("ts-envs-list.json"), "envs list changed across the swap");
eq(read("go-envs-show-before.json"), read("ts-envs-show.json"), "envs show changed across the swap");

const commit = read("go-envs-commit.json");
if (!commit.ok) fail("envs commit did not succeed: " + JSON.stringify(commit));

const expected = {
  PARITY_KEY1: "parity-value-1",
  PARITY_KEY2: "parity-value-2",
  PARITY_KEY3: "parity-value-3",
  DROPIN_GATE_KEY: "dropin-gate-value",
};
const checkEnvs = (doc, label) => {
  if (!doc.ok || !doc.envs) fail(label + ": no envs in output");
  const vars = {};
  for (const env of Object.values(doc.envs)) Object.assign(vars, env.variables || {});
  for (const [key, value] of Object.entries(expected)) {
    if (!vars[key] || vars[key].val !== value) {
      fail(label + ": " + key + " = " + JSON.stringify(vars[key]) + ", want " + value);
    }
  }
  if (doc.pending !== null) fail(label + ": pending changes remain");
};
checkEnvs(read("go-envs-show-after.json"), "envs show after commit");
checkEnvs(read("go-envs-show-restarted.json"), "envs show after core restart");
console.log("dropin_gate: identity, read, write and API read-back assertions passed");
NODE
node "$OUT/assert.js" "$OUT" || die "state/identity assertions failed"

# --- transcript ------------------------------------------------------------
# Everything below is evidence for the report. UUIDs are masked; the parity
# identities are synthetic. Tokens and encryption tokens never reach a log.
mask() {
  sed -E \
    -e 's/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}/<uuid>/g' \
    -e 's/\b[0-9a-f]{64}\b/<sha256>/g'
}

echo
echo "=== drop-in gate evidence (masked) ==="
echo "artifact: $(cat "$OUT/artifact.sha256" | tr '\n' ' ')"
echo "TS registration (accounts list --json):"
mask <"$OUT/ts-accounts.json"
echo "Go whoami (cold, no core running):"
mask <"$OUT/go-whoami.json"
echo "Go accounts list via the envkey symlink (cold, core auto-started):"
mask <"$OUT/go-accounts.json"
echo "Core status right after that first core-backed command:"
cat "$OUT/go-core-status-after-accounts.txt"
echo "Installed executables:"
cat "$OUT/post-install-paths.log"
echo "Installer transcript:"
grep -E 'Downloading|verifying|verified|installed in|envk --version|envkey --version|Installation complete' "$OUT/install.log"
echo "Write:"
grep -E 'Environment:|Your changes are pending' "$OUT/go-envs-set.log" || true
printf 'commit: '; mask <"$OUT/go-envs-commit.json"
echo "envs show after commit (value read back):"
mask <"$OUT/go-envs-show-after.json"
echo "core restart log:"
mask <"$OUT/go-core-restart.log"
echo "envs show after core restart (API persistence):"
mask <"$OUT/go-envs-show-restarted.json"
echo "device keystore before/after (byte-identical):"
cat "$OUT/state-before.sha256"
echo "TS reader account view of the Go-written file store:"
mask <"$OUT/go-written-ts-reader-accounts.json"
echo "host config hashes before/after (real ~/.config/envkey, untouched):"
cat "$OUT/host-state-before.txt"
echo
echo "GATE PASS (linux/amd64): TS-registered state accepted by the Go CLI;"
echo "same account/org/device identity, no login, no registration, read+write,"
echo "envkey symlink works, device keystore byte-identical, and the frozen TS"
echo "reader reads the Go-written state."
