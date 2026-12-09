// Package jsonpatch generates RFC 6902 patches, a port of the rfc6902 npm
// package's createPatch (diff.js) — the shape every graph action answers with.
//
// Object key order differs from the JS (Go maps are unordered, so keys are
// visited sorted). The patch is equivalent: add/remove ops on distinct object
// keys are order-independent, and array ops keep the library's exact ordering.
package jsonpatch

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// Op is one RFC 6902 operation. Remove ops carry no value.
type Op struct {
	Op    string
	Path  string
	Value any
	Has   bool
}

func (o Op) MarshalJSON() ([]byte, error) {
	if !o.Has {
		return json.Marshal(struct {
			Op   string `json:"op"`
			Path string `json:"path"`
		}{o.Op, o.Path})
	}
	return json.Marshal(struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value"`
	}{o.Op, o.Path, o.Value})
}

// CreatePatch returns the operations that turn input into output.
func CreatePatch(input, output any) []Op {
	return diffAny(normalize(input), normalize(output), "")
}

// normalize re-materialises typed inputs (map[string]map[string]any, int64,
// json.RawMessage ...) as the plain decoded JSON shapes rfc6902 diffs. Without
// it a typed map is "other" to objectType and the patch degenerates into a
// whole-graph root replace, which immer cannot apply to its draft root.
// ponytail: two JSON round trips per diff; revisit with reflection if this ever
// shows up in profiles.
func normalize(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return v
	}
	return out
}

// UnmarshalJSON reads a patch as it was serialized, so a test can compare
// against a captured patch: "value" is only present on add/replace ops.
func (o *Op) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if err := json.Unmarshal(raw["op"], &o.Op); err != nil {
		return err
	}
	if err := json.Unmarshal(raw["path"], &o.Path); err != nil {
		return err
	}
	if v, ok := raw["value"]; ok {
		o.Has = true
		return json.Unmarshal(v, &o.Value)
	}
	return nil
}

// add appends a JSON Pointer token, escaping ~ and / as RFC 6901 requires.
func add(ptr, token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	token = strings.ReplaceAll(token, "/", "~1")
	return ptr + "/" + token
}

func objectType(v any) string {
	switch v.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	}
	return "other"
}

// strictEqual is JS === for JSON values: reference equality for objects and
// arrays is never observable here (a structural diff of equal values is empty),
// so only primitives need the fast path.
func strictEqual(a, b any) bool {
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case nil:
		return b == nil
	}
	return false
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// subtract: keys in minuend that are not in subtrahend.
func subtract(minuend, subtrahend map[string]any) []string {
	in := map[string]bool{}
	var out []string
	for _, k := range sortedKeys(minuend) {
		in[k] = true
		out = append(out, k)
	}
	for k := range subtrahend {
		if in[k] {
			delete(in, k)
		}
	}
	kept := out[:0]
	for _, k := range out {
		if in[k] {
			kept = append(kept, k)
		}
	}
	return kept
}

func diffObjects(input, output map[string]any, ptr string) []Op {
	var ops []Op
	for _, key := range subtract(input, output) {
		ops = append(ops, Op{Op: "remove", Path: add(ptr, key)})
	}
	for _, key := range subtract(output, input) {
		ops = append(ops, Op{Op: "add", Path: add(ptr, key), Value: output[key], Has: true})
	}
	for _, key := range sortedKeys(input) {
		if _, ok := output[key]; !ok {
			continue
		}
		ops = append(ops, diffAny(input[key], output[key], add(ptr, key))...)
	}
	return ops
}

type arrOp struct {
	op       string // add | remove | replace
	index    int
	value    any
	original any
}

type arrState struct {
	ops  []arrOp
	cost int
}

// diffArrays is the library's Levenshtein edit script, then the padding pass
// that turns edit indices into paths valid against the mutating document.
func diffArrays(input, output []any, ptr string) []Op {
	memo := map[string]arrState{"0,0": {}}
	var dist func(i, j int) arrState
	dist = func(i, j int) arrState {
		key := strconv.Itoa(i) + "," + strconv.Itoa(j)
		if s, ok := memo[key]; ok {
			return s
		}
		var memoized arrState
		if i > 0 && j > 0 && len(diffAny(input[i-1], output[j-1], "")) == 0 {
			memoized = dist(i-1, j-1)
		} else {
			var alts []arrState
			if i > 0 {
				base := dist(i-1, j)
				alts = append(alts, arrState{append(append([]arrOp{}, base.ops...),
					arrOp{op: "remove", index: i - 1}), base.cost + 1})
			}
			if j > 0 {
				base := dist(i, j-1)
				alts = append(alts, arrState{append(append([]arrOp{}, base.ops...),
					arrOp{op: "add", index: i - 1, value: output[j-1]}), base.cost + 1})
			}
			if i > 0 && j > 0 {
				base := dist(i-1, j-1)
				alts = append(alts, arrState{append(append([]arrOp{}, base.ops...),
					arrOp{op: "replace", index: i - 1, original: input[i-1], value: output[j-1]}), base.cost + 1})
			}
			sort.SliceStable(alts, func(a, b int) bool { return alts[a].cost < alts[b].cost })
			memoized = alts[0]
		}
		memo[key] = memoized
		return memoized
	}

	ops := dist(len(input), len(output)).ops
	var out []Op
	padding := 0
	for _, ao := range ops {
		switch ao.op {
		case "add":
			padded := ao.index + 1 + padding
			token := "-"
			if padded < len(input)+padding {
				token = strconv.Itoa(padded)
			}
			out = append(out, Op{Op: "add", Path: add(ptr, token), Value: ao.value, Has: true})
			padding++
		case "remove":
			out = append(out, Op{Op: "remove", Path: add(ptr, strconv.Itoa(ao.index+padding))})
			padding--
		default:
			out = append(out, diffAny(ao.original, ao.value,
				add(ptr, strconv.Itoa(ao.index+padding)))...)
		}
	}
	return out
}

func diffAny(input, output any, ptr string) []Op {
	if strictEqual(input, output) {
		return nil
	}
	if objectType(input) == "array" && objectType(output) == "array" {
		return diffArrays(input.([]any), output.([]any), ptr)
	}
	if objectType(input) == "object" && objectType(output) == "object" {
		return diffObjects(input.(map[string]any), output.(map[string]any), ptr)
	}
	return []Op{{Op: "replace", Path: ptr, Value: output, Has: true}}
}
