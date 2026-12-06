# DB Index Cleanup — Runbook

Companion to `envkey-index-audit-2026-12-06.md` (production audit) and the
migration `public/app/api/runtimes/express/migrations/202612060000000_drop_dead_indexes.ts`.

This runbook covers **only the provably-dead index drops**. The audit report's
larger levers — retention (R2) and the `transaction_ids`/`by_target` index
replacement (R3) — are separate follow-ups at the bottom.

## Scope of this change

The migration drops:

- `logs`: `idx_actor`, `idx_actor_with_ip`, `idx_device`, `idx_device_with_ip`,
  `idx_base`, `idx_base_with_ip` (keep `PRIMARY` + `index_logs_on_transactionId`).
  Source-proven dead: the only runtime `logs` read is
  `SELECT * FROM logs WHERE transactionId IN (?) ORDER BY createdAt`
  (`models/logs.ts:222`).
- `objects`: `idx_ts`, `idx_deleted`. Both flagged redundant with `PRIMARY`
  by `sys.schema_redundant_indexes` (they lead with the unique `(pkey,skey)`).

Expected prod saving: ~15 GB on `logs` (report §2.2) + a few MB on `objects`.

## Why a migration + a manual gate

Migrations run automatically at server boot, so the destructive `DROP` must not
ship un-reviewed. The audit's discipline is **INVISIBLE first, observe, then
drop**. So: author the migration now, but **deploy it only after the INVISIBLE
observation below passes on production.** The migration is the durable,
schema-identical record; the runbook is the gate.

Schema-identical rule: both the TS server and the future Go server run these
same knex migrations. Keep migrations as the single source of truth for schema —
do not hand-edit prod schema outside a migration.

## Prerequisites

- Offsite backup verified (report Phase 0: `envkey-20261119-*.sql.zst`, MD5 ok).
- Free disk ≥ size of the largest table to rebuild (`logs` ~21 GB) for the
  reclaim step.
- Confirm you are on the fork's source (the drops are source-proven for the
  fork; the report's "binary commit not public" caveat does not apply here).

## Step 1 — INVISIBLE (reversible, frees nothing)

Run on prod. This hides the indexes from the optimizer but keeps them (and their
uniqueness constraints) intact, so it is instantly reversible.

```sql
ALTER TABLE logs ALTER INDEX idx_actor INVISIBLE,
                 ALTER INDEX idx_actor_with_ip INVISIBLE,
                 ALTER INDEX idx_device INVISIBLE,
                 ALTER INDEX idx_device_with_ip INVISIBLE,
                 ALTER INDEX idx_base INVISIBLE,
                 ALTER INDEX idx_base_with_ip INVISIBLE;
-- objects idx_ts/idx_deleted are sys-proven redundant with PRIMARY; optional to
-- INVISIBLE them too, but low risk to drop directly.
```

Observe **24–72h**:

- `fetchLogs` p95/p99 latency (API logs `elapsed` field).
- Slow query log.
- `SELECT * FROM sys.schema_unused_indexes WHERE object_schema='envkey';`
- `performance_schema.table_io_waits_summary_by_index_usage`.

If any audit query regresses, flip back: `ALTER TABLE logs ALTER INDEX <name> VISIBLE;`

## Step 2 — Deploy the drop migration

Only after Step 1 is clean. The migration runs at boot and drops the indexes
(online, `ALGORITHM=INPLACE, LOCK=NONE`).

```
# normal deploy; knex applies 202612060000000_drop_dead_indexes
```

## Step 3 — Reclaim space

`DROP INDEX` frees pages inside the tablespace but does not shrink the file.
To return disk to the OS, rebuild during a maintenance window:

```sql
OPTIMIZE TABLE logs;      -- or ALTER TABLE logs ENGINE=InnoDB;
ANALYZE TABLE logs, objects;
```

(Reclaim is optional; freed pages are reused by future inserts otherwise.)

## Rollback

- Before drop: `ALTER INDEX ... VISIBLE` (instant).
- After drop: run the migration `down` (recreates the indexes; expensive on
  large tables — budget for the rebuild).

## Verification after

```sql
SHOW INDEX FROM logs;   -- expect only PRIMARY + index_logs_on_transactionId
SHOW INDEX FROM objects; -- expect no idx_ts / idx_deleted
SELECT * FROM sys.schema_redundant_indexes WHERE table_schema='envkey';
```

## Lever 2 — Retention (30 days) — policy approved 2026-12-06

Purges high-volume `fetchEnvkeyAction` audit rows older than **30 days** from
`logs`, `transaction_ids`, `transaction_ids_by_target_id`. Admin/auth actions are
NOT purged. Expected saving 50–70 GB (report R2). `createdAt` is epoch-ms; the
cutoff is derived from `RETENTION_DAYS`.

Tooling (authored, not run):

- Migration `202612060000010_add_retention_time_indexes.ts` — adds
  `(orgId, createdAt)` to the three tables. The wide audit indexes place
  `createdAt` last behind a non-sargable OR, so they cannot prune/order by date;
  this narrow index can, and the batched purge needs it. Heavy INPLACE build
  (~90 min on `by_target`) — run in the window with DDL tuning first:

  ```sql
  SET GLOBAL innodb_ddl_buffer_size = 1073741824;
  SET GLOBAL innodb_ddl_threads = 4;
  ```

- `scripts/db_retention_purge.sh` — batched purge, **dry-run by default**.

  ```sh
  # 1. add the index first (deploy the migration, or run its SQL in the window)
  # 2. dry-run — see exactly what would be deleted
  MYSQL_HOST=… MYSQL_PORT=3307 MYSQL_USER=… MYSQL_DB=envkey \
    RETENTION_DAYS=30 ./scripts/db_retention_purge.sh
  # 3. execute once the counts look right (same env)
  MYSQL_HOST=… … RETENTION_DAYS=30 EXECUTE=1 ./scripts/db_retention_purge.sh
  # 4. reclaim
  OPTIMIZE TABLE logs, transaction_ids, transaction_ids_by_target_id;
  ```

Order: **add index → dry-run → execute → reclaim.** Do not purge before the index
exists (the batched `DELETE` would full-scan). Schedule daily/weekly after the
initial purge.

## Out of scope (separate follow-up)

- **R3 — Replace the wide `transaction_ids`/`by_target` indexes with narrow
  time-first ones** (e.g. `(targetId, createdAt)`). Medium risk; needs `EXPLAIN`
  validation + INVISIBLE observation before dropping the wide ones. The
  `(orgId, createdAt)` from Lever 2 already covers the common recent-first query.
