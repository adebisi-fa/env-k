package coreproc

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// ApplyPatch applies an RFC-6902 JSON patch (the shape rfc6902 `createPatch`
// emits and the core process stores in pending env updates) to a decoded JSON
// document. Only the operations that can appear in pending EnvWithMeta patches
// are needed by the read layer, but all six standard ops are implemented so
// later commands can reuse this.
func ApplyPatch(doc any, patch json.RawMessage) (any, error) {
	if len(patch) == 0 || string(patch) == "null" {
		return doc, nil
	}
	var ops []struct {
		Op    string          `json:"op"`
		Path  string          `json:"path"`
		From  string          `json:"from"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(patch, &ops); err != nil {
		return doc, fmt.Errorf("invalid JSON patch: %w", err)
	}
	for _, op := range ops {
		var err error
		switch op.Op {
		case "add":
			var value any
			if len(op.Value) > 0 {
				if err := json.Unmarshal(op.Value, &value); err != nil {
					return doc, err
				}
			}
			doc, err = patchAdd(doc, op.Path, value)
		case "remove":
			doc, err = patchRemove(doc, op.Path)
		case "replace":
			var value any
			if err := json.Unmarshal(op.Value, &value); err != nil {
				return doc, err
			}
			doc, err = patchReplace(doc, op.Path, value)
		case "move":
			var value any
			value, doc, err = patchGet(doc, op.From)
			if err == nil {
				doc, err = patchRemove(doc, op.From)
			}
			if err == nil {
				doc, err = patchAdd(doc, op.Path, value)
			}
		case "copy":
			var value any
			value, doc, err = patchGet(doc, op.From)
			if err == nil {
				doc, err = patchAdd(doc, op.Path, value)
			}
		case "test":
			var value any
			if err := json.Unmarshal(op.Value, &value); err != nil {
				return doc, err
			}
			var got any
			got, doc, err = patchGet(doc, op.Path)
			if err == nil && !reflect.DeepEqual(got, value) {
				return doc, fmt.Errorf("JSON patch test failed at %s", op.Path)
			}
		default:
			return doc, fmt.Errorf("unsupported JSON patch op %q", op.Op)
		}
		if err != nil {
			return doc, err
		}
	}
	return doc, nil
}

func patchTokens(path string) ([]string, error) {
	if path == "" {
		return nil, nil
	}
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("invalid JSON pointer %q", path)
	}
	parts := strings.Split(path[1:], "/")
	for i, part := range parts {
		part = strings.ReplaceAll(part, "~1", "/")
		part = strings.ReplaceAll(part, "~0", "~")
		parts[i] = part
	}
	return parts, nil
}

func patchGet(doc any, path string) (any, any, error) {
	tokens, err := patchTokens(path)
	if err != nil {
		return nil, doc, err
	}
	cur := doc
	for _, token := range tokens {
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[token]
			if !ok {
				return nil, doc, fmt.Errorf("JSON pointer %q not found", path)
			}
			cur = next
		case []any:
			i, err := strconv.Atoi(token)
			if err != nil || i < 0 || i >= len(node) {
				return nil, doc, fmt.Errorf("JSON pointer %q: bad array index %q", path, token)
			}
			cur = node[i]
		default:
			return nil, doc, fmt.Errorf("JSON pointer %q traverses a scalar", path)
		}
	}
	return cur, doc, nil
}

func patchAdd(doc any, path string, value any) (any, error) {
	tokens, err := patchTokens(path)
	if err != nil {
		return doc, err
	}
	if len(tokens) == 0 {
		return value, nil
	}
	parent, err := patchParent(&doc, tokens)
	if err != nil {
		return doc, err
	}
	last := tokens[len(tokens)-1]
	switch node := parent.(type) {
	case map[string]any:
		node[last] = value
		return doc, nil
	case []any:
		if last == "-" {
			node = append(node, value)
			return patchSetParent(doc, tokens, node)
		}
		i, err := strconv.Atoi(last)
		if err != nil || i < 0 || i > len(node) {
			return doc, fmt.Errorf("JSON patch add: bad array index %q", last)
		}
		node = append(node, nil)
		copy(node[i+1:], node[i:])
		node[i] = value
		return patchSetParent(doc, tokens, node)
	default:
		return doc, fmt.Errorf("JSON patch add: parent is not a container")
	}
}

func patchRemove(doc any, path string) (any, error) {
	tokens, err := patchTokens(path)
	if err != nil {
		return doc, err
	}
	if len(tokens) == 0 {
		return nil, nil
	}
	parent, err := patchParent(&doc, tokens)
	if err != nil {
		return doc, err
	}
	last := tokens[len(tokens)-1]
	switch node := parent.(type) {
	case map[string]any:
		delete(node, last)
		return doc, nil
	case []any:
		i, err := strconv.Atoi(last)
		if err != nil || i < 0 || i >= len(node) {
			return doc, fmt.Errorf("JSON patch remove: bad array index %q", last)
		}
		node = append(node[:i], node[i+1:]...)
		return patchSetParent(doc, tokens, node)
	default:
		return doc, fmt.Errorf("JSON patch remove: parent is not a container")
	}
}

func patchReplace(doc any, path string, value any) (any, error) {
	tokens, err := patchTokens(path)
	if err != nil {
		return doc, err
	}
	if len(tokens) == 0 {
		return value, nil
	}
	parent, err := patchParent(&doc, tokens)
	if err != nil {
		return doc, err
	}
	last := tokens[len(tokens)-1]
	switch node := parent.(type) {
	case map[string]any:
		if _, ok := node[last]; !ok {
			return doc, fmt.Errorf("JSON pointer %q not found", path)
		}
		node[last] = value
		return doc, nil
	case []any:
		i, err := strconv.Atoi(last)
		if err != nil || i < 0 || i >= len(node) {
			return doc, fmt.Errorf("JSON patch replace: bad array index %q", last)
		}
		node[i] = value
		return doc, nil
	default:
		return doc, fmt.Errorf("JSON patch replace: parent is not a container")
	}
}

func patchParent(doc *any, tokens []string) (any, error) {
	parent, _, err := patchGet(*doc, encodePointer(tokens[:len(tokens)-1]))
	return parent, err
}

func patchSetParent(doc any, tokens []string, value any) (any, error) {
	if len(tokens) <= 1 {
		// The container is the document root (top-level array).
		return value, nil
	}
	parentPath := encodePointer(tokens[:len(tokens)-2])
	parent, _, err := patchGet(doc, parentPath)
	if err != nil {
		return doc, err
	}
	key := tokens[len(tokens)-2]
	switch node := parent.(type) {
	case map[string]any:
		node[key] = value
	case []any:
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i >= len(node) {
			return doc, fmt.Errorf("JSON patch: bad parent array index %q", key)
		}
		node[i] = value
	}
	return doc, nil
}

func encodePointer(tokens []string) string {
	out := ""
	for _, token := range tokens {
		token = strings.ReplaceAll(token, "~", "~0")
		token = strings.ReplaceAll(token, "/", "~1")
		out += "/" + token
	}
	return out
}
