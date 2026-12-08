#!/usr/bin/env bash
# Schema-diff guard (change server-go-port, tasks 12.4/12.5).
#
# Starts a throwaway MySQL 8, migrates one database with the fork's knex
# migrations (the TS source of truth) and another with `envkey-server-go
# migrate` (baseline schema.sql + Go increments), then diffs a normalized
# information_schema fingerprint. Fails on any one-sided change.
#
#   scripts/parity-server/schema_diff_check.sh
#   CONTAINER=... PORT=3315 KEEP=1 scripts/parity-server/schema_diff_check.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CONTAINER="${CONTAINER:-envkey_schema_diff_mysql}"
PORT="${PORT:-3315}"
KEEP="${KEEP:-}"
GO_BIN="${GO_BIN:-$ROOT/public/app/server-go}"
MIGRATIONS_DIR="$ROOT/public/app/api/runtimes/express/migrations"
NODE_MODULES="$ROOT/node_modules"

cleanup() {
  if [ -z "$KEEP" ]; then
    docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
    rm -rf "$TMP"
  fi
}
TMP="$(mktemp -d)"
trap cleanup EXIT

if [ -n "${GO_BIN_DIR:-}" ]; then export PATH="$GO_BIN_DIR:$PATH"; fi
# an inherited GOROOT from another toolchain breaks `go build`
if [ -n "${GOROOT:-}" ] && [ ! -d "$GOROOT" ]; then unset GOROOT; fi
export NODE_PATH="$NODE_MODULES"

echo "== starting MySQL ($CONTAINER :$PORT)"
docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
docker run -d --name "$CONTAINER" -e MYSQL_ALLOW_EMPTY_PASSWORD=yes \
  -p "$PORT:3306" mysql:8.0 >/dev/null
# the official image runs a temporary socket-only init server first; only the
# final server listens on TCP, so probe 127.0.0.1 rather than the socket
for _ in $(seq 1 120); do
  docker exec "$CONTAINER" mysqladmin -h127.0.0.1 -uroot ping >/dev/null 2>&1 && break
  sleep 1
done
docker exec "$CONTAINER" mysql -uroot -e \
  "CREATE DATABASE knex_src CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
   CREATE DATABASE go_dst CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"

db_env() {
  DATABASE_HOST=127.0.0.1 DATABASE_PORT="$PORT" \
    DATABASE_CREDENTIALS_JSON='{"user":"root","password":""}' "$@"
}

echo "== knex: migrate knex_src to latest"
(cd "$ROOT/public/app/api/runtimes/express" && \
  db_env env DATABASE_NAME=knex_src MIGRATIONS_DIR="$MIGRATIONS_DIR" \
  node -r ts-node/register/transpile-only -r tsconfig-paths/register \
  "$ROOT/scripts/parity-server/knex_migrate.js" >"$TMP/knex.log")
tail -2 "$TMP/knex.log"

echo "== go: build + migrate go_dst"
(cd "$GO_BIN" && go build -o "$TMP/envkey-server-go" .)
db_env env DATABASE_NAME=go_dst "$TMP/envkey-server-go" migrate

fingerprint() {
  local db="$1"
  docker exec "$CONTAINER" mysql -uroot -N -e "
    SELECT 'T', table_name, engine, table_collation, '', '', ''
      FROM information_schema.tables
      WHERE table_schema='$db'
        AND table_name NOT IN ('knex_migrations','knex_migrations_lock','schema_migrations')
    UNION ALL
    SELECT 'C', table_name, column_name, column_type, is_nullable,
           IFNULL(column_default,'<null>'), extra
      FROM information_schema.columns
      WHERE table_schema='$db'
        AND table_name NOT IN ('knex_migrations','knex_migrations_lock','schema_migrations')
    UNION ALL
    SELECT 'I', table_name, index_name, non_unique, seq_in_index, column_name, ''
      FROM information_schema.statistics
      WHERE table_schema='$db'
        AND table_name NOT IN ('knex_migrations','knex_migrations_lock','schema_migrations')
    ORDER BY 1,2,3,4,5,6,7"
}

fingerprint knex_src > "$TMP/knex.fp"
fingerprint go_dst > "$TMP/go.fp"

if diff -u "$TMP/knex.fp" "$TMP/go.fp" > "$TMP/diff"; then
  echo "schema diff: clean ($(wc -l < "$TMP/knex.fp") fingerprint rows)"
else
  echo "schema diff: MISMATCH"
  cat "$TMP/diff"
  exit 1
fi

if [ "${NEGATIVE_TEST:-}" = "1" ]; then
  echo "== negative test: one-sided change must be detected"
  docker exec "$CONTAINER" mysql -uroot -e \
    "ALTER TABLE go_dst.objects ADD COLUMN __one_sided INT"
  fingerprint go_dst > "$TMP/go-neg.fp"
  if diff -q "$TMP/knex.fp" "$TMP/go-neg.fp" >/dev/null; then
    echo "negative test FAILED: one-sided column not detected"
    exit 1
  fi
  echo "negative test: one-sided change detected"
fi
