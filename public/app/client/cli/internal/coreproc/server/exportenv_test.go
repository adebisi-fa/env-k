package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// js-yaml v3 safeDump outputs for the same flat map (generated with node).
func TestYamlScalarMatchesJsYaml(t *testing.T) {
	cases := map[string]string{
		"one":        "K: one\n",
		"":           "K: ''\n",
		" a ":        "K: ' a '\n",
		"a: b":       "K: 'a: b'\n",
		"123":        "K: '123'\n",
		"1.5":        "K: '1.5'\n",
		"true":       "K: 'true'\n",
		"null":       "K: 'null'\n",
		"yes":        "K: 'yes'\n",
		"~":          "K: '~'\n",
		"- x":        "K: '- x'\n",
		"a,b":        "K: 'a,b'\n",
		"0x1f":       "K: '0x1f'\n",
		"2020-01-01": "K: '2020-01-01'\n",
		"it's":       "K: it's\n",
		"say \"hi\"": "K: say \"hi\"\n",
		"héllo":      "K: héllo\n",
		"a\nb":       "K: |-\n  a\n  b\n",
		"a\nb\n":     "K: |\n  a\n  b\n",
		"a\tb":       "K: \"a\\tb\"\n",
	}
	for value, want := range cases {
		got := rawEnvToYAML(map[string]any{"K": value})
		if got != want {
			t.Fatalf("yaml %q = %q, want %q", value, got, want)
		}
	}
}

func TestDotEnvFormat(t *testing.T) {
	cases := []struct{ value, want string }{
		{"one", "FOO='one'"},
		{"", "FOO="},
		{"it's", "FOO='it\\'s'"},
	}
	for _, c := range cases {
		if got := rawEnvToDotEnv(map[string]any{"FOO": c.value}); got != c.want {
			t.Fatalf("dotenv %q = %q, want %q", c.value, got, c.want)
		}
	}
}

func TestRawEnvResolvesInheritance(t *testing.T) {
	f := loadedEnvFixture(t)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["env-2"] = map[string]any{
		"type": "environment", "id": "env-2", "envParentId": testAppID,
		"environmentRoleId": "env-role-1", "envUpdatedAt": 100,
	}
	envs := asMap(f.store.accountState(testUserID)["envs"])
	envs[envComposite("env-2", "env")] = map[string]any{
		"key": "env2key", "env": map[string]any{"FOO": map[string]any{"inheritsEnvironmentId": testEnvID}},
	}
	raw, err := f.store.rawEnv(testUserID, "env-2", false)
	if err != nil {
		t.Fatal(err)
	}
	if asString(raw["FOO"]) != "one" {
		t.Fatalf("inherited FOO = %v", raw["FOO"])
	}
}

func TestExportEnvironmentWritesFile(t *testing.T) {
	f := loadedEnvFixture(t)
	path := filepath.Join(t.TempDir(), "env.json")
	err := f.store.writeEnvironmentExport(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID,
		"filePath": path, "format": "json",
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatal(err)
	}
	if asString(parsed["FOO"]) != "one" {
		t.Fatalf("export content = %s", data)
	}

	path = filepath.Join(t.TempDir(), "env.env")
	if err := f.store.writeEnvironmentExport(testUserID, map[string]any{
		"envParentId": testAppID, "environmentId": testEnvID,
		"filePath": path, "format": "env",
	}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "FOO='one'" {
		t.Fatalf("dotenv export = %q", data)
	}
}
