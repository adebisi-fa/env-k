package cmd

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// kvPairs is an insertion-ordered key/value map.
type kvPairs struct {
	Keys []string
	Vals map[string]string
}

func newKVPairs() *kvPairs { return &kvPairs{Vals: map[string]string{}} }

func (kv *kvPairs) Set(key, value string) {
	if _, ok := kv.Vals[key]; !ok {
		kv.Keys = append(kv.Keys, key)
	}
	kv.Vals[key] = value
}

func (kv *kvPairs) Has(key string) bool {
	_, ok := kv.Vals[key]
	return ok
}

// parseMultiFormat mirrors @core/lib/parse.ts for the JSON and dotenv formats.
// (The YAML parser is not ported; formats lists in the CLI commands only use
// json/env.)
func parseMultiFormat(text string, formats ...string) (*kvPairs, bool) {
	for _, format := range formats {
		switch format {
		case "json":
			if parsed, ok := parseJSONEnv(text); ok {
				return parsed, true
			}
		case "env":
			if parsed, ok := parseDotenv(text); ok {
				return parsed, true
			}
		}
	}
	return nil, false
}

func parseJSONEnv(text string) (*kvPairs, bool) {
	if !strings.HasPrefix(text, "{") || !strings.HasSuffix(text, "}") {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(text))
	tok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, false
	}
	kv := newKVPairs()
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, false
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, false
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, false
		}
		kv.Set(key, stringifyValue(value))
	}
	return kv, true
}

func stringifyValue(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	if value == nil {
		return "null"
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return ""
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

var (
	dotenvLineRe  = regexp.MustCompile(`^\s*([\w.\-]+)\s*=\s*(.*)?\s*$`)
	dotenvQuoteRe = regexp.MustCompile(`^['"]|['"]$`)
)

func parseDotenv(text string) (*kvPairs, bool) {
	kv := newKVPairs()
	for _, line := range strings.Split(text, "\n") {
		m := dotenvLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key := m[1]
		value := m[2]
		if len(value) > 0 && value[0] == '"' && value[len(value)-1] == '"' {
			value = strings.ReplaceAll(value, `\n`, "\n")
		}
		value = dotenvQuoteRe.ReplaceAllString(value, "")
		value = strings.TrimSpace(value)
		kv.Set(key, value)
	}
	return kv, len(kv.Keys) > 0
}
