package migrate_test

import (
	"database/sql"
	"fmt"
	"os"
	"testing"

	_ "github.com/go-sql-driver/mysql"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/migrate"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// TestMigrateThreeStates runs the runner against throwaway databases on the
// integration MySQL: greenfield (schema.sql + increments), legacy adoption (a
// knex_migrations table at the freeze point, no baseline DDL) and managed
// increments (a recorded increment re-applies after its index is dropped).
func TestMigrateThreeStates(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") == "" {
		t.Skip("set DB_INTEGRATION=1 + DATABASE_* env to run against a live MySQL")
	}
	cfg, err := db.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("mysql", fmt.Sprintf(
		"%s:%s@tcp(%s:%s)/?charset=utf8mb4&multiStatements=true",
		cfg.User, cfg.Password, cfg.Host, portOr(cfg.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()

	green := "envkey_mig_" + uid.New()[:8]
	legacy := "envkey_mig_" + uid.New()[:8]
	for _, name := range []string{green, legacy} {
		if _, err := admin.Exec("CREATE DATABASE " + name +
			" CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"); err != nil {
			t.Fatal(err)
		}
		defer admin.Exec("DROP DATABASE " + name)
	}

	open := func(name string) *sql.DB {
		d, err := sql.Open("mysql", fmt.Sprintf(
			"%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&multiStatements=true",
			cfg.User, cfg.Password, cfg.Host, portOr(cfg.Port), name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}

	// greenfield
	gd := open(green)
	if err := migrate.Run(gd); err != nil {
		t.Fatalf("greenfield: %v", err)
	}
	if n := migrationCount(t, gd); n != 25 {
		t.Fatalf("greenfield schema_migrations = %d, want 25", n)
	}
	if !indexExists(t, gd, "logs", "idx_org_created") {
		t.Fatal("greenfield did not apply the retention index")
	}

	// legacy: the freeze-point schema plus a knex_migrations row. No baseline
	// DDL may run; only the two increments apply.
	ld := open(legacy)
	schema, err := os.ReadFile("migrations/schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ld.Exec(string(schema)); err != nil {
		t.Fatalf("apply schema.sql: %v", err)
	}
	if _, err := ld.Exec(`CREATE TABLE knex_migrations (
		id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
		name VARCHAR(255), batch INT, migration_time TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	if _, err := ld.Exec(`INSERT INTO knex_migrations (name, batch, migration_time)
		VALUES ('202303110000000_dev_index', 1, NOW())`); err != nil {
		t.Fatal(err)
	}
	if indexExists(t, ld, "logs", "idx_org_created") {
		t.Fatal("freeze schema unexpectedly already has the retention index")
	}
	if err := migrate.Run(ld); err != nil {
		t.Fatalf("legacy adoption: %v", err)
	}
	if n := migrationCount(t, ld); n != 25 {
		t.Fatalf("adopted schema_migrations = %d, want 25", n)
	}
	if !indexExists(t, ld, "logs", "idx_org_created") {
		t.Fatal("adoption did not apply the pending increment")
	}

	// managed: a known increment whose physical change disappeared re-applies.
	for _, table := range []string{"logs", "transaction_ids", "transaction_ids_by_target_id"} {
		if _, err := ld.Exec("ALTER TABLE " + table + " DROP INDEX idx_org_created"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ld.Exec("DELETE FROM schema_migrations WHERE id = '202612060000010_add_retention_time_indexes'"); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Run(ld); err != nil {
		t.Fatalf("managed increment: %v", err)
	}
	if !indexExists(t, ld, "logs", "idx_org_created") {
		t.Fatal("managed migration did not re-apply the dropped index")
	}
	// and a second run is a no-op
	if err := migrate.Run(ld); err != nil {
		t.Fatalf("idempotent rerun: %v", err)
	}
	if n := migrationCount(t, ld); n != 25 {
		t.Fatalf("idempotent rerun schema_migrations = %d, want 25", n)
	}
}

func migrationCount(t *testing.T, d *sql.DB) int {
	t.Helper()
	var n int
	if err := d.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func indexExists(t *testing.T, d *sql.DB, table, index string) bool {
	t.Helper()
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM information_schema.statistics
		WHERE table_schema = DATABASE() AND table_name = ? AND index_name = ?`,
		table, index).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n > 0
}

func portOr(p string) string {
	if p == "" {
		return "3306"
	}
	return p
}
