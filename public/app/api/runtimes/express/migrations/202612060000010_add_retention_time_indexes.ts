import * as Knex from "knex";

// Additive (orgId, createdAt) spine for the retention purge and the audit UI's
// "recent, newest first" queries (audit report R2/R3). The existing wide audit
// indexes place createdAt last behind a non-sargable OR, so they cannot prune or
// order by date; this narrow index can.
//
// Online INPLACE build, but HEAVY on the large tables (by_target ~38M rows —
// the report measured ~90 min for a comparable build). Run in a maintenance
// window with DDL tuning set first (see docs/db-index-cleanup-runbook.md).
// down() drops them.

const TABLES = ["logs", "transaction_ids", "transaction_ids_by_target_id"];

export const up = async (knex: Knex) => {
  for (const t of TABLES) {
    await knex.raw(
      `ALTER TABLE \`${t}\` ADD INDEX \`idx_org_created\` (\`orgId\`, \`createdAt\`), ALGORITHM=INPLACE, LOCK=NONE`
    );
  }
};

export const down = async (knex: Knex) => {
  for (const t of TABLES) {
    await knex.raw(`ALTER TABLE \`${t}\` DROP INDEX \`idx_org_created\``);
  }
};
