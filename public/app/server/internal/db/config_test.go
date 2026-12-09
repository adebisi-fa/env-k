package db

import "testing"

func TestConfigFromURI(t *testing.T) {
	t.Setenv("DATABASE_URI", "mysql://user:pa%40ss@db.example.com:3310/envkey_prod")
	t.Setenv("DATABASE_CREDENTIALS_JSON", "")
	t.Setenv("DATABASE_HOST", "")
	t.Setenv("DATABASE_NAME", "")
	t.Setenv("DATABASE_PORT", "")
	c, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "db.example.com" || c.Port != "3310" ||
		c.Name != "envkey_prod" || c.User != "user" || c.Password != "pa@ss" {
		t.Fatalf("parsed %+v", c)
	}
	if got, want := c.DSN(), "user:pa@ss@tcp(db.example.com:3310)/envkey_prod?charset=utf8mb4&multiStatements=true&parseTime=true"; got != want {
		t.Fatalf("DSN = %q, want %q", got, want)
	}
}
