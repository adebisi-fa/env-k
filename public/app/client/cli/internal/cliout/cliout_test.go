package cliout

import (
	"bytes"
	"strings"
	"testing"
)

func TestOutPreservesFieldOrder(t *testing.T) {
	var buf bytes.Buffer
	m := New(&buf, true, false, "")
	if err := m.Out(Object{{Key: "b", Value: 1}, {Key: "a", Value: "x"}}); err != nil {
		t.Fatal(err)
	}
	if got, want := buf.String(), "{\"ok\":true,\"b\":1,\"a\":\"x\"}\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if err := m.Out(Object{}); err == nil {
		t.Fatal("second write should fail")
	}
}

func TestOutNoopOutsideAutoMode(t *testing.T) {
	var buf bytes.Buffer
	m := New(&buf, false, false, "")
	if err := m.Out(Object{{Key: "a", Value: 1}}); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Fatalf("human mode should not emit JSON: %q", buf.String())
	}
}

func TestOutFilterAndPretty(t *testing.T) {
	var buf bytes.Buffer
	m := New(&buf, true, false, "accounts[0].name")
	if err := m.Out(Object{{Key: "accounts", Value: []any{map[string]any{"name": "parity-app"}}}}); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "parity-app\n" {
		t.Fatalf("filtered string output: %q", got)
	}

	buf.Reset()
	m = New(&buf, true, true, "")
	if err := m.Out(Object{{Key: "a", Value: 1}}); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); !strings.HasPrefix(got, "{\n  \"ok\": true,") {
		t.Fatalf("pretty output: %q", got)
	}
}

func TestFailShape(t *testing.T) {
	var buf bytes.Buffer
	m := New(&buf, true, false, "")
	m.Fail("boom")
	if got := buf.String(); got != "{\"ok\":false,\"error\":\"boom\"}\n" {
		t.Fatalf("error shape: %q", got)
	}
}
