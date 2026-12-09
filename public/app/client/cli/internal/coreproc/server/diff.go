package server

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

func numberInt(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		if err == nil {
			return i, true
		}
		f, err := n.Float64()
		if err == nil {
			return int64(f), true
		}
	case int64:
		return n, true
	case int:
		return int64(n), true
	case float64:
		return int64(n), true
	}
	return 0, false
}

func nowMillis() int64 {
	return time.Now().UnixMilli()
}

// createPatch mirrors rfc6902 createPatch for the value shapes the core
// process state uses. Object keys are visited in sorted order for a stable
// patch; arrays are adjusted by length and then compared index-wise, the same
// semantics as rfc6902 (append uses the "-" pointer).
func createPatch(from, to any) []map[string]any {
	ops := []map[string]any{}
	diffValue(from, to, "", &ops)
	return ops
}

func diffValue(from, to any, path string, ops *[]map[string]any) {
	if jsonEqual(from, to) {
		return
	}
	fromMap, fromIsMap := from.(map[string]any)
	toMap, toIsMap := to.(map[string]any)
	if fromIsMap && toIsMap {
		seen := make(map[string]bool, len(toMap))
		keys := sortedKeys(fromMap)
		for _, key := range keys {
			seen[key] = true
			child := path + "/" + escapePointer(key)
			toVal, ok := toMap[key]
			if !ok {
				*ops = append(*ops, map[string]any{"op": "remove", "path": child})
				continue
			}
			diffValue(fromMap[key], toVal, child, ops)
		}
		for _, key := range sortedKeys(toMap) {
			if seen[key] {
				continue
			}
			*ops = append(*ops, map[string]any{
				"op":    "add",
				"path":  path + "/" + escapePointer(key),
				"value": toMap[key],
			})
		}
		return
	}

	fromArr, fromIsArr := from.([]any)
	toArr, toIsArr := to.([]any)
	if fromIsArr && toIsArr {
		if len(toArr) < len(fromArr) {
			for i := len(fromArr) - 1; i >= len(toArr); i-- {
				*ops = append(*ops, map[string]any{
					"op":   "remove",
					"path": path + "/" + strconv.Itoa(i),
				})
			}
		}
		common := len(fromArr)
		if len(toArr) < common {
			common = len(toArr)
		}
		for i := 0; i < common; i++ {
			diffValue(fromArr[i], toArr[i], path+"/"+strconv.Itoa(i), ops)
		}
		for i := len(fromArr); i < len(toArr); i++ {
			*ops = append(*ops, map[string]any{
				"op":    "add",
				"path":  path + "/-",
				"value": toArr[i],
			})
		}
		return
	}

	*ops = append(*ops, map[string]any{"op": "replace", "path": path, "value": to})
}

func escapePointer(s string) string {
	s = strings.ReplaceAll(s, "~", "~0")
	return strings.ReplaceAll(s, "/", "~1")
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// small maps: insertion sort keeps this allocation-free and deterministic
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}
