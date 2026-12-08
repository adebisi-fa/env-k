// Package migrate runs the Go server's database setup (change server-go-port,
// task 12.4). Three states are supported:
//
//   - greenfield: empty schema → apply the embedded schema.sql (the fully
//     migrated reference at the fork freeze point) and record every baseline
//     migration, then apply pending increments;
//   - legacy adoption: a database migrated by knex to the freeze point
//     (202303110000000_dev_index, upstream main) → record the baseline without
//     any DDL, then apply pending increments;
//   - managed: a database with our schema_migrations table → apply pending
//     increments only.
//
// A GET_LOCK serializes concurrent runners. DDL is not transactional in MySQL,
// so increments run one statement batch at a time and are recorded after.
package migrate

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var files embed.FS

// FreezePoint is the last upstream knex migration covered by schema.sql.
const FreezePoint = "202303110000000_dev_index"

// baselineMigrations are the knex migrations at or before the freeze point, in
// order. schema.sql is their cumulative result.
var baselineMigrations = []string{
	"202001030000000_upgrade_locks",
	"202001123000000_upgrade_locks_remove",
	"20200118173558_init",
	"20200904000000_active_hosts",
	"20201028000000_secondary_index",
	"20201112000000_exclude_from_deleted_graph",
	"202101220000000_transaction_ids",
	"202101220000001_update_transaction_primaries",
	"202101250000000_multi_loggable_types",
	"202101280000000_ips",
	"202106130000000_objects_full_key",
	"202107140000000_org_stats",
	"202109220000000_tertiary_index",
	"202112120000000_self_hosted_init",
	"202203030000000_track_active_connections",
	"202203160000000_active_sockets",
	"202203180000000_recreate_active_hosts_sockets",
	"202204040000000_cloud_stats_update",
	"202206230000000_inheritance_fix",
	"202207080000000_cloud_billing",
	"202209140000000_custom_license",
	"202209210000000_init_billing_existing_orgs",
	"202303110000000_dev_index",
}

const lockName = "envkey_server_go_migrate"

// conn is the statement surface the migration helpers use; *sql.Conn keeps
// every statement (and the session-scoped GET_LOCK) on one connection.
type conn interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// Run migrates the database to the latest Go schema. It is safe to call from
// one process at a time; concurrent callers serialize on a MySQL named lock.
func Run(db *sql.DB) error {
	ctx := context.Background()
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	// GET_LOCK is session-scoped: acquire, migrate and release on the same
	// pinned connection, and fail if the lock was not actually granted.
	var got sql.NullInt64
	if err := c.QueryRowContext(ctx, "SELECT GET_LOCK(?, 60)", lockName).Scan(&got); err != nil {
		return fmt.Errorf("GET_LOCK: %w", err)
	}
	if !got.Valid || got.Int64 != 1 {
		return fmt.Errorf("GET_LOCK(%s): lock not acquired", lockName)
	}
	defer func() {
		var released sql.NullInt64
		if err := c.QueryRowContext(ctx, "SELECT RELEASE_LOCK(?)", lockName).Scan(&released); err != nil {
			log.Printf("RELEASE_LOCK(%s): %v", lockName, err)
		}
	}()

	dbx := connExec{c}
	if err := ensureSchemaMigrations(dbx); err != nil {
		return err
	}

	applied, err := appliedMigrations(dbx)
	if err != nil {
		return err
	}

	increments, err := incrementFiles()
	if err != nil {
		return err
	}

	bootstrap := "__greenfield_bootstrap__"
	if len(applied) == 0 || (len(applied) == 1 && applied[bootstrap]) {
		hasKnex, err := tableExists(dbx, "knex_migrations")
		if err != nil {
			return err
		}
		hasObjects, err := tableExists(dbx, "objects")
		if err != nil {
			return err
		}
		switch {
		case hasKnex:
			if err := adoptLegacy(dbx); err != nil {
				return err
			}
		case !hasObjects || applied[bootstrap]:
			if err := applyGreenfield(dbx); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown database state: objects exists but no schema_migrations/knex_migrations; refusing to touch it")
		}
		if applied, err = appliedMigrations(dbx); err != nil {
			return err
		}
	}

	for _, name := range increments {
		if applied[name] {
			continue
		}
		body, err := files.ReadFile("migrations/" + name + ".sql")
		if err != nil {
			return err
		}
		// record each statement so an interrupted increment resumes instead of
		// re-running non-idempotent DDL (DROP INDEX) and wedging the database
		for i, stmt := range splitStatements(string(body)) {
			marker := fmt.Sprintf("%s#%d", name, i)
			if applied[marker] {
				continue
			}
			if _, err := dbx.Exec(stmt); err != nil {
				return fmt.Errorf("migration %s statement %d: %w", name, i, err)
			}
			if _, err := dbx.Exec(
				"INSERT IGNORE INTO schema_migrations (id, appliedAt) VALUES (?, ?)",
				marker, time.Now().UnixMilli()); err != nil {
				return err
			}
		}
		if _, err := dbx.Exec(
			"INSERT IGNORE INTO schema_migrations (id, appliedAt) VALUES (?, ?)",
			name, time.Now().UnixMilli()); err != nil {
			return err
		}
		// full file committed; per-statement resume markers are no longer needed
		if _, err := dbx.Exec(
			"DELETE FROM schema_migrations WHERE id LIKE ?", name+"#%"); err != nil {
			return err
		}
		fmt.Println("applied", name)
	}
	return nil
}

func ensureSchemaMigrations(db conn) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		id VARCHAR(255) NOT NULL PRIMARY KEY,
		appliedAt BIGINT NOT NULL
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`)
	return err
}

func appliedMigrations(db conn) (map[string]bool, error) {
	rows, err := db.Query("SELECT id FROM schema_migrations")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func incrementFiles() ([]string, error) {
	entries, err := files.ReadDir("migrations")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".sql") || e.Name() == "schema.sql" {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".sql"))
	}
	sort.Strings(names)
	return names, nil
}

func tableExists(db conn, name string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.tables
		WHERE table_schema = DATABASE() AND table_name = ?`, name).Scan(&n)
	return n > 0, err
}

func applyGreenfield(db conn) error {
	body, err := files.ReadFile("migrations/schema.sql")
	if err != nil {
		return err
	}
	// marker first: a killed bootstrap is resumable (all statements are CREATE
	// TABLE IF NOT EXISTS)
	now := time.Now().UnixMilli()
	if _, err := db.Exec(
		"INSERT IGNORE INTO schema_migrations (id, appliedAt) VALUES (?, ?)",
		"__greenfield_bootstrap__", now); err != nil {
		return err
	}
	if _, err := db.Exec(string(body)); err != nil {
		return fmt.Errorf("schema.sql: %w", err)
	}
	for _, name := range baselineMigrations {
		if _, err := db.Exec(
			"INSERT IGNORE INTO schema_migrations (id, appliedAt) VALUES (?, ?)", name, now); err != nil {
			return err
		}
	}
	if _, err := db.Exec(
		"DELETE FROM schema_migrations WHERE id = ?", "__greenfield_bootstrap__"); err != nil {
		return err
	}
	fmt.Println("applied schema.sql (greenfield,", len(baselineMigrations), "baseline migrations)")
	return nil
}

// adoptLegacy records a knex-migrated database as migrated without DDL. The
// database must be at least at the freeze point.
func adoptLegacy(db conn) error {
	names, err := knexMigrationNames(db)
	if err != nil {
		return err
	}
	if !names[FreezePoint] {
		return fmt.Errorf("legacy database is not at the freeze point %s; refusing to adopt", FreezePoint)
	}
	// live-schema guard: knex says migrated, but every baseline table/column
	// must exist before we record all 23 migrations as applied. Extra columns
	// are allowed (later fork migrations).
	live, err := liveColumns(db)
	if err != nil {
		return err
	}
	for table, cols := range baselineColumns() {
		if live[table] == nil {
			return fmt.Errorf("legacy database is missing baseline table %s; refusing to adopt", table)
		}
		for _, col := range cols {
			if !live[table][col] {
				return fmt.Errorf("legacy database is missing baseline column %s.%s; refusing to adopt", table, col)
			}
		}
	}
	now := time.Now().UnixMilli()
	for _, name := range baselineMigrations {
		if _, err := db.Exec(
			"INSERT IGNORE INTO schema_migrations (id, appliedAt) VALUES (?, ?)", name, now); err != nil {
			return err
		}
	}
	// the fork's own knex increments count as applied if knex already ran them
	increments, err := incrementFiles()
	if err != nil {
		return err
	}
	for _, name := range increments {
		if !names[name] {
			continue
		}
		if _, err := db.Exec(
			"INSERT IGNORE INTO schema_migrations (id, appliedAt) VALUES (?, ?)", name, now); err != nil {
			return err
		}
	}
	fmt.Println("adopted legacy knex database at", FreezePoint)
	return nil
}

func knexMigrationNames(db conn) (map[string]bool, error) {
	rows, err := db.Query("SELECT name FROM knex_migrations")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		// knex stores the file stem; tolerate an extension in older rows
		out[strings.TrimSuffix(name, ".ts")] = true
	}
	return out, rows.Err()
}

// connExec adapts a pinned *sql.Conn to the non-context statement surface.
type connExec struct{ c *sql.Conn }

func (e connExec) Exec(q string, args ...any) (sql.Result, error) {
	return e.c.ExecContext(context.Background(), q, args...)
}

func (e connExec) Query(q string, args ...any) (*sql.Rows, error) {
	return e.c.QueryContext(context.Background(), q, args...)
}

func (e connExec) QueryRow(q string, args ...any) *sql.Row {
	return e.c.QueryRowContext(context.Background(), q, args...)
}

// splitStatements splits a migration file on semicolons outside comments and
// quoted strings, so an interrupted increment can resume statement by statement.
func splitStatements(body string) []string {
	var out []string
	var b strings.Builder
	inLineComment, inQuote, inDouble := false, false, false
	for i := 0; i < len(body); i++ {
		ch := body[i]
		switch {
		case inLineComment:
			if ch == '\n' {
				inLineComment = false
				b.WriteByte(ch)
			}
		case inQuote:
			b.WriteByte(ch)
			if ch == '\\' && i+1 < len(body) {
				i++
				b.WriteByte(body[i])
			} else if ch == '\'' {
				inQuote = false
			}
		case inDouble:
			b.WriteByte(ch)
			if ch == '\\' && i+1 < len(body) {
				i++
				b.WriteByte(body[i])
			} else if ch == '"' {
				inDouble = false
			}
		case ch == '-' && i+1 < len(body) && body[i+1] == '-':
			inLineComment = true
			i++
		case ch == '\'':
			inQuote = true
			b.WriteByte(ch)
		case ch == '"':
			inDouble = true
			b.WriteByte(ch)
		case ch == ';':
			if stmt := strings.TrimSpace(b.String()); stmt != "" {
				out = append(out, stmt)
			}
			b.Reset()
		default:
			b.WriteByte(ch)
		}
	}
	if stmt := strings.TrimSpace(b.String()); stmt != "" {
		out = append(out, stmt)
	}
	return out
}

// baselineColumns parses schema.sql for the table/column set adoption verifies.
func baselineColumns() map[string][]string {
	body, err := files.ReadFile("migrations/schema.sql")
	if err != nil {
		return nil
	}
	out := map[string][]string{}
	table := ""
	for _, line := range strings.Split(string(body), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "CREATE TABLE IF NOT EXISTS `") {
			rest := strings.TrimPrefix(trim, "CREATE TABLE IF NOT EXISTS `")
			table = rest[:strings.Index(rest, "`")]
			out[table] = nil
			continue
		}
		if table == "" || !strings.HasPrefix(trim, "`") {
			continue
		}
		rest := strings.TrimPrefix(trim, "`")
		if i := strings.Index(rest, "`"); i > 0 {
			out[table] = append(out[table], rest[:i])
		}
	}
	return out
}

func liveColumns(db conn) (map[string]map[string]bool, error) {
	rows, err := db.Query(`SELECT table_name, column_name FROM information_schema.columns
		WHERE table_schema = DATABASE()`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var table, col string
		if err := rows.Scan(&table, &col); err != nil {
			return nil, err
		}
		if out[table] == nil {
			out[table] = map[string]bool{}
		}
		out[table][col] = true
	}
	return out, rows.Err()
}
