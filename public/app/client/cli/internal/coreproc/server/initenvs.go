package server

// initEnvs (task 7.3c): fresh config keys for newly created environments and
// locals, wrapped for every permitted user device and keyable — the
// initEnvs branch of envParamsForEnvironments/encryptedKeyParamsForEnvironments
// (core_process/src/lib/envs/encrypted_keys.ts, params.ts). Used by
// COMMIT_ENVS {initEnvs:true}: CREATE_ENVIRONMENT, CREATE_BLOCK,
// RBAC_CREATE_ENVIRONMENT_ROLE.

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

type initEnvResult struct {
	keys            map[string]any
	blobs           map[string]any
	envsAfter       map[string]any
	changesetsAfter map[string]any
	trustChain      map[string]any
}

func (s *stateStore) devicePubkeysForUser(accountID, userID string, now int64) []struct {
	ID     string
	Pubkey any
} {
	graph := s.graph(accountID)
	if cli := asMap(graph[userID]); cli != nil && asString(cli["type"]) == "cliUser" {
		if !jsTruthy(cli["deactivatedAt"]) {
			return []struct {
				ID     string
				Pubkey any
			}{{"cli", cli["pubkey"]}}
		}
		return nil
	}
	var out []struct {
		ID     string
		Pubkey any
	}
	add := func(obj map[string]any) {
		out = append(out, struct {
			ID     string
			Pubkey any
		}{asString(obj["id"]), obj["pubkey"]})
	}
	for _, raw := range graph {
		obj := asMap(raw)
		if obj == nil {
			continue
		}
		switch asString(obj["type"]) {
		case "orgUserDevice":
			if asString(obj["userId"]) == userID && !jsTruthy(obj["deactivatedAt"]) {
				add(obj)
			}
		case "invite":
			if asString(obj["inviteeId"]) == userID && !jsTruthy(obj["acceptedAt"]) {
				if expires, ok := numberInt(obj["expiresAt"]); !ok || expires > now {
					add(obj)
				}
			}
		case "deviceGrant":
			if asString(obj["granteeId"]) == userID && !jsTruthy(obj["acceptedAt"]) {
				if expires, ok := numberInt(obj["expiresAt"]); !ok || expires > now {
					add(obj)
				}
			}
		case "recoveryKey":
			if asString(obj["userId"]) == userID && !jsTruthy(obj["redeemedAt"]) {
				add(obj)
			}
		}
	}
	return out
}

// initEnvOptions lets a normal commit initialize missing keys while keeping
// the pending changeset (TS generates keys inside envParamsForEnvironments, so
// it never substitutes an IMPORT_ENVIRONMENT changeset for a normal commit).
type initEnvOptions struct {
	message      string
	pending      map[string][]any
	noChangesets bool
}

// initEnvParams generates keys and wrapped-key params for the given
// environment / locals ids, mirroring envParamsForEnvironments({initEnvs}).
func (s *stateStore) initEnvParams(accountID string, envIDs []string, opts *initEnvOptions) (*initEnvResult, error) {
	if s.ensureAccount(accountID) == nil {
		return nil, errors.New("account state missing")
	}
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return nil, err
	}
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return nil, err
	}
	now := nowMillis()
	org := asMap(s.graph(accountID)[asString(mustOrg(graph))])
	optimizeEmpty := truthy(org["optimizeEmptyEnvs"])

	allUsers := append(graph.OrgUsers(), graph.CliUsers()...)
	result := &initEnvResult{
		keys: map[string]any{}, blobs: map[string]any{},
		envsAfter: map[string]any{}, changesetsAfter: map[string]any{},
	}
	wrap := func(path []string, key string, pubkeyRaw any) error {
		if key == "" || pubkeyRaw == nil {
			return nil
		}
		pubkey, err := decodePubkey(pubkeyRaw)
		if err != nil {
			return err
		}
		encrypted, err := crypto.Encrypt([]byte(key), pubkey, privkey)
		if err != nil {
			return err
		}
		coreproc.SetPath(result.keys, path, map[string]any{"data": encrypted.Data, "nonce": encrypted.Nonce})
		return nil
	}

	for _, envID := range envIDs {
		env := asMap(s.graph(accountID)[envID])
		if env != nil && asString(env["type"]) != "environment" {
			env = nil // locals ids can collide with appUserGrant ids
		}
		localsUserID := ""
		envParentID := ""
		if env != nil {
			envParentID = asString(env["envParentId"])
		} else {
			parts := split2(envID, "|")
			envParentID, localsUserID = parts[0], parts[1]
		}
		envParent := asMap(s.graph(accountID)[envParentID])
		if envParent == nil {
			return nil, errors.New("env parent not found for " + envID)
		}
		isSub := env != nil && truthy(env["isSub"])
		parentEnvKey := ""
		if isSub {
			parentEnvKey = s.configKey(accountID, configComposite(asString(env["parentEnvironmentId"]), "env", ""))
		}

		envWithMeta, err := s.pendingEnvWithMeta(accountID, envID)
		if err != nil {
			return nil, err
		}
		variables := asMap(envWithMeta["variables"])
		inherits := asMap(envWithMeta["inherits"])
		isEmpty := len(variables) == 0

		partKey := func(part string) (string, error) {
			composite := configComposite(envID, part, "")
			if key := s.configKey(accountID, composite); key != "" {
				return key, nil // already initialized
			}
			if optimizeEmpty && isEmpty {
				return "", nil
			}
			key, err := crypto.GenerateSymmetricKey()
			if err != nil {
				return "", err
			}
			result.envsAfter[composite] = map[string]any{"key": key, "env": map[string]any{}}
			return key, nil
		}
		envKey, err := partKey("env")
		if err != nil {
			return nil, err
		}
		metaKey, err := partKey("meta")
		if err != nil {
			return nil, err
		}
		inheritsKey := ""
		if localsUserID == "" {
			inheritsKey, err = partKey("inherits")
			if err != nil {
				return nil, err
			}
		}
		noChangesets := opts != nil && opts.noChangesets
		changesetKey := ""
		if !noChangesets {
			if existing := asString(asMap(asMap(s.accountState(accountID)["changesets"])[envID])["key"]); existing != "" {
				changesetKey = existing
			} else {
				changesetKey, err = crypto.GenerateSymmetricKey()
				if err != nil {
					return nil, err
				}
				existingChangesets := asMap(asMap(s.accountState(accountID)["changesets"])[envID])["changesets"]
				if existingChangesets == nil {
					existingChangesets = []any{}
				}
				result.changesetsAfter[envID] = map[string]any{"key": changesetKey, "changesets": existingChangesets}
			}
		}

		// Blobs.
		baseBlob := []string{envParentID}
		if localsUserID != "" {
			baseBlob = append(baseBlob, "locals", localsUserID)
		} else {
			baseBlob = append(baseBlob, "environments", envID)
		}
		envRaw, err := json.Marshal(variables)
		if err != nil {
			return nil, err
		}
		metaPlain := map[string]any{"variables": map[string]any{}, "inherits": map[string]any{}}
		metaVars := map[string]any{}
		for key, raw := range variables {
			cell := asMap(raw)
			entry := map[string]any{}
			for _, field := range []string{"inheritsEnvironmentId", "isEmpty", "isUndefined"} {
				if value, ok := cell[field]; ok {
					entry[field] = value
				}
			}
			metaVars[key] = entry
		}
		metaPlain["variables"] = metaVars
		metaPlain["inherits"] = inherits
		metaRaw, err := json.Marshal(metaPlain)
		if err != nil {
			return nil, err
		}
		inheritsRaw, err := json.Marshal(map[string]any{"inherits": inherits})
		if err != nil {
			return nil, err
		}
		parentBlobs := asMap(result.blobs[envParentID])
		if parentBlobs == nil {
			parentBlobs = map[string]any{}
			result.blobs[envParentID] = parentBlobs
		}
		var container map[string]any
		if localsUserID != "" {
			localsMap := asMap(parentBlobs["locals"])
			if localsMap == nil {
				localsMap = map[string]any{}
				parentBlobs["locals"] = localsMap
			}
			container = asMap(localsMap[localsUserID])
			if container == nil {
				container = map[string]any{}
				localsMap[localsUserID] = container
			}
		} else {
			envsMap := asMap(parentBlobs["environments"])
			if envsMap == nil {
				envsMap = map[string]any{}
				parentBlobs["environments"] = envsMap
			}
			container = map[string]any{}
			envsMap[envID] = container
		}
		if envKey != "" {
			if container["env"], err = sealSymmetricPart(envRaw, envKey); err != nil {
				return nil, err
			}
		}
		if metaKey != "" {
			if container["meta"], err = sealSymmetricPart(metaRaw, metaKey); err != nil {
				return nil, err
			}
		}
		if inheritsKey != "" {
			if container["inherits"], err = sealSymmetricPart(inheritsRaw, inheritsKey); err != nil {
				return nil, err
			}
		}
		if optimizeEmpty && isEmpty {
			plaintextEmpty := func(value any) map[string]any {
				raw, _ := json.Marshal(value)
				return map[string]any{"data": string(raw), "nonce": ""}
			}
			if envKey == "" {
				container["env"] = plaintextEmpty(map[string]any{})
			}
			if metaKey == "" {
				container["meta"] = plaintextEmpty(metaPlain)
			}
			if inheritsKey == "" && localsUserID == "" {
				container["inherits"] = plaintextEmpty(map[string]any{"inherits": inherits})
			}
			if !noChangesets {
				container["changesetsById"] = map[string]any{}
			}
		}
		if changesetKey != "" {
			if isEmpty && opts == nil {
				container["changesetsById"] = map[string]any{}
			} else {
				var changeset map[string]any
				if opts != nil && opts.pending[envID] != nil {
					actions := make([]any, 0, len(opts.pending[envID]))
					for _, action := range opts.pending[envID] {
						actions = append(actions, stripPendingAt(action))
					}
					changeset = map[string]any{"actions": actions}
					if opts.message != "" {
						changeset["message"] = opts.message
					}
				} else {
					// initEnvs writes a single IMPORT_ENVIRONMENT changeset
					// (envParamsForEnvironments initEnvs branch).
					entryKeys := make([]any, 0, len(variables))
					keys := make([]string, 0, len(variables))
					for key := range variables {
						keys = append(keys, key)
					}
					sortStrings(keys)
					for _, key := range keys {
						entryKeys = append(entryKeys, key)
					}
					emptyEnv := map[string]any{"inherits": map[string]any{}, "variables": map[string]any{}}
					filledEnv := map[string]any{"inherits": map[string]any{}, "variables": variables}
					diffs := createPatch(emptyEnv, filledEnv)
					reverse := createPatch(filledEnv, emptyEnv)
					changeset = map[string]any{
						"actions": []any{map[string]any{
							"type": "envkey/client/IMPORT_ENVIRONMENT",
							"payload": map[string]any{
								"diffs": toAnySlice(diffs), "reverse": toAnySlice(reverse),
							},
							"meta": map[string]any{
								"envParentId": envParentID, "environmentId": envID,
								"entryKeys": entryKeys,
							},
						}},
					}
				}
				changesetRaw, err := json.Marshal([]any{changeset})
				if err != nil {
					return nil, err
				}
				sealed, err := sealSymmetricPart(changesetRaw, changesetKey)
				if err != nil {
					return nil, err
				}
				container["changesets"] = sealed
			}
		}
		result.envsAfter[configComposite(envID, "env", "")] = map[string]any{"key": envKey, "env": variables}
		result.envsAfter[configComposite(envID, "meta", "")] = map[string]any{"key": metaKey, "env": metaPlain}
		if localsUserID == "" {
			result.envsAfter[configComposite(envID, "inherits", "")] = map[string]any{
				"key": inheritsKey, "env": map[string]any{"inherits": inherits},
			}
		}

		// Users.
		for _, user := range allUsers {
			devices := s.devicePubkeysForUser(accountID, user.ID, now)
			if localsUserID != "" {
				if !graph.CanReadLocals(user.ID, envParentID, localsUserID) {
					continue
				}
				readVersions := graph.CanReadLocalsVersions(user.ID, envParentID, localsUserID)
				for _, device := range devices {
					base := []string{"users", user.ID, device.ID, envParentID, "locals", localsUserID}
					if err := wrap(append(base, "env"), envKey, device.Pubkey); err != nil {
						return nil, err
					}
					if err := wrap(append(base, "meta"), metaKey, device.Pubkey); err != nil {
						return nil, err
					}
					if readVersions && changesetKey != "" {
						if err := wrap(append(base, "changesets"), changesetKey, device.Pubkey); err != nil {
							return nil, err
						}
					}
				}
				continue
			}
			perms := graph.EnvPermissions(user.ID, envID)
			for _, device := range devices {
				base := []string{"users", user.ID, device.ID, envParentID, "environments", envID}
				if perms["read"] {
					if err := wrap(append(base, "env"), envKey, device.Pubkey); err != nil {
						return nil, err
					}
				}
				if perms["read_meta"] {
					if err := wrap(append(base, "meta"), metaKey, device.Pubkey); err != nil {
						return nil, err
					}
				}
				if perms["read_inherits"] {
					if err := wrap(append(base, "inherits"), inheritsKey, device.Pubkey); err != nil {
						return nil, err
					}
				}
				if perms["read"] && perms["read_history"] && changesetKey != "" {
					if err := wrap(append(base, "changesets"), changesetKey, device.Pubkey); err != nil {
						return nil, err
					}
				}
			}
		}

		// Keyable parents: local keys and servers on this env (and locals
		// composite), plus connected block environments for an app env (they
		// share the app environment's key).
		type keyableTarget struct {
			path []string
			key  string
		}
		var targets []keyableTarget
		collectKeyables := func(objects []any, base []string, key string) {
			for _, raw := range objects {
				kp := asMap(raw)
				if kp == nil {
					continue
				}
				var ge map[string]any
				for _, candidate := range s.graph(accountID) {
					obj := asMap(candidate)
					if obj != nil && asString(obj["type"]) == "generatedEnvkey" &&
						asString(obj["keyableParentId"]) == asString(kp["id"]) && !jsTruthy(obj["deletedAt"]) {
						ge = obj
						break
					}
				}
				if ge == nil {
					continue
				}
				targets = append(targets, keyableTarget{
					path: append(append([]string{}, base...), asString(kp["id"]), asString(ge["id"])),
					key:  key,
				})
			}
		}
		if localsUserID != "" {
			if asString(envParent["type"]) == "app" {
				collectKeyables(s.localKeysFor(accountID, envID), []string{"keyableParents"}, envKey)
			} else {
				for _, app := range graph.ConnectedAppsForBlock(envParentID) {
					collectKeyables(s.localKeysFor(accountID, app.ID+"|"+localsUserID),
						[]string{"blockKeyableParents", envParentID}, envKey)
				}
			}
		} else {
			collectKeyables(s.localKeysFor(accountID, envID), []string{"keyableParents"}, envKey)
			collectKeyables(s.serversFor(accountID, envID), []string{"keyableParents"}, envKey)
			if asString(envParent["type"]) == "app" {
				for _, blockEnv := range graph.ConnectedBlockEnvironmentsForApp(envParentID, "", "", asString(env["environmentRoleId"])) {
					collectKeyables(s.localKeysFor(accountID, blockEnv.ID), []string{"blockKeyableParents", blockEnv.EnvParentID}, envKey)
					collectKeyables(s.serversFor(accountID, blockEnv.ID), []string{"blockKeyableParents", blockEnv.EnvParentID}, envKey)
				}
			}
		}
		for _, target := range targets {
			ge := asMap(s.graph(accountID)[target.path[len(target.path)-1]])
			if ge == nil {
				continue
			}
			if isSub {
				if err := wrap(append(append([]string{}, target.path...), "subEnv", "data"), target.key, ge["pubkey"]); err != nil {
					return nil, err
				}
				if err := wrap(append(append([]string{}, target.path...), "env", "data"), parentEnvKey, ge["pubkey"]); err != nil {
					return nil, err
				}
			} else if err := wrap(append(append([]string{}, target.path...), "env", "data"), target.key, ge["pubkey"]); err != nil {
				return nil, err
			}
		}
	}

	// The trust chain signature is required whenever keyable parents were
	// wrapped (handler.ts COMMIT_ENVS initEnvs).
	hasKeyables := len(asMap(result.keys["keyableParents"]))+len(asMap(result.keys["blockKeyableParents"])) > 0
	if hasKeyables {
		auth := s.lookupAuth(accountID)
		authID := asString(auth["deviceId"])
		if authID == "" {
			authID = asString(auth["userId"])
		}
		chain, err := s.userTrustChain(accountID, authID)
		if err != nil {
			return nil, err
		}
		signed, err := crypto.SignUpdateEnvsTrustChain(chain, privkey)
		if err != nil {
			return nil, err
		}
		result.trustChain = map[string]any{"data": signed.Data}
	}
	return result, nil
}

func mustOrg(g coreproc.Graph) string {
	for id, obj := range g {
		if obj.Type == "org" {
			return id
		}
	}
	return ""
}

func split2(value, sep string) [2]string {
	parts := strings.SplitN(value, sep, 2)
	out := [2]string{}
	for i, part := range parts {
		if i < 2 {
			out[i] = part
		}
	}
	return out
}

func (s *stateStore) localKeysFor(accountID, environmentID string) []any {
	var out []any
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "localKey" &&
			asString(obj["environmentId"]) == environmentID && !jsTruthy(obj["deletedAt"]) {
			out = append(out, raw)
		}
	}
	return out
}

func (s *stateStore) serversFor(accountID, environmentID string) []any {
	var out []any
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "server" &&
			asString(obj["environmentId"]) == environmentID && !jsTruthy(obj["deletedAt"]) {
			out = append(out, raw)
		}
	}
	return out
}
