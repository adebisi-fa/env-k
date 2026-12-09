#!/usr/bin/env bash
# Guard (change port-cli-to-go, task 6.1): the Go CLI is the only CLI producer
# in CI. Fail if any GitHub workflow builds, packages or fetches the frozen
# TypeScript CLI as a release artifact.
#
# The TS CLI source stays in the repo and stays the parity oracle: the local
# harness (scripts/parity/replay.sh, capture.sh) may build
# public/app/client/cli-ts/build/envkey-cli.js. That is not a workflow and not a
# release, so this guard never scans those scripts.
#
# Usage: scripts/release/check_cli_producers.sh
# Exit:  0 = no TS CLI release producer; 1 = finding(s); 2 = bad environment.
#
# ponytail: textual scan of the workflow files, not a YAML parse. It covers the
# mechanisms that exist today (webpack.cli, the TS CLI package's npm build/pkg
# invocations, npm build-check, pkg, upstream envkey-cli tarball,
# fetch_sidecars.sh CLI fallback). A new packaging tool needs one more pattern
# here.
set -euo pipefail

REPO_ROOT=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)
WF_DIR="$REPO_ROOT/.github/workflows"

[ -d "$WF_DIR" ] || { echo "check_cli_producers: no workflow directory: $WF_DIR" >&2; exit 2; }

status=0
report() { # $1=file $2=line $3=message
  echo "::error file=$1,line=$2::$3"
  status=1
}

# Tokens that only appear when a workflow produces the TS CLI artifact.
patterns=(
  'webpack\.cli'                                                     # TS CLI webpack config
  'envkey-cli\.js'                                                   # TS CLI bundle
  'build-check'                                                      # npm script: webpack + run bundle
  'public/app/client/cli-ts/build'                                      # TS CLI output dir
  'envkey-cli[-_][0-9]'                                              # upstream envkey-cli_2.5.0 tarball
  # The TS CLI package path in an invocation position. Covers the package's
  # own `npm run build` instruction, `./` and quoted forms, and --prefix/-C.
  "(cd|pushd)[[:space:]]+[\"']?\\.?/?public/app/client/cli-ts([/\"']|[[:space:]]|\$)"
  "(--prefix[=[:space:]]+|-C[[:space:]]+)[\"']?\\.?/?public/app/client/cli-ts([/\"']|[[:space:]]|\$)"
  "working-directory:[[:space:]]*[\"']?\\.?/?public/app/client/cli-ts/?[\"']?([[:space:]]*#.*)?\$"
  "path:[[:space:]]*[\"']?\\.?/?public/app/client/cli-ts/?[\"']?[[:space:]]*\$" # upload-artifact root
  # pkg packaging: npx, the npm script, and the bare CLI form.
  '(^|[^[:alnum:]_-])npx[[:space:]]+pkg([[:space:]]|$)'
  "npm[[:space:]]+(run|exec)[[:space:]]+pkg([[:space:]]|\$)"
  "(^|[^[:alnum:]_-])pkg[[:space:]].*--targets?([[:space:]=]|\$)"
  'pkg-fetch'
)
for pattern in "${patterns[@]}"; do
  while IFS=: read -r file line text; do
    report "${file#"$REPO_ROOT"/}" "$line" \
      "TS CLI release producer reintroduced (/$pattern/): ${text#"${text%%[![:space:]]*}"}"
  done < <(grep -REn --include='*.yml' --include='*.yaml' -- "$pattern" "$WF_DIR" || true)
done

# fetch_sidecars.sh without --source-only installs the pinned frozen TS CLI
# binary into src-tauri/binaries, i.e. back into the desktop bundle. Match the
# invoked path (not prose mentions) so workflow comments stay allowed.
while IFS=: read -r file line text; do
  case "$text" in
    *--source-only*) ;;
    *) report "${file#"$REPO_ROOT"/}" "$line" \
         "fetch_sidecars.sh without --source-only installs the frozen TS CLI sidecar" ;;
  esac
done < <(grep -REn --include='*.yml' --include='*.yaml' -- 'scripts/release/fetch_sidecars\.sh' "$WF_DIR" || true)

if [ "$status" -eq 0 ]; then
  count=$(find "$WF_DIR" -maxdepth 1 \( -name '*.yml' -o -name '*.yaml' \) | wc -l)
  echo "OK: no TS CLI release producer in $count workflow file(s); the Go CLI is the only CI CLI producer"
fi
exit "$status"
