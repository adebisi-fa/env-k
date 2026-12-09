#!/usr/bin/env bash
# envk parity harness — replay the committed corpus with the TS CLI binary or a
# candidate CLI (the exact property 1.3's CI enforces for the Go binary).
#
# Reads fixtures/manifest.json + each spec.json (resolved argv, documented
# order), executes them against fresh equivalent API state in a fresh sandbox,
# applies the same normalize.js rules, and compares the result against the
# committed fixtures. Zero diff = replay contract holds. stderr.txt is not
# compared for cases with "skipStderr": true (known-error fixtures whose JS
# stack / error text is implementation-specific; exit code + stdout still are).
#
# usage: replay.sh [FIXTURES_DIR] [--cli-exec HOST_PATH [--cli-arg ARG]...]
#                   [--groups LIST] [--cases LIST] [--setup-cases LIST]
#
#   (no flags)                  TS CLI self-check: node /cli/envkey-cli.js
#   --cli-exec HOST_PATH        candidate executable, mounted read-only at
#                               /candidate/<basename> inside the sandbox
#                               (static/self-contained binary; e.g. an envk
#                               build from public/app/client/cli)
#   --cli-arg ARG               leading arg appended before every case argv;
#                               repeatable (e.g. a wrapper that needs its target)
#   --groups LIST               comma-separated groups to run+compare, e.g.
#                               accounts,org,apps,envs,logs,archives
#   --cases LIST                comma-separated group/id cases to run+compare
#                               (union with --groups; manifest order wins)
#   --setup-cases LIST          comma-separated group/id state prerequisites;
#                               run with the TS oracle CLI before the candidate,
#                               never captured or compared (e.g. branch/create)
#
# Default is the FULL corpus, unchanged for the TS self-check. A filter narrows
# the executed+compared cases (README "Replay contract"). run_cases.js receives
# the entrypoint as PARITY_CLI (JSON array) and the selection as PARITY_FILTER.
# Exit codes: 0 = zero diff (parity), 1 = fixture diff or infrastructure
# failure, 2 = bad invocation.
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PUBLIC=$(cd "$HERE/../../public" && pwd)

usage() {
  cat <<'EOF'
usage: replay.sh [FIXTURES_DIR] [--cli-exec HOST_PATH [--cli-arg ARG]...]
                  [--groups LIST] [--cases LIST] [--setup-cases LIST]

  (no flags)            TS CLI self-check: node /cli/envkey-cli.js
  --cli-exec HOST_PATH  candidate executable, mounted read-only at
                        /candidate/<basename> inside the sandbox
  --cli-arg ARG         leading arg appended before every case argv; repeatable
  --groups LIST         groups to run+compare (comma-separated)
  --cases LIST          group/id cases to run+compare (comma-separated)
  --setup-cases LIST    group/id TS-oracle state prerequisites (not compared)

Exit codes: 0 = zero diff (parity), 1 = diff or infrastructure failure,
2 = bad invocation.
EOF
}

FIXTURES=""
CLI_EXEC=""
CLI_LEAD_ARGS=()
GROUP_SELECTION=""
CASES=""
SETUP_CASES=""
while [ $# -gt 0 ]; do
  case "$1" in
    --cli-exec)
      [ $# -ge 2 ] || { echo "missing value for --cli-exec" >&2; exit 2; }
      CLI_EXEC=$2
      shift 2
      ;;
    --cli-arg)
      [ $# -ge 2 ] || { echo "missing value for --cli-arg" >&2; exit 2; }
      CLI_LEAD_ARGS+=("$2")
      shift 2
      ;;
    --groups)
      [ $# -ge 2 ] || { echo "missing value for --groups" >&2; exit 2; }
      GROUP_SELECTION=$2
      shift 2
      ;;
    --cases)
      [ $# -ge 2 ] || { echo "missing value for --cases" >&2; exit 2; }
      CASES=$2
      shift 2
      ;;
    --setup-cases)
      [ $# -ge 2 ] || { echo "missing value for --setup-cases" >&2; exit 2; }
      SETUP_CASES=$2
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    --*)
      echo "unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
    *)
      [ -z "$FIXTURES" ] || { echo "unexpected argument: $1" >&2; exit 2; }
      FIXTURES=$1
      shift
      ;;
  esac
done

FIXTURES=${FIXTURES:-$HERE/fixtures}
[ -d "$FIXTURES" ] || { echo "no fixtures dir: $FIXTURES" >&2; exit 1; }
FIXTURES=$(cd "$FIXTURES" && pwd)

# Filter logic is load-bearing for cluster gates; exercise it on every run.
node "$HERE/filter_test.js" >/dev/null

SELECTION_FILE=""
PARITY_FILTER_JSON=""
if [ -n "$GROUP_SELECTION$CASES$SETUP_CASES" ]; then
  [ -n "$GROUP_SELECTION$CASES" ] || {
    echo "--setup-cases requires --groups and/or --cases" >&2
    exit 2
  }
  SELECTION_FILE=$(mktemp "${TMPDIR:-/tmp}/envk-parity-selection.XXXXXX")
  node "$HERE/selection.js" build "$FIXTURES/manifest.json" "$SELECTION_FILE" \
    ${GROUP_SELECTION:+--groups "$GROUP_SELECTION"} ${CASES:+--cases "$CASES"} \
    ${SETUP_CASES:+--setup-cases "$SETUP_CASES"} || exit 2
  PARITY_FILTER_JSON=$(node -e '
    const fs = require("fs");
    const s = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
    const cases = [];
    for (const g of s.groups) for (const id of g.cases) cases.push(g.name + "/" + id);
    process.stdout.write(JSON.stringify({
      groups: [], cases, setupCases: s.setupCases || [],
    }));
  ' "$SELECTION_FILE")
fi
# Fresh output dir per run: a stale /tmp tree may be owned by another UID
# (CI runners are not UID 1000), which made retries fail on `rm -rf`.
REPLAY_OUT=$(mktemp -d "${TMPDIR:-/tmp}/envk-parity-replay.XXXXXX")
echo "replay output: $REPLAY_OUT"

# mkcert CA root: Linux default, overridable for non-standard hosts (CI sets it).
CA_ROOT=${CAROOT:-$HOME/.local/share/mkcert}
[ -f "$CA_ROOT/rootCA.pem" ] || {
  echo "no mkcert CA at $CA_ROOT/rootCA.pem; run up.sh prerequisites or set CAROOT" >&2
  exit 1
}

[ -f "$HERE/.state/seed.sql" ] || { echo "no seed snapshot; run setup.sh first" >&2; exit 1; }
"$HERE/up.sh"

docker exec -i envkey_community_mysql8 mysql envkey_development_community \
  < "$HERE/.state/seed.sql"

CLI_BUILD="$PUBLIC/app/client/cli-ts/build"
if [ ! -f "$CLI_BUILD/envkey-cli.js" ]; then
  (cd "$PUBLIC/app/client/cli-ts" &&
    NODE_OPTIONS=--openssl-legacy-provider \
    ../../../../node_modules/.bin/webpack --config webpack.cli.ts >/dev/null)
fi

# Candidate entrypoint: default is the TS self-check. A host binary is mounted
# by its directory (a single-file read-only mount would keep working for static
# binaries, but mounting the dir also covers a binary that loads a sibling).
PARITY_CLI_JSON='["node","/cli/envkey-cli.js"]'
CANDIDATE_MOUNT=()
if [ -n "$CLI_EXEC" ]; then
  [ -e "$CLI_EXEC" ] || { echo "no such candidate: $CLI_EXEC" >&2; exit 1; }
  [ -x "$CLI_EXEC" ] || { echo "candidate is not executable: $CLI_EXEC" >&2; exit 1; }
  CANDIDATE_DIR=$(cd "$(dirname "$CLI_EXEC")" && pwd)
  CANDIDATE_NAME=$(basename "$CLI_EXEC")
  CANDIDATE_MOUNT=(-v "$CANDIDATE_DIR":/candidate:ro)
  PARITY_CLI_JSON=$(node -e '
    process.stdout.write(
      JSON.stringify(["/candidate/" + process.argv[1], ...process.argv.slice(2)])
    );
  ' "$CANDIDATE_NAME" "${CLI_LEAD_ARGS[@]+"${CLI_LEAD_ARGS[@]}"}")
fi
echo "cli entrypoint: $PARITY_CLI_JSON"

docker rm -f envkey-parity-replay >/dev/null 2>&1 || true
cleanup() {
  docker exec envkey-parity-replay chown -R "$(id -u):$(id -g)" /out >/dev/null 2>&1 || true
  docker rm -f envkey-parity-replay >/dev/null 2>&1 || true
  [ -z "$SELECTION_FILE" ] || rm -f "$SELECTION_FILE"
}
trap cleanup EXIT
docker run -d --name envkey-parity-replay --hostname envkey-parity \
  --add-host localdev-community.envkey.com:host-gateway \
  -v "$CLI_BUILD":/cli:ro \
  "${CANDIDATE_MOUNT[@]+"${CANDIDATE_MOUNT[@]}"}" \
  -v "$PUBLIC/app/core/build/worker.js":/worker/worker.js:ro \
  -v "$HERE":/parity:ro \
  -v "$FIXTURES":/fixtures:ro \
  -v "$HERE/.state/seed.json":/seed.json:ro \
  -v "$CA_ROOT/rootCA.pem":/parity-ca.pem:ro \
  -v "$REPLAY_OUT":/out \
  -e HOME=/sandbox \
  -e WORKER_PATH=/worker/worker.js \
  -e ENVKEY_CLOUD_PROD_HOST=localdev-community.envkey.com:2999 \
  -e NODE_EXTRA_CA_CERTS=/parity-ca.pem \
  -e SSL_CERT_FILE=/parity-ca.pem \
  -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" \
  -e NO_TTY=1 -e TERM=dumb -e NO_COLOR=1 -e COLUMNS=100 -e SHELL=/bin/bash \
  node:24 sleep 3600 >/dev/null

FILTER_ENV=()
if [ -n "$PARITY_FILTER_JSON" ]; then
  FILTER_ENV=(-e "PARITY_FILTER=$PARITY_FILTER_JSON")
fi
docker exec -e PARITY_CLI="$PARITY_CLI_JSON" "${FILTER_ENV[@]+"${FILTER_ENV[@]}"}" \
  envkey-parity-replay node /parity/run_cases.js --replay
# run_cases.js already chowns /out; repeat here so the host-side normalize
# works even if it exited early (e.g. a case crashed the runner).
docker exec envkey-parity-replay chown -R "$(id -u):$(id -g)" /out
run_compare() {
  if [ -n "$SELECTION_FILE" ]; then
    PARITY_SELECTION="$SELECTION_FILE" node "$HERE/normalize.js" "$REPLAY_OUT" || return 1
    PARITY_SELECTION="$SELECTION_FILE" node "$HERE/compare.js" "$FIXTURES" "$REPLAY_OUT"
  else
    node "$HERE/normalize.js" "$REPLAY_OUT" || return 1
    node "$HERE/compare.js" "$FIXTURES" "$REPLAY_OUT"
  fi
}
if run_compare; then
  echo "REPLAY OK: corpus replayed byte-identically with $PARITY_CLI_JSON in documented order (known-error stderr excluded)"
else
  echo "REPLAY FAIL: fixtures differ from replay (see diff above)"
  exit 1
fi
