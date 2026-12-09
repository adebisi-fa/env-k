package jsonpatch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func opKey(t *testing.T, o Op) string {
	t.Helper()
	b, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sortedOps(t *testing.T, ops []Op) []string {
	t.Helper()
	keys := make([]string, 0, len(ops))
	for _, o := range ops {
		keys = append(keys, opKey(t, o))
	}
	sort.Strings(keys)
	return keys
}

// TestCreatePatchGolden compares against the patch rfc6902's createPatch
// produced for the same pair of graphs (gen_patch_golden.mjs). Ops are compared
// as a set: Go visits object keys in sorted order, JS in insertion order, and
// add/remove ops on distinct keys are order-independent.
func TestCreatePatchGolden(t *testing.T) {
	dir := os.Getenv("PATCH_FIXTURE")
	if dir == "" {
		dir = filepath.Join("../../../../../scripts/parity-server/fixtures-patch")
	}
	if _, err := os.Stat(filepath.Join(dir, "patch.json")); err != nil {
		t.Skip("no patch golden; run scripts/parity-server/gen_patch_golden.mjs")
	}

	var before, after, want []byte
	var err error
	if before, err = os.ReadFile(filepath.Join(dir, "before.json")); err != nil {
		t.Fatal(err)
	}
	if after, err = os.ReadFile(filepath.Join(dir, "after.json")); err != nil {
		t.Fatal(err)
	}
	if want, err = os.ReadFile(filepath.Join(dir, "patch.json")); err != nil {
		t.Fatal(err)
	}

	var in, out any
	if err := json.Unmarshal(before, &in); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(after, &out); err != nil {
		t.Fatal(err)
	}

	var wantOps []Op
	if err := json.Unmarshal(want, &wantOps); err != nil {
		t.Fatal(err)
	}

	got := sortedOps(t, CreatePatch(in, out))
	wantKeys := sortedOps(t, wantOps)
	if len(got) != len(wantKeys) {
		t.Fatalf("%d ops, want %d", len(got), len(wantKeys))
	}
	for i := range got {
		if got[i] != wantKeys[i] {
			t.Errorf("op %d:\n got %s\nwant %s", i, got[i], wantKeys[i])
		}
	}
}

func TestCreatePatchCases(t *testing.T) {
	cases := []struct {
		name    string
		in, out string
		want    []string
	}{
		{"equal", `{"a":1}`, `{"a":1}`, nil},
		{"add key", `{"a":1}`, `{"a":1,"b":2}`,
			[]string{`{"op":"add","path":"/b","value":2}`}},
		{"remove key", `{"a":1,"b":2}`, `{"a":1}`,
			[]string{`{"op":"remove","path":"/b"}`}},
		{"replace scalar", `{"a":1}`, `{"a":"x"}`,
			[]string{`{"op":"replace","path":"/a","value":"x"}`}},
		{"nested", `{"a":{"b":{"c":1}}}`, `{"a":{"b":{"c":2}}}`,
			[]string{`{"op":"replace","path":"/a/b/c","value":2}`}},
		{"null value", `{}`, `{"a":null}`,
			[]string{`{"op":"add","path":"/a","value":null}`}},
		{"array append", `{"a":[1,2]}`, `{"a":[1,2,3]}`,
			[]string{`{"op":"add","path":"/a/-","value":3}`}},
		{"array to end", `{"a":[1,2]}`, `{"a":[1,2,3,4]}`,
			[]string{`{"op":"add","path":"/a/-","value":3}`, `{"op":"add","path":"/a/-","value":4}`}},
		{"array remove first", `{"a":[1,2]}`, `{"a":[2]}`,
			[]string{`{"op":"remove","path":"/a/0"}`}},
		{"array shift", `{"a":[1,2,3]}`, `{"a":[2,3,4]}`,
			[]string{`{"op":"remove","path":"/a/0"}`, `{"op":"add","path":"/a/-","value":4}`}},
		{"array element replaced", `{"a":[1,2]}`, `{"a":[1,3]}`,
			[]string{`{"op":"replace","path":"/a/1","value":3}`}},
		{"array of objects", `{"a":[{"x":1}]}`, `{"a":[{"x":2}]}`,
			[]string{`{"op":"replace","path":"/a/0/x","value":2}`}},
		{"type change", `{"a":{"b":1}}`, `{"a":[1]}`,
			[]string{`{"op":"replace","path":"/a","value":[1]}`}},
		{"pointer escapes", `{"a/b":{"c~d":1}}`, `{"a/b":{"c~d":2}}`,
			[]string{`{"op":"replace","path":"/a~1b/c~0d","value":2}`}},
	}
	for _, c := range cases {
		var in, out any
		if err := json.Unmarshal([]byte(c.in), &in); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(c.out), &out); err != nil {
			t.Fatal(err)
		}
		got := sortedOps(t, CreatePatch(in, out))
		want := append([]string{}, c.want...)
		sort.Strings(want)
		if len(got) != len(want) {
			t.Errorf("%s: got %v, want %v", c.name, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s op %d: got %s, want %s", c.name, i, got[i], want[i])
			}
		}
	}
}
