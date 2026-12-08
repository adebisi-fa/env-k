package db

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Config builds a MySQL DSN from the same env vars the TS server reads
// (see public/app/api/shared/src/db.ts).
type Config struct {
	Host, Port, Name, User, Password string
	URI                              string
}

// ConfigFromEnv reads DATABASE_* env vars. The credentials path
// (DATABASE_CREDENTIALS_JSON + HOST/NAME/PORT) is what community dev and the
// parity gate use.
//
// ponytail: DATABASE_URI (mysql://…) is used by some prod deploys; parse it when
// prod cutover is real. Errors clearly if only URI is set.
func ConfigFromEnv() (Config, error) {
	c := Config{
		Host: os.Getenv("DATABASE_HOST"),
		Port: os.Getenv("DATABASE_PORT"),
		Name: os.Getenv("DATABASE_NAME"),
		URI:  os.Getenv("DATABASE_URI"),
	}
	if creds := os.Getenv("DATABASE_CREDENTIALS_JSON"); creds != "" {
		var j struct {
			User     string `json:"user"`
			Password string `json:"password"`
		}
		if err := json.Unmarshal([]byte(creds), &j); err != nil {
			return c, fmt.Errorf("DATABASE_CREDENTIALS_JSON: %w", err)
		}
		c.User, c.Password = j.User, j.Password
	}
	if c.URI != "" && c.User == "" && c.Password == "" {
		// mysql://user:password@host:port/dbname — the TS fallback when
		// DATABASE_CREDENTIALS_JSON is absent.
		u, err := url.Parse(c.URI)
		if err != nil {
			return c, fmt.Errorf("DATABASE_URI: %w", err)
		}
		if u.User != nil {
			c.User = u.User.Username()
			c.Password, _ = u.User.Password()
		}
		c.Host = u.Hostname()
		c.Port = u.Port()
		c.Name = strings.TrimPrefix(u.Path, "/")
	}
	if c.Host == "" || c.Name == "" {
		return c, fmt.Errorf("DATABASE_HOST and DATABASE_NAME (or DATABASE_URI) are required")
	}
	return c, nil
}

// DSN builds a go-sql-driver/mysql DSN. multiStatements + utf8mb4 match the TS
// pool config (mysql2 multipleStatements:true, charset utf8mb4).
func (c Config) DSN() string {
	port := c.Port
	if port == "" {
		port = "3306"
	}
	return fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&multiStatements=true&parseTime=true",
		c.User, c.Password, c.Host, port, c.Name)
}
