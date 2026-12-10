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

func TestRawConfigCLIOverrides(t *testing.T) {
	t.Setenv("DATABASE_URI", "mysql://envuser:envpass@envhost:3306/envdb")
	t.Setenv("DATABASE_CREDENTIALS_JSON", "")
	t.Setenv("DATABASE_HOST", "")
	t.Setenv("DATABASE_PORT", "")
	t.Setenv("DATABASE_NAME", "")
	raw := RawConfigFromEnv()
	raw.User, raw.UserSet = "flaguser", true
	raw.Password, raw.PasswordSet = "flagpass", true
	c, err := raw.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "envhost" || c.Name != "envdb" || c.User != "flaguser" || c.Password != "flagpass" {
		t.Fatalf("resolved %+v", c)
	}
}

func TestRawConfigURIFlagAuthoritative(t *testing.T) {
	t.Setenv("DATABASE_HOST", "envhost")
	t.Setenv("DATABASE_NAME", "envdb")
	t.Setenv("DATABASE_URI", "")
	t.Setenv("DATABASE_CREDENTIALS_JSON", `{"user":"envuser","password":"envpass"}`)
	raw := RawConfig{URI: "mysql://flaguser:flagpass@flaghost:3310/flagdb", URISet: true}
	c, err := raw.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "flaghost" || c.Port != "3310" || c.Name != "flagdb" ||
		c.User != "flaguser" || c.Password != "flagpass" {
		t.Fatalf("resolved %+v", c)
	}
}

func TestRawConfigFlagComponents(t *testing.T) {
	t.Setenv("DATABASE_HOST", "")
	t.Setenv("DATABASE_PORT", "")
	t.Setenv("DATABASE_NAME", "")
	t.Setenv("DATABASE_URI", "")
	t.Setenv("DATABASE_CREDENTIALS_JSON", "")
	raw := RawConfig{Host: "flaghost", Port: "3307", Name: "flagdb", User: "flaguser", Password: "flagpass"}
	raw.UserSet, raw.PasswordSet = true, true
	c, err := raw.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "flaghost" || c.Port != "3307" || c.Name != "flagdb" ||
		c.User != "flaguser" || c.Password != "flagpass" {
		t.Fatalf("resolved %+v", c)
	}
}
