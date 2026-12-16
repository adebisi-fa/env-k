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

// parseMultiFormat mirrors @core/lib/parse.ts for the JSON, YAML and dotenv
// formats.
func parseMultiFormat(text string, formats ...string) (*kvPairs, bool) {
	for _, format := range formats {
		switch format {
		case "json":
			if parsed, ok := parseJSONEnv(text); ok {
				return parsed, true
			}
		case "yaml":
			if parsed, ok := parseYAMLEnv(text); ok {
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
	// Anything that writes JSON to a file (jq, an editor, a shell redirect)
	// ends it with a newline. Trim surrounding whitespace before the brace
	// test, otherwise a trailing "\n" sends the file to the YAML and dotenv
	// branches, which reject JSON syntax -- and a perfectly valid export
	// fails to re-import. The TS side parses it via js-yaml, so trimming here
	// restores parity as well.
	text = strings.TrimSpace(text)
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

// parseYAMLEnv parses the flat string map that core's toYaml emits
// (rawEnvToYAML in coreproc/server/exportenv.go): plain scalars, quoted
// scalars including js-yaml's single-quote escaping, and literal block
// scalars. A full js-yaml clone is not warranted for environment files, which
// are flat maps; nested collections are rejected rather than misparsed.
func parseYAMLEnv(text string) (*kvPairs, bool) {
	lines := strings.Split(text, "\n")
	kv := newKVPairs()
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") ||
			trimmed == "---" || trimmed == "..." {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			return nil, false
		}
		if trimmed[0] == '{' || trimmed[0] == '[' ||
			trimmed == "-" || strings.HasPrefix(trimmed, "- ") {
			return nil, false
		}
		key, rest, ok := splitYAMLKey(trimmed)
		if !ok {
			return nil, false
		}
		rest = strings.TrimSpace(rest)
		if strings.HasPrefix(rest, "#") {
			rest = ""
		}
		var value string
		if rest == "" {
			value = ""
		} else if rest[0] == '|' || rest[0] == '>' {
			var consumed int
			value, consumed, ok = parseYAMLBlock(rest, lines[i+1:])
			if !ok {
				return nil, false
			}
			i += consumed
		} else {
			value, ok = parseYAMLScalar(rest)
			if !ok {
				return nil, false
			}
		}
		kv.Set(key, value)
	}
	return kv, len(kv.Keys) > 0
}

// splitYAMLKey finds the mapping colon outside a quoted key.
func splitYAMLKey(line string) (key, rest string, ok bool) {
	if line[0] == '\'' || line[0] == '"' {
		value, after, quoted := parseYAMLQuotedPrefix(line)
		if !quoted || after == "" || after[0] != ':' {
			return "", "", false
		}
		return value, after[1:], true
	}
	for i := 0; i < len(line); i++ {
		if line[i] != ':' {
			continue
		}
		if i+1 == len(line) || line[i+1] == ' ' || line[i+1] == '\t' {
			return strings.TrimSpace(line[:i]), line[i+1:], true
		}
	}
	return "", "", false
}

// parseYAMLScalar decodes one inline scalar and any trailing comment.
func parseYAMLScalar(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", true
	}
	if text[0] == '\'' || text[0] == '"' {
		value, after, ok := parseYAMLQuotedPrefix(text)
		if !ok {
			return "", false
		}
		after = strings.TrimSpace(after)
		if after != "" && !strings.HasPrefix(after, "#") {
			return "", false
		}
		return value, true
	}
	if text[0] == '{' || text[0] == '[' {
		return "", false
	}
	for _, marker := range []string{" #", "\t#"} {
		if idx := strings.Index(text, marker); idx >= 0 {
			text = text[:idx]
		}
	}
	return strings.TrimSpace(text), true
}

// parseYAMLQuotedPrefix decodes a leading quoted scalar and returns the text
// after its closing quote.
func parseYAMLQuotedPrefix(text string) (value, rest string, ok bool) {
	if len(text) < 2 {
		return "", "", false
	}
	quote := text[0]
	var b strings.Builder
	for i := 1; i < len(text); i++ {
		c := text[i]
		if quote == '\'' {
			if c == '\'' {
				if i+1 < len(text) && text[i+1] == '\'' {
					b.WriteByte('\'')
					i++
					continue
				}
				return b.String(), text[i+1:], true
			}
			b.WriteByte(c)
			continue
		}
		if c == '\\' {
			if i+1 >= len(text) {
				return "", "", false
			}
			i++
			switch text[i] {
			case '\\', '"', '/':
				b.WriteByte(text[i])
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			default:
				return "", "", false
			}
			continue
		}
		if c == '"' {
			return b.String(), text[i+1:], true
		}
		b.WriteByte(c)
	}
	return "", "", false
}

// parseYAMLBlock decodes a literal or folded block scalar and reports how many
// following lines it consumed.
func parseYAMLBlock(header string, rest []string) (value string, consumed int, ok bool) {
	kind := header[0]
	chomp := byte(0)
	after := header[1:]
	if after != "" {
		if after[0] != '-' && after[0] != '+' {
			return "", 0, false
		}
		chomp = after[0]
		after = after[1:]
	}
	after = strings.TrimSpace(after)
	if after != "" && !strings.HasPrefix(after, "#") {
		return "", 0, false
	}

	indent := -1
	content := []string{}
	for consumed < len(rest) {
		line := strings.TrimSuffix(rest[consumed], "\r")
		if strings.TrimSpace(line) == "" {
			content = append(content, "")
			consumed++
			continue
		}
		lead := len(line) - len(strings.TrimLeft(line, " "))
		if lead == 0 {
			break
		}
		if indent < 0 {
			indent = lead
		}
		if lead < indent {
			return "", 0, false
		}
		content = append(content, line[indent:])
		consumed++
	}
	// The outer loop re-examines the first line after the block.
	for consumed > 0 && content[len(content)-1] == "" && chomp != '+' {
		content = content[:len(content)-1]
	}
	if kind == '>' {
		content = foldYAMLLines(content)
	}
	joined := strings.Join(content, "\n")
	switch chomp {
	case '-':
		value = joined
	case '+':
		if len(content) > 0 {
			value = joined + "\n"
		}
	default:
		value = strings.TrimRight(joined, "\n")
		if value != "" {
			value += "\n"
		}
	}
	return value, consumed, true
}

func foldYAMLLines(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			if line == "" || lines[i-1] == "" {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteString(line)
	}
	return []string{b.String()}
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
