#!/usr/bin/env bash
# envk parity harness — one-time (re)seeding:
# fresh schema -> API restart (boots migrations) -> seed.ts -> mysqldump snapshot.
# Every capture.sh run restores the snapshot, so all capture runs see the
# exact same API state.
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PUBLIC=$(cd "$HERE/../../public" && pwd)
mkdir -p "$HERE/.state"

# stop any running community API (nodemon + its node child) so the schema can
# be recreated and the API re-runs its boot migrations against the empty DB
pkill -f main_api_community >/dev/null 2>&1 || true
pkill -f nodemon.community.json >/dev/null 2>&1 || true
sleep 2
docker exec envkey_community_mysql8 mysql -e \
  "DROP DATABASE IF EXISTS envkey_development_community; CREATE DATABASE envkey_development_community;"

"$HERE/up.sh"

# crypto worker bundle required by the core client engine (test_core)
if [ ! -f "$PUBLIC/app/core/build/worker.js" ]; then
  (cd "$PUBLIC/app/core" &&
    NODE_OPTIONS=--openssl-legacy-provider npm run build:worker >/dev/null)
fi

(cd "$PUBLIC/app/tests" &&
  NODE_EXTRA_CA_CERTS="${CAROOT:-$HOME/.local/share/mkcert}/rootCA.pem" \
  TS_NODE_PROJECT=tsconfig.json \
  npx ts-node --transpile-only -r tsconfig-paths/register "$HERE/seed.ts")

docker exec envkey_community_mysql8 mysqldump --single-transaction \
  envkey_development_community > "$HERE/.state/seed.sql"
echo "seed snapshot: $HERE/.state/seed.sql ($(wc -c < "$HERE/.state/seed.sql") bytes)"
