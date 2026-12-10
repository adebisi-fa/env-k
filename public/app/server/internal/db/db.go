package db

import (
	"database/sql"
	"time"

	_ "github.com/go-sql-driver/mysql" // MySQL driver
)

// Open creates the connection pool from env config. Migrations are owned by the
// knex migrations (single schema source of truth shared with the TS server), so
// the Go server connects to an already-migrated DB rather than running them.
func Open() (*sql.DB, error) {
	return OpenRaw(RawConfigFromEnv())
}

// OpenRaw creates the connection pool from env values plus CLI overrides.
func OpenRaw(raw RawConfig) (*sql.DB, error) {
	cfg, err := raw.Resolve()
	if err != nil {
		return nil, err
	}
	pool, err := sql.Open("mysql", cfg.DSN())
	if err != nil {
		return nil, err
	}
	pool.SetMaxOpenConns(100) // matches the TS connectionLimit
	pool.SetMaxIdleConns(100) // mysql2 keeps the pool warm
	pool.SetConnMaxLifetime(5 * time.Minute)
	pool.SetConnMaxIdleTime(time.Minute)
	return pool, nil
}
