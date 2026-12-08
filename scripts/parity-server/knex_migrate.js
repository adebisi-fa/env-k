// Apply the fork's knex migrations to DATABASE_* (used by schema_diff_check.sh).
//   STEP=latest  -> all knex migrations
//   STEP=freeze  -> up to and including 202303110000000_dev_index
const Knex = require("knex");

const migrationsDir = process.env.MIGRATIONS_DIR;
if (!migrationsDir) {
  console.error("MIGRATIONS_DIR required");
  process.exit(1);
}
if (!process.env.DATABASE_CREDENTIALS_JSON) {
  console.error("DATABASE_CREDENTIALS_JSON required");
  process.exit(1);
}
const creds = JSON.parse(process.env.DATABASE_CREDENTIALS_JSON);
const knex = Knex({
  client: "mysql2",
  connection: {
    host: process.env.DATABASE_HOST,
    port: parseInt(process.env.DATABASE_PORT || "3306"),
    user: creds.user,
    password: creds.password,
    database: process.env.DATABASE_NAME,
    multipleStatements: true,
  },
});

(async () => {
  const cfg = { directory: migrationsDir, extension: "ts" };
  try {
    for (;;) {
      const [, logs] = await knex.migrate.up(cfg);
      if (!logs.length) break;
      console.log("applied", logs[0]);
      if (process.env.STEP === "freeze" && logs[0] === "202303110000000_dev_index.ts") {
        break;
      }
    }
  } catch (e) {
    console.error(e);
    process.exit(1);
  }
  await knex.destroy();
  // shared/db.ts creates a module-level pool when migrations import it; exit
  // explicitly so the node process does not wait on those idle sockets.
  process.exit(0);
})();
