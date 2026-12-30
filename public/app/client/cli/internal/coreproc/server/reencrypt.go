package server

// REENCRYPT_ENVS (task 7.3c): rotate the config keys of envs the server
// flagged for re-encryption. Mirrors envParamsForEnvironments({rotateKeys,
// reencryptChangesets}) — new part keys, wraps for every currently permitted
// device/keyable, re-sealed blobs, re-encrypted changesets, and re-wrapped
// inheritance-override keys — then POSTs REENCRYPT_ENVS.

import (
	"encoding/json"
	"errors"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const actionReencryptEnvs = "envkey/client/REENCRYPT_ENVS"

// changesetPayloads groups a changeset list by changeset id, keeping the TS
// {actions, message} shape.
func changesetPayloadsByID(changesets []any) map[string][]any {
	out := map[string][]any{}
	for _, raw := range changesets {
		cs := asMap(raw)
		if cs == nil {
			continue
		}
		id := asString(cs["id"])
		if id == "" {
			continue
		}
		payload := map[string]any{"actions": cs["actions"]}
		if message, ok := cs["message"]; ok && message != nil {
			payload["message"] = message
		}
		out[id] = append(out[id], payload)
	}
	return out
}

// envParamsForRotation builds the REENCRYPT_ENVS keys/blobs for the given
// environment / locals ids.
func (s *stateStore) envParamsForRotation(accountID string, envIDs []string) (map[string]any, map[string]any, map[string]any, map[string]any, error) {
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	now := nowMillis()
	optimizeEmpty := truthy(asMap(s.graph(accountID)[asString(mustOrg(graph))])["optimizeEmptyEnvs"])
	allUsers := append(graph.OrgUsers(), graph.CliUsers()...)
	keys := map[string]any{}
	blobs := map[string]any{}
	envsAfter := map[string]any{}
	changesetsAfter := map[string]any{}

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
		coreproc.SetPath(keys, path, map[string]any{"data": encrypted.Data, "nonce": encrypted.Nonce})
		return nil
	}
	newKey := func() (string, error) { return crypto.GenerateSymmetricKey() }

	type keyableTarget struct {
		path []string
		key  string
	}
	collectKeyables := func(objects []any, base []string, key string, targets *[]keyableTarget) {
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
			*targets = append(*targets, keyableTarget{
				path: append(append([]string{}, base...), asString(kp["id"]), asString(ge["id"])),
				key:  key,
			})
		}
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
			return nil, nil, nil, nil, errors.New("env parent not found for " + envID)
		}

		envWithMeta, err := s.pendingEnvWithMeta(accountID, envID)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		variables := asMap(envWithMeta["variables"])
		inherits := asMap(envWithMeta["inherits"])
		isEmpty := len(variables) == 0

		partKey := func(part string) (string, error) {
			existing := s.configKey(accountID, configComposite(envID, part, ""))
			if optimizeEmpty && isEmpty && existing == "" {
				return "", nil
			}
			return newKey()
		}
		envKey, err := partKey("env")
		if err != nil {
			return nil, nil, nil, nil, err
		}
		metaKey, err := partKey("meta")
		if err != nil {
			return nil, nil, nil, nil, err
		}
		inheritsKey := ""
		if localsUserID == "" {
			if inheritsKey, err = partKey("inherits"); err != nil {
				return nil, nil, nil, nil, err
			}
		}
		changesetKey, err := newKey()
		if err != nil {
			return nil, nil, nil, nil, err
		}

		// Blobs.
		baseBlob := []string{envParentID}
		var container map[string]any
		if localsUserID != "" {
			baseBlob = append(baseBlob, "locals", localsUserID)
			parentBlobs := asMap(blobs[envParentID])
			if parentBlobs == nil {
				parentBlobs = map[string]any{}
				blobs[envParentID] = parentBlobs
			}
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
			baseBlob = append(baseBlob, "environments", envID)
			parentBlobs := asMap(blobs[envParentID])
			if parentBlobs == nil {
				parentBlobs = map[string]any{}
				blobs[envParentID] = parentBlobs
			}
			envsMap := asMap(parentBlobs["environments"])
			if envsMap == nil {
				envsMap = map[string]any{}
				parentBlobs["environments"] = envsMap
			}
			container = map[string]any{}
			envsMap[envID] = container
		}
		envRaw, err := json.Marshal(variables)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		metaPlain := map[string]any{"variables": map[string]any{}, "inherits": inherits}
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
		metaRaw, err := json.Marshal(metaPlain)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		plaintextEmpty := func(raw []byte) (map[string]any, error) {
			if !isValidEmptyVal(string(raw)) {
				return nil, errors.New("invalid empty value")
			}
			return map[string]any{"data": string(raw), "nonce": ""}, nil
		}
		if envKey != "" {
			if container["env"], err = sealSymmetricPart(envRaw, envKey); err != nil {
				return nil, nil, nil, nil, err
			}
		} else if container["env"], err = plaintextEmpty(envRaw); err != nil {
			return nil, nil, nil, nil, err
		}
		if metaKey != "" {
			if container["meta"], err = sealSymmetricPart(metaRaw, metaKey); err != nil {
				return nil, nil, nil, nil, err
			}
		} else if container["meta"], err = plaintextEmpty(metaRaw); err != nil {
			return nil, nil, nil, nil, err
		}
		if localsUserID == "" {
			inheritsRaw, err := json.Marshal(map[string]any{"inherits": inherits})
			if err != nil {
				return nil, nil, nil, nil, err
			}
			if inheritsKey != "" {
				if container["inherits"], err = sealSymmetricPart(inheritsRaw, inheritsKey); err != nil {
					return nil, nil, nil, nil, err
				}
			} else if container["inherits"], err = plaintextEmpty(inheritsRaw); err != nil {
				return nil, nil, nil, nil, err
			}
		}

		// Changesets: re-seal the existing ones under the new key.
		changesetEntry := asMap(asMap(s.accountState(accountID)["changesets"])[envID])
		var changesets []any
		if changesetEntry != nil {
			changesets = asSlice(changesetEntry["changesets"])
		}
		byID := changesetPayloadsByID(changesets)
		changesetsByID := map[string]any{}
		ids := make([]string, 0, len(byID))
		for id := range byID {
			ids = append(ids, id)
		}
		sortStrings(ids)
		for _, id := range ids {
			raw, err := json.Marshal(byID[id])
			if err != nil {
				return nil, nil, nil, nil, err
			}
			sealed, err := sealSymmetricPart(raw, changesetKey)
			if err != nil {
				return nil, nil, nil, nil, err
			}
			entry := map[string]any{"data": sealed}
			for _, cs := range changesets {
				obj := asMap(cs)
				if asString(obj["id"]) == id {
					entry["createdAt"] = obj["createdAt"]
					entry["createdById"] = obj["createdById"]
					break
				}
			}
			changesetsByID[id] = entry
		}
		container["changesetsById"] = changesetsByID

		envsAfter[configComposite(envID, "env", "")] = map[string]any{"key": envKey, "env": variables}
		envsAfter[configComposite(envID, "meta", "")] = map[string]any{"key": metaKey, "env": metaPlain}
		if localsUserID == "" {
			envsAfter[configComposite(envID, "inherits", "")] = map[string]any{
				"key": inheritsKey, "env": map[string]any{"inherits": inherits},
			}
		}
		changesetsAfter[envID] = map[string]any{"key": changesetKey, "changesets": changesets}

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
						return nil, nil, nil, nil, err
					}
					if err := wrap(append(base, "meta"), metaKey, device.Pubkey); err != nil {
						return nil, nil, nil, nil, err
					}
					if readVersions {
						if err := wrap(append(base, "changesets"), changesetKey, device.Pubkey); err != nil {
							return nil, nil, nil, nil, err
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
						return nil, nil, nil, nil, err
					}
				}
				if perms["read_meta"] {
					if err := wrap(append(base, "meta"), metaKey, device.Pubkey); err != nil {
						return nil, nil, nil, nil, err
					}
				}
				if perms["read_inherits"] {
					if err := wrap(append(base, "inherits"), inheritsKey, device.Pubkey); err != nil {
						return nil, nil, nil, nil, err
					}
				}
				if perms["read"] && perms["read_history"] {
					if err := wrap(append(base, "changesets"), changesetKey, device.Pubkey); err != nil {
						return nil, nil, nil, nil, err
					}
				}
			}
		}

		// Keyable parents.
		var targets []keyableTarget
		if localsUserID != "" {
			if asString(envParent["type"]) == "app" {
				collectKeyables(s.localKeysFor(accountID, envID), []string{"keyableParents"}, envKey, &targets)
			} else {
				for _, app := range graph.ConnectedAppsForBlock(envParentID) {
					collectKeyables(s.localKeysFor(accountID, app.ID+"|"+localsUserID),
						[]string{"blockKeyableParents", envParentID}, envKey, &targets)
				}
			}
		} else {
			collectKeyables(s.localKeysFor(accountID, envID), []string{"keyableParents"}, envKey, &targets)
			collectKeyables(s.serversFor(accountID, envID), []string{"keyableParents"}, envKey, &targets)
			if asString(envParent["type"]) == "app" {
				for _, blockEnv := range graph.ConnectedBlockEnvironmentsForApp(envParentID, "", "", asString(env["environmentRoleId"])) {
					collectKeyables(s.localKeysFor(accountID, blockEnv.ID), []string{"blockKeyableParents", blockEnv.EnvParentID}, envKey, &targets)
					collectKeyables(s.serversFor(accountID, blockEnv.ID), []string{"blockKeyableParents", blockEnv.EnvParentID}, envKey, &targets)
				}
			}
		}
		for _, target := range targets {
			ge := asMap(s.graph(accountID)[target.path[len(target.path)-1]])
			if ge == nil {
				continue
			}
			if err := wrap(append(append([]string{}, target.path...), "env", "data"), target.key, ge["pubkey"]); err != nil {
				return nil, nil, nil, nil, err
			}
		}
	}

	// Inheritance overrides: rotate the override for each existing
	// relationship that touches a rotated environment. An empty composite
	// with no key was never created, so it is skipped like TS.
	batch := map[string]bool{}
	for _, id := range envIDs {
		batch[id] = true
	}
	parents := map[string]bool{}
	for _, id := range envIDs {
		if env := asMap(s.graph(accountID)[id]); env != nil {
			parents[asString(env["envParentId"])] = true
		}
	}
	seenPairs := map[string]bool{}
	for envParentID := range parents {
		envParent := asMap(s.graph(accountID)[envParentID])
		if envParent == nil {
			continue
		}
		siblings := s.environmentsForParent(accountID, envParentID)
		for _, inheriting := range siblings {
			inheritingID := asString(inheriting["id"])
			if truthy(inheriting["isSub"]) {
				continue
			}
			for _, base := range siblings {
				baseID := asString(base["id"])
				if baseID == inheritingID || truthy(base["isSub"]) {
					continue
				}
				if !(batch[inheritingID] || batch[baseID]) {
					continue
				}
				pair := inheritingID + "||" + baseID
				if seenPairs[pair] {
					continue
				}
				seenPairs[pair] = true
				composite := configComposite(inheritingID, "env", baseID)
				entry := s.envEntry(accountID, composite)
				overrideCells := asMap(entry["env"])
				if asString(entry["key"]) == "" && len(overrideCells) == 0 {
					continue
				}
				overrideKey, err := crypto.GenerateSymmetricKey()
				if err != nil {
					return nil, nil, nil, nil, err
				}
				overrideRaw, err := json.Marshal(overrideCells)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				sealedOverride, err := sealSymmetricPart(overrideRaw, overrideKey)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				parentBlobs := asMap(blobs[envParentID])
				if parentBlobs == nil {
					parentBlobs = map[string]any{}
					blobs[envParentID] = parentBlobs
				}
				envsBlob := asMap(parentBlobs["environments"])
				if envsBlob == nil {
					envsBlob = map[string]any{}
					parentBlobs["environments"] = envsBlob
				}
				inheritingBlob := asMap(envsBlob[inheritingID])
				if inheritingBlob == nil {
					inheritingBlob = map[string]any{}
					envsBlob[inheritingID] = inheritingBlob
				}
				overridesBlob := asMap(inheritingBlob["inheritanceOverrides"])
				if overridesBlob == nil {
					overridesBlob = map[string]any{}
					inheritingBlob["inheritanceOverrides"] = overridesBlob
				}
				overridesBlob[baseID] = sealedOverride
				envsAfter[composite] = map[string]any{"key": overrideKey, "env": overrideCells}
				for _, user := range allUsers {
					if !graph.EnvPermissions(user.ID, inheritingID)["read"] {
						continue
					}
					for _, device := range s.devicePubkeysForUser(accountID, user.ID, now) {
						if err := wrap([]string{"users", user.ID, device.ID, envParentID,
							"environments", inheritingID, "inheritanceOverrides", baseID}, overrideKey, device.Pubkey); err != nil {
							return nil, nil, nil, nil, err
						}
					}
				}
				if asString(envParent["type"]) == "app" {
					var targets []keyableTarget
					collectKeyables(s.localKeysFor(accountID, inheritingID), []string{"keyableParents"}, overrideKey, &targets)
					collectKeyables(s.serversFor(accountID, inheritingID), []string{"keyableParents"}, overrideKey, &targets)
					for _, target := range targets {
						ge := asMap(s.graph(accountID)[target.path[len(target.path)-1]])
						if ge == nil {
							continue
						}
						if err := wrap(append(append([]string{}, target.path...), "inheritanceOverrides", baseID, "data"), target.key, ge["pubkey"]); err != nil {
							return nil, nil, nil, nil, err
						}
					}
				}
			}
		}
	}

	return keys, blobs, envsAfter, changesetsAfter, nil
}

func sortStrings(list []string) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// environmentsQueuedForReencryption mirrors
// getEnvironmentsQueuedForReencryptionIds: org owners/admins rotate envs and
// locals flagged by the server after a revocation.
func (s *stateStore) environmentsQueuedForReencryption(accountID string) []string {
	auth := s.lookupAuth(accountID)
	userID := asString(auth["userId"])
	if userID == "" {
		return nil
	}
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return nil
	}
	user := graph[userID]
	role := graph[user.OrgRoleID]
	if role.DefaultName != "Org Owner" && role.DefaultName != "Org Admin" {
		return nil
	}
	var ids []string
	for _, env := range graph.Environments() {
		if env.ReencryptionRequiredAt != 0 && env.EnvUpdatedAt != 0 &&
			graph.EnvPermissions(userID, env.ID)["write"] {
			ids = append(ids, env.ID)
		}
	}
	parents := append(graph.Apps(), graph.Blocks()...)
	for _, parent := range parents {
		for localsUserID := range parent.LocalsReencryptionRequiredAt {
			if parent.LocalsUpdatedAtByUser[localsUserID] != 0 &&
				graph.CanUpdateLocals(userID, parent.ID, localsUserID) {
				ids = append(ids, parent.ID+"|"+localsUserID)
			}
		}
	}
	return ids
}

// reencryptEnvs mirrors the REENCRYPT_ENVS client handler.
func (s *stateStore) reencryptEnvs(accountID, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return nil, errors.New("Authentication and decrypted privkey required")
	}
	var envIDs []string
	for _, raw := range asSlice(payload["environmentIds"]) {
		if id := asString(raw); id != "" {
			envIDs = append(envIDs, id)
		}
	}
	// TS filters stale rotation targets and succeeds without posting when no
	// keys remain.
	filtered := make([]string, 0, len(envIDs))
	for _, id := range envIDs {
		if env := asMap(s.graph(accountID)[id]); env != nil {
			if !jsTruthy(env["envUpdatedAt"]) {
				continue
			}
		} else {
			parts := split2(id, "|")
			envParentID, localsUserID := parts[0], parts[1]
			parent := asMap(s.graph(accountID)[envParentID])
			if parent == nil || !jsTruthy(asMap(parent["localsUpdatedAtByUserId"])[localsUserID]) {
				continue
			}
		}
		filtered = append(filtered, id)
	}
	envIDs = filtered
	if len(envIDs) == 0 {
		return nil, nil
	}

	c := s.clientSlice(clientID)
	status := asMap(c["isReencryptingEnvs"])
	if status == nil {
		status = map[string]any{}
		c["isReencryptingEnvs"] = status
	}
	for _, id := range envIDs {
		status[id] = true
		delete(asMap(c["reencryptEnvsErrors"]), id)
	}
	end := func() {
		for _, id := range envIDs {
			delete(asMap(c["isReencryptingEnvs"]), id)
		}
	}
	fail := func(err error) (any, error) {
		errs := asMap(c["reencryptEnvsErrors"])
		if errs == nil {
			errs = map[string]any{}
			c["reencryptEnvsErrors"] = errs
		}
		for _, id := range envIDs {
			errs[id] = clientError(err)
		}
		end()
		return nil, err
	}

	// Fetch every env parent whose envs are needed.
	parents := map[string]bool{}
	for _, id := range envIDs {
		env := asMap(s.graph(accountID)[id])
		if env != nil {
			parents[asString(env["envParentId"])] = true
		} else {
			parents[split2(id, "|")[0]] = true
		}
	}
	// Rotate against fresh envs and the full changeset history. Local caches
	// can hold a keys-only env or a partial history while envsFetchedAt claims
	// the parent is current, which would re-seal empty values or lose history.
	byParent := map[string]any{}
	for parentID := range parents {
		byParent[parentID] = map[string]any{"envs": true, "changesets": true}
	}
	if _, err := s.fetchEnvs(accountID, map[string]any{
		"byEnvParentId": byParent,
		"forceFull":     true,
	}, client, api); err != nil {
		return fail(err)
	}

	keys, blobs, envsAfter, changesetsAfter, err := s.envParamsForRotation(accountID, envIDs)
	if err != nil {
		return fail(err)
	}
	if len(asMap(keys)) == 0 && len(asMap(blobs)) == 0 {
		end()
		return nil, nil
	}
	requestPayload := map[string]any{"keys": keys, "blobs": blobs}
	hasKeyables := len(asMap(keys["keyableParents"]))+len(asMap(keys["blockKeyableParents"])) > 0
	if hasKeyables {
		auth := s.lookupAuth(accountID)
		authID := asString(auth["deviceId"])
		if authID == "" {
			authID = asString(auth["userId"])
		}
		chain, err := s.userTrustChain(accountID, authID)
		if err != nil {
			return fail(err)
		}
		signed, err := crypto.SignUpdateEnvsTrustChain(chain, authPrivkey(s, accountID))
		if err != nil {
			return fail(err)
		}
		requestPayload["encryptedByTrustChain"] = map[string]any{"data": signed.Data}
	}

	res, err := postAPI(api, s, accountID, "envkey/api/REENCRYPT_ENVS",
		requestPayload, client, []string{"orgAction"}, s.graphUpdatedAt(accountID), nil)
	if err != nil {
		return fail(err)
	}
	if graph, ok := res["graph"].(map[string]any); ok {
		acct["graph"] = graph
		acct["graphUpdatedAt"] = res["graphUpdatedAt"]
		s.clearOrphanedEnvUpdates(accountID)
	} else if diffsRaw, ok := res["diffs"]; ok {
		patched, err := applyGraphPatch(acct["graph"], diffsRaw)
		if err != nil {
			return fail(err)
		}
		acct["graph"] = patched
		acct["graphUpdatedAt"] = res["graphUpdatedAt"]
		s.clearOrphanedEnvUpdates(accountID)
	}

	envs := asMap(acct["envs"])
	if envs == nil {
		envs = map[string]any{}
		acct["envs"] = envs
	}
	for composite, value := range envsAfter {
		envs[composite] = value
	}
	changesets := asMap(acct["changesets"])
	if changesets == nil {
		changesets = map[string]any{}
		acct["changesets"] = changesets
	}
	for id, value := range changesetsAfter {
		changesets[id] = value
	}
	envsFetchedAt := asMap(acct["envsFetchedAt"])
	if envsFetchedAt == nil {
		envsFetchedAt = map[string]any{}
		acct["envsFetchedAt"] = envsFetchedAt
	}
	for _, id := range envIDs {
		env := asMap(s.graph(accountID)[id])
		if env == nil {
			continue
		}
		parentID := asString(env["envParentId"])
		if updated, ok := asMap(s.graph(accountID)[parentID])["envsOrLocalsUpdatedAt"]; ok {
			envsFetchedAt[parentID] = updated
		}
	}
	end()
	return nil, nil
}

func authPrivkey(s *stateStore, accountID string) *crypto.Privkey {
	privkey, _ := s.accountPrivkey(accountID)
	return privkey
}
