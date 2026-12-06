import * as Knex from "knex";

// Dead-index cleanup (see docs/db-index-cleanup-runbook.md and
// envkey-index-audit-2026-12-06.md).
//
// Drops only indexes that are provably unused/redundant in THIS fork:
//
// 1. The six wide audit indexes on `logs`. The only runtime read of `logs`
//    is `SELECT * FROM logs WHERE transactionId IN (?) ORDER BY createdAt`
//    (models/logs.ts:222), served by `index_logs_on_transactionId`. The audit
//    UI filters `transaction_ids` / `transaction_ids_by_target_id`, never
//    `logs`, so these six are dead by construction.
//
// 2. `objects.idx_ts` and `objects.idx_deleted`. Both lead with the unique
//    `(pkey,skey)` primary key, so they enforce no extra constraint and
//    duplicate the PK prefix. MySQL's own sys.schema_redundant_indexes flags
//    both as redundant with PRIMARY.
//
// NOT in scope here (separate follow-ups, per the audit report):
//   - R3: replacing the wide transaction_ids / by_target indexes with narrow
//     time-first ones — needs EXPLAIN validation + INVISIBLE observation.
//   - R2: retention purge — a data job, plus an additive (orgId, createdAt).
//
// Deploy only after the runbook's INVISIBLE observation window passes on prod.

const LOGS_DEAD_INDEXES: [string, string[]][] = [
  ["idx_actor", ["orgId","actionType","clientName","error","loggableType","loggableType2","loggableType3","loggableType4","actorId","createdAt"]],
  ["idx_actor_with_ip", ["orgId","actionType","clientName","error","loggableType","loggableType2","loggableType3","loggableType4","actorId","ip","createdAt"]],
  ["idx_device", ["orgId","actionType","clientName","error","loggableType","loggableType2","loggableType3","loggableType4","deviceId","createdAt"]],
  ["idx_device_with_ip", ["orgId","actionType","clientName","error","loggableType","loggableType2","loggableType3","loggableType4","deviceId","ip","createdAt"]],
  ["idx_base", ["orgId","actionType","clientName","error","loggableType","loggableType2","loggableType3","loggableType4","createdAt"]],
  ["idx_base_with_ip", ["orgId","actionType","clientName","error","loggableType","loggableType2","loggableType3","loggableType4","ip","createdAt"]],
];

export const up = async (knex: Knex) => {
  // Online drop; no rebuild, no table copy.
  await knex.raw(
    `ALTER TABLE logs
       DROP INDEX idx_actor,
       DROP INDEX idx_actor_with_ip,
       DROP INDEX idx_device,
       DROP INDEX idx_device_with_ip,
       DROP INDEX idx_base,
       DROP INDEX idx_base_with_ip,
       ALGORITHM=INPLACE, LOCK=NONE`
  );

  await knex.raw(
    `ALTER TABLE objects
       DROP INDEX idx_ts,
       DROP INDEX idx_deleted,
       ALGORITHM=INPLACE, LOCK=NONE`
  );
};

export const down = async (knex: Knex) => {
  // Rollback recreates the indexes. On a large prod table this is expensive
  // (the audit report measured ~90 min for the by_target set); budget for it.
  const addLogs = LOGS_DEAD_INDEXES.map(
    ([name, cols]) => `ADD INDEX \`${name}\` (${cols.map((c) => `\`${c}\``).join(", ")})`
  ).join(",\n");
  await knex.raw(`ALTER TABLE logs\n  ${addLogs}`);

  await knex.raw(
    `ALTER TABLE objects
       ADD UNIQUE INDEX \`idx_ts\` (\`pkey\`,\`skey\`,\`deletedAt\`,\`orderIndex\`,\`createdAt\`),
       ADD UNIQUE INDEX \`idx_deleted\` (\`pkey\`,\`skey\`,\`deletedAt\`,\`excludeFromDeletedGraph\`)`
  );
};
