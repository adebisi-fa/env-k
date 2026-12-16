package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The YAML side of @core/lib/parse.ts parseYaml: FAILSAFE schema keeps scalar
// values as strings, and parseMultiFormat tries json, yaml, then env.
func TestParseYAMLFlatMapMirrorsCoreToYAML(t *testing.T) {
	text := "FOO: one\n" +
		"BAR: 'a: b'\n" +
		"MULTI: |-\n  a\n  b\n" +
		"NL: |\n  a\n  b\n" +
		"EMPTY: ''\n" +
		"QUOTED: \"a\\tb\"\n" +
		"PLAIN_HASH: say \"#hi\"\n" +
		"TRAIL: |+\n  a\n\n" +
		"'A: B': keyval\n" +
		"COMMENT: value # trailing comment\n"

	parsed, ok := parseMultiFormat(text, "json", "yaml", "env")
	if !ok {
		t.Fatal("YAML produced by core's toYaml did not parse")
	}
	want := map[string]string{
		"FOO":        "one",
		"BAR":        "a: b",
		"MULTI":      "a\nb",
		"NL":         "a\nb\n",
		"EMPTY":      "",
		"QUOTED":     "a\tb",
		"PLAIN_HASH": `say "#hi"`,
		"TRAIL":      "a\n\n",
		"A: B":       "keyval",
		"COMMENT":    "value",
	}
	for key, value := range want {
		if !parsed.Has(key) {
			t.Fatalf("missing key %q in %#v", key, parsed.Vals)
		}
		if got := parsed.Vals[key]; got != value {
			t.Fatalf("%s = %q, want %q", key, got, value)
		}
	}
}

func TestParseMultiFormatOrder(t *testing.T) {
	parsed, ok := parseMultiFormat(`{"A":"json"}`, "json", "yaml", "env")
	if !ok || parsed.Vals["A"] != "json" {
		t.Fatalf("json must win: %#v ok=%v", parsed, ok)
	}
	parsed, ok = parseMultiFormat("A: yaml\nB: 2\n", "json", "yaml", "env")
	if !ok || parsed.Vals["A"] != "yaml" || parsed.Vals["B"] != "2" {
		t.Fatalf("yaml parse = %#v ok=%v", parsed, ok)
	}
	parsed, ok = parseMultiFormat("A=dotenv\n", "json", "yaml", "env")
	if !ok || parsed.Vals["A"] != "dotenv" {
		t.Fatalf("dotenv fallback = %#v ok=%v", parsed, ok)
	}
	if _, ok := parseMultiFormat("not a map", "json", "yaml", "env"); ok {
		t.Fatal("non-map text must not parse")
	}
}

func TestEnvsExportRejectsInvalidFormat(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(Options{Out: &out, Err: &errOut}, []string{
		"envs", "export", "app", "development", "out.txt", "--format", "xml", "--json",
	})
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stdout %q stderr %q)", code, out.String(), errOut.String())
	}
	var obj map[string]any
	if err := json.Unmarshal(out.Bytes(), &obj); err != nil {
		t.Fatalf("auto-mode error is not JSON: %v (%q)", err, out.String())
	}
	msg, _ := obj["error"].(string)
	if !strings.Contains(msg, "format") {
		t.Fatalf("error = %q, want a format error", msg)
	}
}

func TestEnvsImportParsesYAML(t *testing.T) {
	kv, ok := parseMultiFormat("FOO: one\nBAR: 'two'\n", "json", "yaml", "env")
	if !ok {
		t.Fatal("YAML import text did not parse")
	}
	if kv.Vals["FOO"] != "one" || kv.Vals["BAR"] != "two" {
		t.Fatalf("parsed = %#v", kv.Vals)
	}
}

func TestEnvsImportDispatchesYAMLValues(t *testing.T) {
	file := filepath.Join(t.TempDir(), "env.yaml")
	if err := os.WriteFile(file, []byte("FOO: one\nBAR: 'a: b'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := writeState()
	var actions []logsRecordedAction
	srv := recordingCore(t, state, &actions)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"envs", "import", "parity-app", "development", file, "--json")
	if code != 0 {
		t.Fatalf("exit = %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	for _, action := range actions {
		if action.Type != "envkey/client/IMPORT_ENVIRONMENT" {
			continue
		}
		parsed, _ := action.Payload["parsed"].(map[string]any)
		if parsed["FOO"] != "one" || parsed["BAR"] != "a: b" {
			t.Fatalf("import payload = %#v", parsed)
		}
		return
	}
	t.Fatalf("IMPORT_ENVIRONMENT was not dispatched: %#v", actions)
}

// Anything that writes JSON to a file ends it with a newline, jq included.
// Before this was handled, a valid export failed to re-import and the parse
// error printed the file's contents -- secrets included.
func TestEnvsImportAcceptsJSONWithTrailingNewline(t *testing.T) {
	file := filepath.Join(t.TempDir(), "env.json")
	body := "{\n  \"FOO\": \"one\",\n  \"PEM\": \"-----BEGIN KEY-----\\nAAA\\n-----END KEY-----\"\n}\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	state := writeState()
	var actions []logsRecordedAction
	srv := recordingCore(t, state, &actions)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"envs", "import", "parity-app", "development", file, "--json")
	if code != 0 {
		t.Fatalf("exit = %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	for _, action := range actions {
		if action.Type != "envkey/client/IMPORT_ENVIRONMENT" {
			continue
		}
		parsed, _ := action.Payload["parsed"].(map[string]any)
		if parsed["FOO"] != "one" {
			t.Fatalf("FOO = %#v", parsed["FOO"])
		}
		if parsed["PEM"] != "-----BEGIN KEY-----\nAAA\n-----END KEY-----" {
			t.Fatalf("multiline value did not survive: %#v", parsed["PEM"])
		}
		return
	}
	t.Fatalf("IMPORT_ENVIRONMENT was not dispatched: %#v", actions)
}

func TestEnvsImportDoesNotEchoFileOnParseFailure(t *testing.T) {
	secret := "SUPERSECRETVALUE123"
	file := filepath.Join(t.TempDir(), "env.txt")
	if err := os.WriteFile(file, []byte("not a format at all "+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := writeState()
	var actions []logsRecordedAction
	srv := recordingCore(t, state, &actions)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"envs", "import", "parity-app", "development", file, "--json")
	if code == 0 {
		t.Fatal("expected a parse failure")
	}
	out := stdout + stderr
	if strings.Contains(out, secret) {
		t.Fatalf("parse error echoed file contents: %q", out)
	}
	if !strings.Contains(out, "Contents are not shown") {
		t.Fatalf("unexpected error text: %q", out)
	}
}
