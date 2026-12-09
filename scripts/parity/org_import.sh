#!/usr/bin/env bash
# IMPORT_ORG oracle: restore the seeded DB snapshot, run the real TS core
# import scenario (seed source org -> export -> register target -> import ->
# snapshot), and leave the artifacts in scripts/parity/.state/org_import/.
#
# Prereqs: scripts/parity/setup.sh has been run at least once (seed.sql +
# running API on 3014 / localdev-community proxy).
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)

docker exec -i envkey_community_mysql8 mysql envkey_development_community < "$HERE/.state/seed.sql"

cd "$REPO/public/app/tests"
NODE_EXTRA_CA_CERTS="${CAROOT:-$HOME/.local/share/mkcert}/rootCA.pem" \
TS_NODE_PROJECT=tsconfig.json \
  npx ts-node --transpile-only -r tsconfig-paths/register "$HERE/org_import.ts"
