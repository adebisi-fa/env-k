package server

// Env import/revert (port-cli-to-go §7.2 remainder): both are envUpdateAction
// updateFns (core_process handlers/envs.ts:104-160) over the local pending
// pipeline. IMPORT_ENVIRONMENT maps a caller-parsed key/value map into pending
// variables; REVERT_ENVIRONMENT replays committed changeset actions
// (lib/client/versions.ts) to reconstruct a target version.

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"sort"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

const (
	actionImportEnvironment = "envkey/client/IMPORT_ENVIRONMENT"
	actionRevertEnvironment = "envkey/client/REVERT_ENVIRONMENT"
)

// inheritsValuePattern is the `inherits:<uuid>` import syntax (envs.ts:120).
var inheritsValuePattern = regexp.MustCompile(
	`(?i)^inherits:([0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})$`,
)

// importEnvironment mirrors handlers/envs.ts IMPORT_ENVIRONMENT: for each
// parsed entry, `inherits:<envId>` becomes {inheritsEnvironmentId} after the
// cycle check, undefined becomes {isUndefined}, "" becomes {val,isEmpty}.
func (s *stateStore) importEnvironment(accountID string, payload map[string]any, now int64, dispatch ...any) error {
	requestClient, api := dispatchParams(dispatch)
	envID := asString(payload["environmentId"])
	if envID == "" {
		return errors.New("invalid IMPORT_ENVIRONMENT payload")
	}
	return s.envUpdate(accountID, actionImportEnvironment, payload, now, requestClient, api, func(env map[string]any) {
		variables := asMap(env["variables"])
		envParentID := asString(payload["envParentId"])
		if envParentID == "" {
			if m := asMap(s.graph(accountID)[envID]); m != nil {
				envParentID = asString(m["envParentId"])
			}
		}
		var inheritingByKey map[string]map[string]bool
		for key, raw := range asMap(payload["parsed"]) {
			val, isString := raw.(string)
			inheritsID := ""
			if isString && val != "" {
				if m := inheritsValuePattern.FindStringSubmatch(val); m != nil {
					inheritsID = m[1]
					if inheritingByKey == nil {
						inheritingByKey = map[string]map[string]bool{}
					}
					if inheritingByKey[key] == nil {
						inheritingByKey[key] = s.inheritingEnvironmentIDs(accountID, envParentID, envID, key)
					}
					if inheritingByKey[key][inheritsID] {
						continue // would close an inheritance cycle
					}
					envObj := asMap(s.graph(accountID)[inheritsID])
					if envObj == nil || asString(envObj["type"]) != "environment" || asString(envObj["envParentId"]) != envParentID {
						continue
					}
					val = ""
				}
			}
			switch {
			case inheritsID != "":
				variables[key] = map[string]any{"inheritsEnvironmentId": inheritsID}
			case !isString:
				variables[key] = map[string]any{"isUndefined": true}
			case val == "":
				variables[key] = map[string]any{"val": val, "isEmpty": true}
			default:
				variables[key] = map[string]any{"val": val}
			}
		}
	})
}

// inheritingEnvironmentIDs mirrors getPendingInheritingEnvironmentIds for one
// entry key: siblings of envID whose pending inheritance chain reaches envID.
func (s *stateStore) inheritingEnvironmentIDs(accountID, envParentID, envID, entryKey string) map[string]bool {
	out := map[string]bool{}
	updates := s.pendingEnvUpdates(accountID)
	for _, sibling := range s.environmentsByEnvParent(accountID, envParentID) {
		id := asString(sibling["id"])
		if id == "" || id == envID {
			continue
		}
		for _, link := range s.inheritanceChain(updates, accountID, id, entryKey) {
			if link == envID {
				out[id] = true
				break
			}
		}
	}
	return out
}

// environmentsByEnvParent lists the committed environments of an env parent.
func (s *stateStore) environmentsByEnvParent(accountID, envParentID string) []map[string]any {
	graph := s.graph(accountID)
	out := make([]map[string]any, 0)
	for _, raw := range graph {
		env := asMap(raw)
		if env != nil && asString(env["type"]) == "environment" && asString(env["envParentId"]) == envParentID {
			out = append(out, env)
		}
	}
	return out
}

// pendingVariables is one environment's pending vars, sub environments
// deep-merged over their parent (mergeDeepRight(parent, sub)).
func (s *stateStore) pendingVariables(updates []any, accountID, envID string) map[string]any {
	vars := map[string]any{}
	if env, err := s.pendingEnvWithMetaFrom(updates, accountID, envID); err == nil {
		vars = asMap(env["variables"])
	}
	if env := asMap(s.graph(accountID)[envID]); env != nil && truthy(env["isSub"]) {
		if parent, err := s.pendingEnvWithMetaFrom(updates, accountID, asString(env["parentEnvironmentId"])); err == nil {
			merged := map[string]any{}
			for k, v := range asMap(parent["variables"]) {
				merged[k] = v
			}
			for k, v := range vars {
				merged[k] = v
			}
			return merged
		}
	}
	return vars
}

// inheritanceChain mirrors getInheritanceChain for one key (versions.ts:596):
// follow inheritsEnvironmentId links from envID. The seen guard only differs
// from TS on already-corrupt graphs, where TS would loop forever.
func (s *stateStore) inheritanceChain(updates []any, accountID, envID, key string) []string {
	var chain []string
	seen := map[string]bool{}
	current := inheritsIDFor(s.pendingVariables(updates, accountID, envID), key)
	for current != "" && !seen[current] {
		seen[current] = true
		chain = append(chain, current)
		if asMap(s.graph(accountID)[current]) == nil {
			break
		}
		current = inheritsIDFor(s.pendingVariables(updates, accountID, current), key)
	}
	return chain
}

func inheritsIDFor(variables map[string]any, key string) string {
	return asString(asMap(variables[key])["inheritsEnvironmentId"])
}

func truthy(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

// jsTruthy mirrors JS truthiness for JSON-decoded values. Deactivation
// timestamps are numbers, so bool-only truthy misreads them.
func jsTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	}
	return true
}

// revertEnvironment mirrors handlers/envs.ts REVERT_ENVIRONMENT (updateFn
// getEnvWithMetaForVersion). pendingEnv is the pending env at the time the
// updateFn runs (TS getPendingEnvWithMeta), used for entryKeys scoping.
func (s *stateStore) revertEnvironment(accountID string, payload map[string]any, now int64, dispatch ...any) error {
	requestClient, api := dispatchParams(dispatch)
	var revertErr error
	err := s.envUpdate(accountID, actionRevertEnvironment, payload, now, requestClient, api, func(env map[string]any) {
		target, err := s.envForVersion(accountID, payload, env)
		if err != nil {
			revertErr = err
			return
		}
		env["variables"] = target["variables"]
		env["inherits"] = target["inherits"]
	})
	if err != nil {
		return err
	}
	return revertErr
}

func (s *stateStore) envForVersion(accountID string, payload map[string]any, pendingEnv map[string]any) (map[string]any, error) {
	version, _ := numberInt(payload["version"])
	reverse, _ := payload["reverse"].(bool)
	if reverse && version > 0 {
		return nil, errors.New("When 'reverse' flag is passed, version must be 0 or a negative integer representing the number of versions *back* from the current value.")
	}

	actions, err := s.actionsForVersion(accountID, payload)
	if err != nil {
		return nil, err
	}

	var res map[string]any
	if reverse {
		committed, err := s.envBase(accountID, asString(payload["environmentId"]))
		if err != nil {
			return nil, err
		}
		cloned, err := deepCopyJSON(committed)
		if err != nil {
			return nil, err
		}
		res = asMap(cloned)
	} else {
		res = map[string]any{"variables": map[string]any{}, "inherits": map[string]any{}}
	}

	for _, action := range actions {
		actionPayload := asMap(action["payload"])
		patch := actionPayload["diffs"]
		if reverse {
			patch = actionPayload["reverse"]
		}
		raw, err := json.Marshal(patch)
		if err != nil {
			return nil, err
		}
		applied, err := coreproc.ApplyPatch(res, raw)
		if err != nil {
			return nil, err
		}
		res = asMap(applied)
	}

	// versions.ts:38-63 entryKeys scoping: reverted keys from the replay, all
	// other keys from the pending env.
	entryKeys := toStringSlice(payload["entryKeys"])
	if len(entryKeys) > 0 {
		scoped := map[string]bool{}
		for _, k := range entryKeys {
			scoped[k] = true
		}
		variables := map[string]any{}
		for k, v := range asMap(pendingEnv["variables"]) {
			if !scoped[k] {
				variables[k] = v
			}
		}
		for k, v := range asMap(res["variables"]) {
			if scoped[k] {
				variables[k] = v
			}
		}
		inherits := map[string]any{}
		for id, rawList := range asMap(pendingEnv["inherits"]) {
			kept := make([]any, 0)
			for _, rawKey := range asSlice(rawList) {
				if !scoped[asString(rawKey)] {
					kept = append(kept, rawKey)
				}
			}
			if len(kept) > 0 {
				inherits[id] = kept
			}
		}
		for id, rawList := range asMap(res["inherits"]) {
			kept := make([]any, 0)
			for _, rawKey := range asSlice(rawList) {
				if scoped[asString(rawKey)] {
					kept = append(kept, rawKey)
				}
			}
			if len(kept) > 0 {
				inherits[id] = append(asSlice(inherits[id]), kept...)
			}
		}
		res = map[string]any{"variables": variables, "inherits": inherits}
	}
	return res, nil
}

// actionsForVersion mirrors getActionsForVersion/getChangesets
// (versions.ts:74-208): filter the account's decrypted changesets by env
// parent/env/entryKeys/createdAfter, order by createdAt (descending in reverse
// mode), and take abs(version) actions.
func (s *stateStore) actionsForVersion(accountID string, payload map[string]any) ([]map[string]any, error) {
	envID := asString(payload["environmentId"])
	envParentID := asString(payload["envParentId"])
	entryKeys := toStringSlice(payload["entryKeys"])
	createdAfter, hasCreatedAfter := numberInt(payload["createdAfter"])
	reverse, _ := payload["reverse"].(bool)
	version, _ := numberInt(payload["version"])

	changesetEntry := asMap(asMap(s.accountState(accountID)["changesets"])[envID])
	if changesetEntry == nil {
		// getChangesets returns [] for an unknown env; the replay then targets
		// an empty env (TS behavior, memoized).
		return nil, nil
	}

	type changeset struct {
		createdAt int64
		actions   []map[string]any
	}
	rawChangesets := asSlice(changesetEntry["changesets"])
	list := make([]changeset, 0, len(rawChangesets))
	for _, raw := range rawChangesets {
		m := asMap(raw)
		createdAt, _ := numberInt(m["createdAt"])
		actions := make([]map[string]any, 0)
		for _, rawAction := range asSlice(m["actions"]) {
			if action := asMap(rawAction); action != nil {
				actions = append(actions, action)
			}
		}
		list = append(list, changeset{createdAt: createdAt, actions: actions})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if reverse {
			return list[i].createdAt > list[j].createdAt
		}
		return list[i].createdAt < list[j].createdAt
	})

	var all []map[string]any
	for _, c := range list {
		if hasCreatedAfter && c.createdAt <= createdAfter {
			continue
		}
		actions := filterVersionActions(c.actions, envParentID, envID, entryKeys)
		if reverse {
			for i, j := 0, len(actions)-1; i < j; i, j = i+1, j-1 {
				actions[i], actions[j] = actions[j], actions[i]
			}
		}
		all = append(all, actions...)
	}
	all = filterVersionActions(all, envParentID, envID, entryKeys)

	limit := int64(math.Abs(float64(version)))
	if int64(len(all)) > limit {
		all = all[:limit]
	}
	return all, nil
}

func filterVersionActions(actions []map[string]any, envParentID, envID string, entryKeys []string) []map[string]any {
	out := make([]map[string]any, 0, len(actions))
	for _, action := range actions {
		meta := asMap(action["meta"])
		if asString(meta["envParentId"]) != envParentID || asString(meta["environmentId"]) != envID {
			continue
		}
		if len(entryKeys) > 0 && !intersectsStrings(entryKeys, toStringSlice(meta["entryKeys"])) {
			continue
		}
		out = append(out, action)
	}
	return out
}
