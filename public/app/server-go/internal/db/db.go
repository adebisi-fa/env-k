package db

import (
	"database/sql"

	_ "github.com/go-sql-driver/mysql" // MySQL driver
)

// Open creates the connection pool from env config. Migrations are owned by the
// knex migrations (single schema source of truth shared with the TS server), so
// the Go server connects to an already-migrated DB rather than running them.
func Open() (*sql.DB, error) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		return nil, err
	}
	pool, err := sql.Open("mysql", cfg.DSN())
	if err != nil {
		return nil, err
	}
	pool.SetMaxOpenConns(100) // matches the TS connectionLimit
	return pool, nil
}
