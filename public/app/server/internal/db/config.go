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

// RawConfig is the unresolved database surface: env values plus explicit CLI
// overrides. Resolve applies the precedence: explicit flags > env JSON > env
// URI/components > empty.
type RawConfig struct {
	Host, Port, Name, URI string
	// CredentialsJSON is DATABASE_CREDENTIALS_JSON: one JSON object with
	// user/password. The CLI exposes the same fields as flat flags instead.
	CredentialsJSON string
	User, Password  string
	// URISet means the URI came from a flag: it is authoritative over env
	// components. Explicit User/Password flags still win.
	URISet bool
	// UserSet/PasswordSet mark explicit CLI overrides.
	UserSet, PasswordSet bool
}

// RawConfigFromEnv reads DATABASE_* env vars. The credentials path
// (DATABASE_CREDENTIALS_JSON + HOST/NAME/PORT) is what community dev and the
// parity gate use.
func RawConfigFromEnv() RawConfig {
	return RawConfig{
		Host:            os.Getenv("DATABASE_HOST"),
		Port:            os.Getenv("DATABASE_PORT"),
		Name:            os.Getenv("DATABASE_NAME"),
		URI:             os.Getenv("DATABASE_URI"),
		CredentialsJSON: os.Getenv("DATABASE_CREDENTIALS_JSON"),
	}
}

// ConfigFromEnv reads the environment and resolves it.
func ConfigFromEnv() (Config, error) {
	return RawConfigFromEnv().Resolve()
}

// Resolve applies the precedence and builds the final Config.
func (r RawConfig) Resolve() (Config, error) {
	c := Config{Host: r.Host, Port: r.Port, Name: r.Name, URI: r.URI}
	if r.URISet {
		// The URI flag is authoritative; env components and the env
		// credentials JSON are ignored. Explicit CLI user/password survive.
		c.Host, c.Port, c.Name = "", "", ""
		r.CredentialsJSON = ""
	}
	if r.CredentialsJSON != "" {
		var j struct {
			User     string `json:"user"`
			Password string `json:"password"`
		}
		if err := json.Unmarshal([]byte(r.CredentialsJSON), &j); err != nil {
			return c, fmt.Errorf("DATABASE_CREDENTIALS_JSON: %w", err)
		}
		c.User, c.Password = j.User, j.Password
	}
	if c.URI != "" {
		// mysql://user:password@host:port/dbname — fills whatever the env
		// components and credentials JSON did not provide.
		u, err := url.Parse(c.URI)
		if err != nil {
			return c, fmt.Errorf("DATABASE_URI: %w", err)
		}
		if u.User != nil {
			if c.User == "" {
				c.User = u.User.Username()
			}
			if c.Password == "" {
				c.Password, _ = u.User.Password()
			}
		}
		if c.Host == "" {
			c.Host = u.Hostname()
		}
		if c.Port == "" {
			c.Port = u.Port()
		}
		if c.Name == "" {
			c.Name = strings.TrimPrefix(u.Path, "/")
		}
	}
	// Flat CLI overrides win over the JSON credentials and URI.
	if r.UserSet {
		c.User = r.User
	}
	if r.PasswordSet {
		c.Password = r.Password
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
