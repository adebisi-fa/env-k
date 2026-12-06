#!/usr/bin/env bash
# Batched retention purge for high-volume fetch audit rows.
#
# Deletes rows with loggableType=$LOGGABLE older than $RETENTION_DAYS from
# logs / transaction_ids / transaction_ids_by_target_id, in small batches so
# the (orgId, createdAt) index is used and locks/binlog stay bounded.
#
# DRY-RUN BY DEFAULT (counts only). Set EXECUTE=1 to actually delete.
# See docs/db-index-cleanup-runbook.md (Lever 2). Policy: 30d for fetch noise;
# admin/auth actions are NOT purged (keep them).
#
# Connection via env: MYSQL_HOST MYSQL_PORT MYSQL_USER MYSQL_DB [MYSQL_PWD].
set -euo pipefail

: "${MYSQL_HOST:?set MYSQL_HOST}"
: "${MYSQL_PORT:?set MYSQL_PORT}"
: "${MYSQL_USER:?set MYSQL_USER}"
: "${MYSQL_DB:?set MYSQL_DB}"

RETENTION_DAYS="${RETENTION_DAYS:-30}"
LOGGABLE="${LOGGABLE:-fetchEnvkeyAction}"
BATCH="${BATCH:-5000}"
SLEEP="${SLEEP:-0.2}"
EXECUTE="${EXECUTE:-0}"

cutoff_ms=$(( ($(date +%s) - RETENTION_DAYS * 86400) * 1000 ))

mysql_exec() {
  mysql -h"$MYSQL_HOST" -P"$MYSQL_PORT" -u"$MYSQL_USER" ${MYSQL_PWD:+-p"$MYSQL_PWD"} \
        -N -B -D "$MYSQL_DB" -e "$1"
}

echo "Retention purge: loggableType='$LOGGABLE' older than ${RETENTION_DAYS}d (createdAt < ${cutoff_ms})"
echo "Mode: $([ "$EXECUTE" = 1 ] && echo 'EXECUTE (will DELETE)' || echo 'DRY-RUN (counts only)')"
echo

TABLES=(transaction_ids_by_target_id logs transaction_ids)

# Iterate orgs so each DELETE/SELECT uses the (orgId, createdAt) index.
mapfile -t ORGS < <(mysql_exec "SELECT DISTINCT orgId FROM transaction_ids WHERE orgId IS NOT NULL;")
echo "orgs: ${#ORGS[@]}"

for t in "${TABLES[@]}"; do
  total=0
  for org in "${ORGS[@]}"; do
    n=$(mysql_exec "SELECT COUNT(*) FROM \`$t\` WHERE orgId='$org' AND loggableType='$LOGGABLE' AND createdAt < $cutoff_ms;")
    total=$(( total + n ))
  done
  echo "  $t: $total candidate rows"
done

if [ "$EXECUTE" != "1" ]; then
  echo
  echo "DRY-RUN only. Re-run with EXECUTE=1 to delete the above."
  exit 0
fi

for org in "${ORGS[@]}"; do
  for t in "${TABLES[@]}"; do
    while :; do
      deleted=$(mysql_exec "DELETE FROM \`$t\` WHERE orgId='$org' AND loggableType='$LOGGABLE' AND createdAt < $cutoff_ms LIMIT $BATCH; SELECT ROW_COUNT();")
      [ "${deleted:-0}" -eq 0 ] && break
      echo "  $t org=$org deleted=$deleted"
      sleep "$SLEEP"
    done
  done
done

echo "done. Reclaim space with: OPTIMIZE TABLE logs, transaction_ids, transaction_ids_by_target_id;"
