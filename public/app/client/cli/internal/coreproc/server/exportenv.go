package server

// EXPORT_ENVIRONMENT (task 7.3c): resolve the raw environment value (following
// inheritance overrides) and write it as json / json-pretty / yaml / dotenv to
// the caller-supplied path (core_process handlers/export.ts +
// core/src/lib/client/envs.ts getRawEnv/getRawEnvWithAncestors +
// core/src/lib/parse toDotEnv/toYaml).

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const actionExportEnvironment = "envkey/client/EXPORT_ENVIRONMENT"

// keyableEnvOwn is getKeyableEnv: the environment's own variables (no parent
// merge for sub environments).
func (s *stateStore) keyableEnvOwn(accountID, envID string, pending bool) (map[string]any, error) {
	if pending {
		env, err := s.pendingEnvWithMeta(accountID, envID)
		if err != nil {
			return nil, err
		}
		return asMap(env["variables"]), nil
	}
	env, err := s.envBase(accountID, envID)
	if err != nil {
		return nil, err
	}
	return asMap(env["variables"]), nil
}

// inheritanceOverrides mirrors getInheritanceOverrides: for each inheriting
// environment, the values the chain resolves to (the composite override wins
// when the inheriting env has no value for the key).
func (s *stateStore) inheritanceOverrides(accountID, envID string, pending bool, forInheritsID string) (map[string]map[string]any, error) {
	graph := s.graph(accountID)
	env := asMap(graph[envID])
	vars, err := s.keyableEnvOwn(accountID, envID, pending)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]any{}
	for key, raw := range vars {
		cell := asMap(raw)
		current := asString(cell["inheritsEnvironmentId"])
		for current != "" {
			inheritsVars, err := s.keyableEnvOwn(accountID, current, pending)
			if err != nil {
				return nil, err
			}
			val := asMap(inheritsVars[key])
			if val == nil || len(val) == 0 {
				composite := configComposite(envID, "env", current)
				if overrides := asMap(s.envEntry(accountID, composite)); overrides != nil {
					val = asMap(asMap(overrides["env"])[key])
				}
			}
			if (val == nil || len(val) == 0) && truthy(env["isSub"]) {
				val = map[string]any{"isUndefined": true}
			}
			if val != nil {
				byKey := out[current]
				if byKey == nil {
					byKey = map[string]any{}
					out[current] = byKey
				}
				byKey[key] = val
			}
			current = asString(val["inheritsEnvironmentId"])
		}
	}
	if forInheritsID != "" {
		if filtered, ok := out[forInheritsID]; ok {
			return map[string]map[string]any{forInheritsID: filtered}, nil
		}
		return map[string]map[string]any{}, nil
	}
	return out, nil
}

// rawEnv mirrors getRawEnv.
func (s *stateStore) rawEnv(accountID, envID string, pending bool) (map[string]any, error) {
	res := map[string]any{}
	vars, err := s.keyableEnvOwn(accountID, envID, pending)
	if err != nil {
		return nil, err
	}
	env := asMap(s.graph(accountID)[envID])
	if env == nil {
		// locals: plain values
		for key, raw := range vars {
			if val := asMap(raw)["val"]; val != nil {
				res[key] = val
			}
		}
		return res, nil
	}
	overrides, err := s.inheritanceOverrides(accountID, envID, pending, "")
	if err != nil {
		return nil, err
	}
	for key, raw := range vars {
		cell := asMap(raw)
		if inheritsID := asString(cell["inheritsEnvironmentId"]); inheritsID != "" {
			inherited := map[string]any{"inheritsEnvironmentId": inheritsID}
			for inherited != nil && asString(inherited["inheritsEnvironmentId"]) != "" {
				byKey := overrides[asString(inherited["inheritsEnvironmentId"])]
				if byKey == nil {
					inherited = nil
					break
				}
				inherited = asMap(byKey[key])
			}
			if inherited != nil && inherited["val"] != nil {
				res[key] = inherited["val"]
			}
		} else if cell["val"] != nil {
			res[key] = cell["val"]
		}
	}
	return res, nil
}

func mergeRaw(dst, src map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range dst {
		out[k] = v
	}
	for k, v := range src {
		out[k] = v
	}
	return out
}

// rawEnvWithAncestors mirrors getRawEnvWithAncestors.
func (s *stateStore) rawEnvWithAncestors(accountID, envParentID, envID string, pending bool) (map[string]any, error) {
	graph := s.graph(accountID)
	envParent := asMap(graph[envParentID])
	environment := asMap(graph[envID])

	baseEnv := map[string]any{}
	overrides := map[string]any{}

	if environment != nil {
		var baseEnvironment, subEnvironment map[string]any
		if truthy(environment["isSub"]) {
			baseEnvironment = asMap(graph[asString(environment["parentEnvironmentId"])])
			subEnvironment = environment
		} else {
			baseEnvironment = environment
		}

		var connectedEnvironments []string
		if asString(envParent["type"]) == "app" {
			connectedBase := s.connectedBlockEnvIDs(accountID, envParentID, "", asString(baseEnvironment["id"]))
			connectedSub := []string{}
			if subEnvironment != nil {
				connectedSub = s.connectedBlockEnvIDs(accountID, envParentID, "", asString(subEnvironment["id"]))
			}
			// Group by (envParentId|environmentRoleId) and flatten in order.
			seen := map[string]bool{}
			for _, id := range append(connectedBase, connectedSub...) {
				env := asMap(graph[id])
				if env == nil {
					continue
				}
				key := asString(env["envParentId"]) + "|" + asString(env["environmentRoleId"])
				if seen[key] {
					continue
				}
				seen[key] = true
				connectedEnvironments = append(connectedEnvironments, id)
			}
		}
		for _, id := range connectedEnvironments {
			env := asMap(graph[id])
			raw, err := s.rawEnv(accountID, id, pending)
			if err != nil {
				return nil, err
			}
			baseEnv = mergeRaw(baseEnv, raw)
			_ = env
		}
		raw, err := s.rawEnv(accountID, asString(baseEnvironment["id"]), pending)
		if err != nil {
			return nil, err
		}
		baseEnv = mergeRaw(baseEnv, raw)
		if subEnvironment != nil {
			raw, err := s.rawEnv(accountID, asString(subEnvironment["id"]), pending)
			if err != nil {
				return nil, err
			}
			baseEnv = mergeRaw(baseEnv, raw)
		}
	} else {
		localsUserID := ""
		if parts := strings.SplitN(envID, "|", 2); len(parts) == 2 {
			localsUserID = parts[1]
		}
		// Locals: connected blocks' same-user locals first, then the app/env
		// locals that the env parent's role declares.
		for _, block := range s.connectedBlockIDs(accountID, envParentID) {
			raw, err := s.rawEnv(accountID, block+"|"+localsUserID, pending)
			if err != nil {
				return nil, err
			}
			overrides = mergeRaw(overrides, raw)
		}
		var localsEnvironment map[string]any
		for _, env := range s.environmentsForParent(accountID, envParentID) {
			role := asMap(graph[asString(env["environmentRoleId"])])
			if truthy(role["hasLocalKeys"]) {
				localsEnvironment = asMap(env)
				break
			}
		}
		if localsEnvironment != nil && asString(envParent["type"]) == "app" {
			for _, id := range s.connectedBlockEnvIDs(accountID, envParentID, "", asString(localsEnvironment["id"])) {
				raw, err := s.rawEnv(accountID, id, pending)
				if err != nil {
					return nil, err
				}
				baseEnv = mergeRaw(baseEnv, raw)
			}
		}
		if localsEnvironment != nil {
			raw, err := s.rawEnv(accountID, asString(localsEnvironment["id"]), pending)
			if err != nil {
				return nil, err
			}
			baseEnv = mergeRaw(baseEnv, raw)
		}
		own, err := s.rawEnv(accountID, envID, pending)
		if err != nil {
			return nil, err
		}
		overrides = mergeRaw(overrides, own)
	}
	return mergeRaw(baseEnv, overrides), nil
}

func (s *stateStore) environmentsForParent(accountID, envParentID string) []map[string]any {
	var out []map[string]any
	for _, raw := range s.graph(accountID) {
		env := asMap(raw)
		if env != nil && asString(env["type"]) == "environment" && asString(env["envParentId"]) == envParentID {
			out = append(out, env)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ai, _ := numberInt(out[i]["createdAt"])
		aj, _ := numberInt(out[j]["createdAt"])
		return ai < aj
	})
	return out
}

func (s *stateStore) connectedBlockIDs(accountID, appID string) []string {
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return nil
	}
	var out []string
	for _, block := range graph.ConnectedBlocksForApp(appID) {
		out = append(out, block.ID)
	}
	return out
}

func (s *stateStore) connectedBlockEnvIDs(accountID, appID, blockID, environmentID string) []string {
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return nil
	}
	var out []string
	for _, env := range graph.ConnectedBlockEnvironmentsForApp(appID, blockID, environmentID, "") {
		out = append(out, env.ID)
	}
	return out
}

// writeEnvironmentExport mirrors the handler: resolve, serialize, write.
func (s *stateStore) writeEnvironmentExport(accountID string, payload map[string]any) error {
	envParentID := asString(payload["envParentId"])
	envID := asString(payload["environmentId"])
	filePath := asString(payload["filePath"])
	if envParentID == "" || envID == "" || filePath == "" {
		return errors.New("invalid EXPORT_ENVIRONMENT payload")
	}
	pending, _ := payload["pending"].(bool)
	includeAncestors, _ := payload["includeAncestors"].(bool)
	var raw map[string]any
	var err error
	if includeAncestors {
		raw, err = s.rawEnvWithAncestors(accountID, envParentID, envID, pending)
	} else {
		raw, err = s.rawEnv(accountID, envID, pending)
	}
	if err != nil {
		return err
	}
	txt, err := rawEnvToTxt(raw, asString(payload["format"]))
	if err != nil {
		return err
	}
	return os.WriteFile(filePath, []byte(txt), 0o644)
}

// rawEnvToTxt mirrors core/src/lib/parse rawEnvToTxt.
func rawEnvToTxt(raw map[string]any, format string) (string, error) {
	switch format {
	case "json":
		out, err := jsonNoHTML(raw)
		return string(out), err
	case "json-pretty":
		out, err := json.MarshalIndent(raw, "", "  ")
		return string(out), err
	case "yaml":
		return rawEnvToYAML(raw), nil
	case "env":
		return rawEnvToDotEnv(raw), nil
	}
	return "", errors.New("unsupported format")
}

// sortKeys keeps Go's map iteration deterministic (TS preserves insertion
// order; key order in the exported file is not part of the wire contract).
func sortKeys(raw map[string]any) []string {
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func rawEnvToDotEnv(raw map[string]any) string {
	var parts []string
	for _, key := range sortKeys(raw) {
		value := asString(raw[key])
		if value == "" && raw[key] != "" {
			continue
		}
		if value == "" {
			parts = append(parts, key+"=")
			continue
		}
		// TS replaces only the first quote.
		escaped := strings.Replace(value, "'", "\\'", 1)
		parts = append(parts, key+"='"+escaped+"'")
	}
	return strings.Join(parts, "\n")
}

// yamlIndicatorStart are characters that cannot begin a plain scalar in YAML.
const yamlIndicatorStart = "-?:,[]{}#&*!|>'\"%@`"

var yamlNumberish = regexp.MustCompile(`^[-+]?(0x[0-9a-fA-F]+|(\.inf|\.Inf|\.INF|\.nan|\.NaN|\.NAN)|([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][-+]?[0-9]+)?)$`)
var yamlDateish = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}`)
var yamlBoolish = regexp.MustCompile(`^(?i)(true|false|yes|no|on|off|null|~)$`)

// yamlPlainOK reports whether a string can be emitted as a plain scalar
// (mirrors js-yaml v3's resolver for a flat env map).
func yamlPlainOK(s string) bool {
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") || s == " " {
		return false
	}
	if strings.ContainsAny(s, "\n\r\t") {
		return false
	}
	if strings.Contains(s, ": ") || strings.Contains(s, " #") || strings.Contains(s, ",") {
		return false
	}
	if strings.HasSuffix(s, ":") {
		return false
	}
	if strings.ContainsRune(yamlIndicatorStart, rune(s[0])) {
		return false
	}
	if yamlNumberish.MatchString(s) || yamlDateish.MatchString(s) || yamlBoolish.MatchString(s) {
		return false
	}
	return true
}

func yamlDoubleQuote(s string) string {
	var b strings.Builder
	b.WriteString(`"`)
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteString(`"`)
	return b.String()
}

func yamlSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// yamlScalar emits one flat-map value the way js-yaml v3 safeDump does.
func yamlScalar(s string) []string {
	if strings.ContainsAny(s, "\r\t") {
		return []string{yamlDoubleQuote(s)}
	}
	if strings.Contains(s, "\n") {
		trimmed := strings.TrimRight(s, "\n")
		trailing := len(s) - len(trimmed)
		indicator := "|-"
		if trailing == 1 {
			indicator = "|"
		} else if trailing > 1 {
			indicator = "|+"
		}
		lines := strings.Split(trimmed, "\n")
		out := []string{indicator}
		for _, line := range lines {
			out = append(out, "  "+line)
		}
		if trailing > 1 {
			for i := 1; i < trailing; i++ {
				out = append(out, "")
			}
		}
		return out
	}
	if yamlPlainOK(s) {
		return []string{s}
	}
	return []string{yamlSingleQuote(s)}
}

func yamlKey(s string) string {
	if yamlPlainOK(s) {
		return s
	}
	return yamlSingleQuote(s)
}

func rawEnvToYAML(raw map[string]any) string {
	var b strings.Builder
	for _, key := range sortKeys(raw) {
		lines := yamlScalar(asString(raw[key]))
		b.WriteString(yamlKey(key) + ": " + lines[0] + "\n")
		for _, line := range lines[1:] {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

// quoteYAMLForTest exposes the scalar emitter to tests.
var quoteYAMLForTest = yamlScalar
var _ = strconv.Itoa
