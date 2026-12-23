// Package cliout mirrors the TS CLI's auto-mode output conventions.
//
// TS oracle: public/app/client/cli/src/lib/console_io.ts. Auto mode is enabled
// by --json, --json-pretty, --cli-envkey, or the CLI_ENVKEY environment
// variable. In auto mode the CLI writes exactly one JSON object to stdout,
// shaped {"ok": <bool>, ...fields}, and suppresses human output and prompts.
// An error object carries "error" instead of the success fields.
package cliout

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Field is one key/value pair of an output object. Order is preserved so the
// Go CLI can match the TS CLI's insertion order byte-for-byte in parity cases.
type Field struct {
	Key   string
	Value any
}

// Object is an ordered JSON object.
type Object []Field

// MarshalJSON writes the fields in slice order.
func (o Object) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := marshalValue(f.Key)
		if err != nil {
			return nil, err
		}
		value, err := marshalValue(f.Value)
		if err != nil {
			return nil, fmt.Errorf("cliout: field %q: %w", f.Key, err)
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(value)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// marshalValue mirrors JSON.stringify: no HTML escaping (\u003c for "<" etc.)
// and compact output. The TS CLI reserializes parsed state, so <, > and & in
// user data must survive byte-for-byte after normalization.
func marshalValue(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// Mode is per-invocation auto-mode state.
type Mode struct {
	out     io.Writer
	enabled bool
	pretty  bool
	path    string
	wrote   bool
}

// New returns an auto-mode state. filterPath is the TS --json-path value.
func New(out io.Writer, enabled, pretty bool, filterPath string) *Mode {
	if out == nil {
		out = io.Discard
	}
	return &Mode{out: out, enabled: enabled, pretty: pretty, path: filterPath}
}

// IsAuto reports whether auto mode is active.
func (m *Mode) IsAuto() bool { return m.enabled }

// HasWritten reports whether the single auto-mode write has happened.
func (m *Mode) HasWritten() bool { return m.wrote }

// Out writes a success object. It is a no-op outside auto mode. Writing twice
// is a contract violation (TS exits 1), reported to the caller.
func (m *Mode) Out(fields Object) error {
	if !m.enabled {
		return nil
	}
	if m.wrote {
		return fmt.Errorf("auto-mode wrote more than once")
	}
	m.wrote = true

	withOK := make(Object, 0, len(fields)+1)
	withOK = append(withOK, Field{Key: "ok", Value: true})
	withOK = append(withOK, fields...)

	if m.path == "" {
		return writeJSON(m.out, withOK, m.pretty)
	}

	raw, err := marshalValue(withOK)
	if err != nil {
		return err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return err
	}
	value, ok := GetPath(generic, m.path)
	if !ok {
		return fmt.Errorf("json path %q not found", m.path)
	}
	if s, isString := value.(string); isString {
		_, err := fmt.Fprintln(m.out, s)
		return err
	}
	return writeJSON(m.out, value, m.pretty)
}

// Fail writes the auto-mode command-error object. Outside auto mode it is a
// no-op and the caller prints the human error to stderr.
func (m *Mode) Fail(message string) {
	m.fail("error", message)
}

// FailMessage writes a parser/validation failure the way yargs' failFn does:
// {"ok":false,"message":...}. Command failures keep the "error" key.
func (m *Mode) FailMessage(message string) {
	m.fail("message", message)
}

func (m *Mode) fail(key, message string) {
	if !m.enabled || m.wrote {
		return
	}
	m.wrote = true
	_ = writeJSON(m.out, Object{
		{Key: "ok", Value: false},
		{Key: key, Value: message},
	}, m.pretty)
}

// GetPath resolves a lodash-style path ("apps[0].name") against decoded JSON.
func GetPath(value any, path string) (any, bool) {
	if path == "" {
		return value, true
	}
	cur := value
	i := 0
	for i < len(path) {
		if path[i] == '.' {
			i++
			continue
		}
		if path[i] == '[' {
			end := strings.IndexByte(path[i:], ']')
			if end < 0 {
				return nil, false
			}
			n, err := strconv.Atoi(path[i+1 : i+end])
			if err != nil || n < 0 {
				return nil, false
			}
			list, ok := cur.([]any)
			if !ok || n >= len(list) {
				return nil, false
			}
			cur = list[n]
			i += end + 1
			continue
		}
		start := i
		for i < len(path) && path[i] != '.' && path[i] != '[' {
			i++
		}
		key := path[start:i]
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		next, exists := obj[key]
		if !exists {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func writeJSON(w io.Writer, value any, pretty bool) error {
	var (
		encoded []byte
		err     error
	)
	if pretty {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err = enc.Encode(value); err == nil {
			encoded = bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
		}
	} else {
		encoded, err = marshalValue(value)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(encoded))
	return err
}
