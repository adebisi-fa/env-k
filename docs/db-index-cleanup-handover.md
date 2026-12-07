# Handover — envkey DB index cleanup (recover space)

Entry point for whoever operates the production DB. Read order: this doc →
`docs/db-index-cleanup-runbook.md` (exact SQL/steps) →
`envkey-index-audit-2026-12-06.md` (analysis + §11 cross-check).

## Objective

Recover DB storage. Two independent levers, different risk/owner:

| Lever | Saving | Risk | Needs |
|---|---|---|---|
| **1. Drop dead indexes** | ~15 GB (`logs`) + few MB (`objects`) | Low | maintenance window for reclaim |
| **2. Retention purge** (fetch audit rows, 30d) | 50–70 GB | Medium (deletes history) | tooling authored; run in window |

Lever 1 is ready to execute. Lever 2 is a separate change, blocked on a policy decision.

## Where things stand

- **Analysis done.** Prod audit (`envkey-index-audit-2026-12-06.md`) + independent
  cross-check (§11) agree: the six wide `logs` indexes are dead by source; the
  audit filter is non-sargable so they never prune/order; `objects.idx_ts`/`idx_deleted`
  are redundant with the PK.
- **Lever-1 change authored + committed.** Migration
  `public/app/api/runtimes/express/migrations/202612060000000_drop_dead_indexes.ts`
  (commit `2dde383`, branch `sdd/port-cli-to-go`). Drops the six `logs` indexes +
  `objects` `idx_ts`/`idx_deleted`, online `INPLACE, LOCK=NONE`, with a `down`.
- **Lever-2 tooling authored (uncommitted).** Migration
  `202612060000010_add_retention_time_indexes.ts` (adds `(orgId, createdAt)`) +
  `scripts/db_retention_purge.sh` (batched purge, dry-run by default). Policy set
  to 30 days for `fetchEnvkeyAction`.
- **Nothing has been run against any database.** Both migrations are authored, not applied.

## Decisions (2026-12-06) — all blockers cleared

1. **Maintenance window** — agreed (for the `OPTIMIZE`/rebuild steps).
2. **Offsite backup** — present (report Phase 0 `envkey-20261119-*.sql.zst`).
3. **Free disk** — agreed sufficient.
4. **Retention policy** — **30 days** for `fetchEnvkeyAction`; admin/auth actions kept.

Lever 1 is ready to execute; Lever 2 tooling is authored (below).

## Execute — Lever 1 (recover ~15 GB now)

Full detail in the runbook; sequence at a glance:

1. **INVISIBLE** the six `logs` indexes on prod (reversible, frees nothing).
   Observe **24–72h**: `fetchLogs` p95/p99, slow query log, `sys.schema_unused_indexes`.
2. If clean, **deploy the migration** (drops the indexes online).
3. **Reclaim:** `OPTIMIZE TABLE logs; ANALYZE TABLE logs, objects;` → space returned to OS.

Rollback: `ALTER INDEX … VISIBLE` (before drop, instant) or migration `down` (after drop, costly rebuild).

## Execute — Lever 2 (retention, 30 days, 50–70 GB) — tooling authored

Policy: purge `fetchEnvkeyAction` older than **30 days**; keep admin/auth.

- Migration `202612060000010_add_retention_time_indexes.ts` — adds `(orgId, createdAt)` to the three tables (heavy build; run in the window with DDL tuning).
- `scripts/db_retention_purge.sh` — batched purge, **dry-run by default** (`EXECUTE=1` to delete).

Sequence + DDL tuning in the runbook (Lever 2). Order: **add index → dry-run → execute → `OPTIMIZE`**. Community has no built-in retention (`registerLimitLogsFn` never called), so this job is the only purge.

## Coordination (important)

- **Schema-identical rule:** the TS server and the in-flight **Go server port** both
  run these same knex migrations. Never hand-edit prod schema outside a migration,
  or the two servers diverge. Keep the port work (`port-cli-to-go` / `server-go-port`)
  in the loop.
- The migration is on branch `sdd/port-cli-to-go`; make sure it is merged into
  whatever branch actually deploys before the deploy step.

## Verify after

```sql
SHOW INDEX FROM logs;    -- expect only PRIMARY + index_logs_on_transactionId
SHOW INDEX FROM objects; -- expect no idx_ts / idx_deleted
SELECT * FROM sys.schema_redundant_indexes WHERE table_schema='envkey';
SELECT table_name, ROUND((data_length+index_length)/1024/1024) mb
  FROM information_schema.tables WHERE table_schema='envkey'
  ORDER BY mb DESC;
```
