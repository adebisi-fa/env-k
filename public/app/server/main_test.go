package main

import (
	"flag"
	"testing"
)

func TestDBFlagPrecedence(t *testing.T) {
	t.Setenv("DATABASE_HOST", "envhost")
	t.Setenv("DATABASE_PORT", "")
	t.Setenv("DATABASE_NAME", "envdb")
	t.Setenv("DATABASE_URI", "")
	t.Setenv("DATABASE_CREDENTIALS_JSON", "")
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	f := registerDBFlags(fs)
	if err := fs.Parse([]string{"-database-host", "flaghost", "-database-user", "flaguser"}); err != nil {
		t.Fatal(err)
	}
	raw, err := f.raw(fs)
	if err != nil {
		t.Fatal(err)
	}
	c, err := raw.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "flaghost" || c.Name != "envdb" || c.User != "flaguser" {
		t.Fatalf("resolved %+v", c)
	}
}

func TestDBURIFlagConflict(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	f := registerDBFlags(fs)
	if err := fs.Parse([]string{"-database-uri", "mysql://u:p@h/db", "-database-name", "other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.raw(fs); err == nil {
		t.Fatal("URI plus components must error")
	}
}

func TestSMTPFlagValues(t *testing.T) {
	t.Setenv("SMTP_TRANSPORT_JSON", `{"host":"jsonhost","auth":{"user":"u","pass":"p"}}`)
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	f := registerSMTPFlags(fs)
	if err := fs.Parse([]string{"-smtp-host", "flaghost", "-smtp-secure"}); err != nil {
		t.Fatal(err)
	}
	v := f.values(fs)
	if !v.HostSet || v.Host != "flaghost" || !v.SecureSet || !v.Secure ||
		v.PortSet || v.UserSet || v.TransportJSON == "" {
		t.Fatalf("values %+v", v)
	}
}

func TestCheckEmailTokenValidRoute(t *testing.T) {
	route, ok := routes["CHECK_EMAIL_TOKEN_VALID"]
	if !ok || route.Handler == nil || route.Authenticated {
		t.Fatalf("CHECK_EMAIL_TOKEN_VALID route = %+v, ok=%v", route, ok)
	}
}
