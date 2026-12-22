package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func envComposite(environmentID, envPart string) string {
	return environmentID + "||" + envPart
}

func compositeEnvPart(composite string) (environmentID, envPart string) {
	parts := strings.SplitN(composite, "||", 2)
	if len(parts) == 1 {
		return parts[0], ""
	}
	return parts[0], parts[1]
}

func (s *stateStore) envEntry(accountID, composite string) map[string]any {
	acct := s.accountStates[accountID]
	if acct == nil {
		return nil
	}
	envs, _ := acct["envs"].(map[string]any)
	if envs == nil {
		return nil
	}
	return asMap(envs[composite])
}

func (s *stateStore) graphUpdatedAt(accountID string) any {
	acct := s.accountStates[accountID]
	if acct == nil {
		return nil
	}
	return acct["graphUpdatedAt"]
}

// fetchEnvs mirrors core_process handlers/envs.ts FETCH_ENVS and
// lib/envs/decrypt.ts: call the API, unwrap per-user keys with the device
// privkey, decrypt blobs, then merge the plaintext into the account state.
// envParentHasLocalEnvs reports whether any environment in the parent has its
// env part in account state (the envs map is not persisted across restarts).
func (s *stateStore) envParentHasLocalEnvs(accountID, envParentID string) bool {
	for _, raw := range s.graph(accountID) {
		env := asMap(raw)
		if env == nil || asString(env["type"]) != "environment" ||
			asString(env["envParentId"]) != envParentID {
			continue
		}
		if s.envEntry(accountID, envComposite(asString(env["id"]), "env")) != nil {
			return true
		}
	}
	return false
}

func (s *stateStore) fetchEnvs(accountID string, rootPayload map[string]any, requestClient any, api apiPoster) (map[string]any, error) {
	if s.ensureAccount(accountID) == nil {
		return nil, errors.New("Action requires authentication")
	}
	// A persisted envsFetchedAt/graphUpdatedAt can outlive the env data (envs
	// are not persisted), so the API would 304 and leave state empty. Force a
	// full fetch when a requested parent has no local env parts yet.
	forceFull := truthy(rootPayload["forceFull"])
	if !forceFull {
		for parentID, raw := range asMap(rootPayload["byEnvParentId"]) {
			if truthy(asMap(raw)["envs"]) && !s.envParentHasLocalEnvs(accountID, parentID) {
				forceFull = true
				break
			}
		}
	}
	rootPayload["forceFull"] = forceFull
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return nil, err
	}
	byEnvParent, _ := rootPayload["byEnvParentId"].(map[string]any)
	apiPayload := map[string]any{"byEnvParentId": map[string]any{}}
	apiByParent := apiPayload["byEnvParentId"].(map[string]any)

	acct := s.accountStates[accountID]
	envsFetchedAt := asMap(acct["envsFetchedAt"])
	graphUpdatedAt := s.graphUpdatedAt(accountID)

	for envParentID, raw := range byEnvParent {
		entry := map[string]any{}
		src := asMap(raw)
		for k, v := range src {
			entry[k] = v
		}
		envs, _ := entry["envs"].(bool)
		changesets, _ := entry["changesets"].(bool)
		if envs && !changesets {
			var createdAfter any
			if graphUpdatedAt != nil {
				createdAfter = graphUpdatedAt
			}
			if fetched := envsFetchedAt[envParentID]; fetched != nil {
				if fetchedN, ok := numberInt(fetched); ok {
					if createdN, ok := numberInt(createdAfter); !ok || fetchedN < createdN {
						createdAfter = fetched
					}
				}
			}
			if earliest, ok := s.earliestPendingAt(accountID, envParentID); ok {
				if createdN, ok := numberInt(createdAfter); !ok || earliest < createdN {
					createdAfter = json.Number(fmt.Sprint(earliest))
				}
			}
			if createdAfter != nil {
				entry["changesets"] = true
				entry["changesetOptions"] = map[string]any{"createdAfter": createdAfter}
			}
		}
		apiByParent[envParentID] = entry
	}

	res, err := postAPI(api, s, accountID, "envkey/api/FETCH_ENVS", apiPayload,
		requestClient, []string{"fetchMetaAction"}, graphUpdatedAt, nil)
	if err != nil {
		return nil, err
	}
	if asString(res["type"]) == "notModified" {
		return map[string]any{"type": "notModified"}, nil
	}

	decryptedEnvs, decryptedChangesets, err := s.decryptEnvsResponse(accountID, res, privkey, truthy(rootPayload["keysOnly"]))
	if err != nil {
		return nil, err
	}
	timestamp := res["timestamp"]
	if err := s.applyFetchedEnvs(accountID, rootPayload, decryptedEnvs, decryptedChangesets, timestamp); err != nil {
		return nil, err
	}
	return map[string]any{
		"envs":       decryptedEnvs,
		"changesets": decryptedChangesets,
		"timestamp":  timestamp,
	}, nil
}

func (s *stateStore) earliestPendingAt(accountID, envParentID string) (int64, bool) {
	acct := s.accountStates[accountID]
	if acct == nil {
		return 0, false
	}
	var earliest int64
	found := false
	for _, raw := range asSlice(acct["pendingEnvUpdates"]) {
		action := asMap(raw)
		meta := asMap(action["meta"])
		environmentID := asString(meta["environmentId"])
		envParent := strings.SplitN(environmentID, "|", 2)[0]
		if envParent != envParentID {
			continue
		}
		if at, ok := numberInt(meta["pendingAt"]); ok && (!found || at < earliest) {
			earliest = at
			found = true
		}
	}
	return earliest, found
}

func decodeEncryptedData(raw any) (*crypto.EncryptedData, error) {
	m := asMap(raw)
	if m == nil {
		return nil, errors.New("missing encrypted data")
	}
	return &crypto.EncryptedData{Data: asString(m["data"]), Nonce: asString(m["nonce"])}, nil
}

func (s *stateStore) decryptEnvsResponse(accountID string, res map[string]any, privkey *crypto.Privkey, keysOnly bool) (map[string]any, map[string]any, error) {
	return s.decryptEnvsResponseWithGraph(accountID, s.graph(accountID), res, privkey, keysOnly)
}

// decryptEnvsResponseWithGraph decrypts an envs/changesets response against
// the account's graph and verifies each encryptedById keyable before use, like
// TS decryptEnvs/decryptChangesets (LOAD_* install their response graph/root
// before decrypting).
func (s *stateStore) decryptEnvsResponseWithGraph(accountID string, graph map[string]any, res map[string]any, privkey *crypto.Privkey, keysOnly bool) (map[string]any, map[string]any, error) {
	envsResult := asMap(res["envs"])
	changesetsResult := asMap(res["changesets"])

	verified := map[string]bool{}
	verifyKeyable := func(keyableID string) error {
		if verified[keyableID] {
			return nil
		}
		if err := s.verifyOrgKeyable(accountID, keyableID); err != nil {
			return err
		}
		verified[keyableID] = true
		return nil
	}

	decryptedEnvs := map[string]any{}
	if envsResult != nil {
		keys := asMap(envsResult["keys"])
		blobs := asMap(envsResult["blobs"])
		for composite, rawKey := range keys {
			keyObj := asMap(rawKey)
			encryptedByID := asString(keyObj["encryptedById"])
			encryptedBy := asMap(graph[encryptedByID])
			if encryptedBy == nil {
				return nil, nil, fmt.Errorf("encryptedById %s not found in graph", encryptedByID)
			}
			if err := verifyKeyable(encryptedByID); err != nil {
				return nil, nil, fmt.Errorf("verify keyable %s: %w", encryptedByID, err)
			}
			encryptorPubkey, err := decodePubkey(encryptedBy["pubkey"])
			if err != nil {
				return nil, nil, err
			}
			encKey, err := decodeEncryptedData(keyObj["data"])
			if err != nil {
				return nil, nil, err
			}
			plainKey, err := crypto.Decrypt(encKey, encryptorPubkey, privkey)
			if err != nil {
				return nil, nil, fmt.Errorf("decrypt env key %s: %w", composite, err)
			}
			if keysOnly {
				decryptedEnvs[composite] = map[string]any{"key": string(plainKey), "env": map[string]any{}}
				continue
			}
			blob := asMap(blobs[composite])
			if blob == nil {
				return nil, nil, fmt.Errorf("missing encrypted blob %s", composite)
			}
			encBlob, err := decodeEncryptedData(blob["data"])
			if err != nil {
				return nil, nil, err
			}
			plainBlob, err := crypto.DecryptSymmetric(encBlob, plainKey)
			if err != nil {
				return nil, nil, fmt.Errorf("decrypt env blob %s: %w", composite, err)
			}
			var env map[string]any
			if err := json.Unmarshal(plainBlob, &env); err != nil {
				return nil, nil, fmt.Errorf("parse env %s: %w", composite, err)
			}
			decryptedEnvs[composite] = map[string]any{"key": string(plainKey), "env": env}
		}
		// Blobs without a per-user key are plaintext empty values in the
		// optimized-empty-envs protocol (org.optimizeEmptyEnvs).
		if !keysOnly {
			for composite, rawBlob := range blobs {
				if _, ok := keys[composite]; ok {
					continue
				}
				blob := asMap(rawBlob)
				data := asMap(blob["data"])
				plain := asString(data["data"])
				if !isValidEmptyVal(plain) {
					return nil, nil, errors.New("invalid empty value")
				}
				var env map[string]any
				if err := json.Unmarshal([]byte(plain), &env); err != nil {
					return nil, nil, fmt.Errorf("parse empty env %s: %w", composite, err)
				}
				decryptedEnvs[composite] = map[string]any{"key": "", "env": env}
			}
		}
	}

	decryptedChangesets := map[string]any{}
	if changesetsResult != nil {
		keys := asMap(changesetsResult["keys"])
		blobs := asMap(changesetsResult["blobs"])
		for environmentID, rawKey := range keys {
			keyObj := asMap(rawKey)
			encryptedByID := asString(keyObj["encryptedById"])
			encryptedBy := asMap(graph[encryptedByID])
			if encryptedBy == nil {
				return nil, nil, fmt.Errorf("changeset encryptedById %s not found", encryptedByID)
			}
			if err := verifyKeyable(encryptedByID); err != nil {
				return nil, nil, fmt.Errorf("verify changeset keyable %s: %w", encryptedByID, err)
			}
			encryptorPubkey, err := decodePubkey(encryptedBy["pubkey"])
			if err != nil {
				return nil, nil, err
			}
			encKey, err := decodeEncryptedData(keyObj["data"])
			if err != nil {
				return nil, nil, err
			}
			plainKey, err := crypto.Decrypt(encKey, encryptorPubkey, privkey)
			if err != nil {
				return nil, nil, fmt.Errorf("decrypt changeset key %s: %w", environmentID, err)
			}
			if keysOnly {
				decryptedChangesets[environmentID] = map[string]any{
					"key": string(plainKey), "changesets": []any{},
				}
				continue
			}
			byBlob := asSlice(blobs[environmentID])
			changesets := make([]any, 0, len(byBlob))
			for _, rawBlob := range byBlob {
				blob := asMap(rawBlob)
				encBlob, err := decodeEncryptedData(blob["data"])
				if err != nil {
					return nil, nil, err
				}
				plainBlob, err := crypto.DecryptSymmetric(encBlob, plainKey)
				if err != nil {
					return nil, nil, fmt.Errorf("decrypt changeset %s: %w", environmentID, err)
				}
				var payloads []map[string]any
				if err := json.Unmarshal(plainBlob, &payloads); err != nil {
					return nil, nil, err
				}
				createdByID := asString(blob["createdById"])
				if createdByID == "" {
					createdByID = asString(blob["encryptedById"])
				}
				for _, payload := range payloads {
					entry := map[string]any{
						"actions":       payload["actions"],
						"createdAt":     blob["createdAt"],
						"encryptedById": blob["encryptedById"],
						"createdById":   createdByID,
						"id":            blob["changesetId"],
					}
					if message, ok := payload["message"]; ok {
						entry["message"] = message
					}
					changesets = append(changesets, entry)
				}
			}
			decryptedChangesets[environmentID] = map[string]any{
				"key":        string(plainKey),
				"changesets": changesets,
			}
		}
	}
	return decryptedEnvs, decryptedChangesets, nil
}

// isValidEmptyVal mirrors blob/index.ts: only the protocol's exact empty
// JSON encodings may be accepted as unkeyed plaintext.
func isValidEmptyVal(value string) bool {
	switch value {
	case `{}`,
		`{"variables":{},"inherits":{}}`,
		`{"inherits":{},"variables":{}}`,
		`{"variables":{}}`,
		`{"inherits":{}}`:
		return true
	}
	return false
}

func (s *stateStore) applyFetchedEnvs(accountID string, rootPayload map[string]any, decryptedEnvs, decryptedChangesets map[string]any, timestamp any) error {
	acct := s.accountStates[accountID]
	if acct == nil {
		return errors.New("account state missing")
	}
	graph := s.graph(accountID)

	fetchedParents := map[string]bool{}
	requestedChangesets := map[string]bool{}
	for envParentID, raw := range asMap(rootPayload["byEnvParentId"]) {
		fetchedParents[envParentID] = true
		if flags := asMap(raw); flags != nil {
			requestedChangesets[envParentID], _ = flags["changesets"].(bool)
		}
	}

	ts, _ := numberInt(timestamp)
	forceFull := truthy(rootPayload["forceFull"])
	envs := asMap(acct["envs"])
	if envs == nil {
		envs = map[string]any{}
		acct["envs"] = envs
	}
	envsFetchedAt := asMap(acct["envsFetchedAt"])
	if envsFetchedAt == nil {
		envsFetchedAt = map[string]any{}
		acct["envsFetchedAt"] = envsFetchedAt
	}
	// Clear every cached part of an environment that the response returns, so
	// parts omitted by the server (revoked/removed) do not survive. Envs absent
	// from a partial/keys-only response keep their cache.
	returnedByEnv := map[string]bool{}
	for composite := range decryptedEnvs {
		envID, _ := compositeEnvPart(composite)
		returnedByEnv[envID] = true
	}
	for parentID, raw := range asMap(rootPayload["byEnvParentId"]) {
		if !truthy(asMap(raw)["envs"]) {
			continue
		}
		if fetched, ok := numberInt(envsFetchedAt[parentID]); !forceFull && ok && !(ts > fetched) {
			continue
		}
		for composite := range envs {
			envID, _ := compositeEnvPart(composite)
			if !returnedByEnv[envID] {
				continue
			}
			envParentID := envID
			if env := asMap(graph[envID]); env != nil {
				envParentID = asString(env["envParentId"])
			} else {
				envParentID = strings.SplitN(envID, "|", 2)[0]
			}
			if envParentID == parentID {
				delete(envs, composite)
			}
		}
	}
	for composite, val := range decryptedEnvs {
		envID, _ := compositeEnvPart(composite)
		envParentID := envID
		if env := asMap(graph[envID]); env != nil {
			envParentID = asString(env["envParentId"])
		} else {
			envParentID = strings.SplitN(envID, "|", 2)[0]
		}
		if fetched, ok := numberInt(envsFetchedAt[envParentID]); ok && !forceFull && !(ts > fetched) {
			continue
		}
		envs[composite] = val
	}
	for envParentID := range fetchedParents {
		envParent := asMap(graph[envParentID])
		if envParent == nil {
			continue
		}
		if updated, ok := envParent["envsOrLocalsUpdatedAt"]; ok {
			envsFetchedAt[envParentID] = updated
		}
	}

	changesets := asMap(acct["changesets"])
	if changesets == nil {
		changesets = map[string]any{}
		acct["changesets"] = changesets
	}
	changesetsFetchedAt := asMap(acct["changesetsFetchedAt"])
	if changesetsFetchedAt == nil {
		changesetsFetchedAt = map[string]any{}
		acct["changesetsFetchedAt"] = changesetsFetchedAt
	}
	updatedChangesetParents := map[string]bool{}
	for envID, raw := range decryptedChangesets {
		envParentID := envID
		if env := asMap(graph[envID]); env != nil {
			envParentID = asString(env["envParentId"])
		} else {
			envParentID = strings.SplitN(envID, "|", 2)[0]
		}
		if fetched, ok := numberInt(changesetsFetchedAt[envParentID]); ok && !forceFull && !(ts > fetched) {
			continue
		}
		entry := asMap(raw)
		list := asSlice(entry["changesets"])
		if len(list) > 0 {
			changesets[envID] = entry
			updatedChangesetParents[envParentID] = true
		} else if key := asString(entry["key"]); key != "" {
			existing := asMap(changesets[envID])
			old := []any{}
			if existing != nil {
				if list := asSlice(existing["changesets"]); list != nil {
					old = list
				}
			}
			changesets[envID] = map[string]any{"key": key, "changesets": old}
		}
	}
	for envParentID := range updatedChangesetParents {
		if requestedChangesets[envParentID] {
			changesetsFetchedAt[envParentID] = ts
		} else {
			delete(changesetsFetchedAt, envParentID)
		}
	}
	return nil
}

func (s *stateStore) pendingEnvUpdates(accountID string) []any {
	acct := s.accountStates[accountID]
	if acct == nil {
		return nil
	}
	return asSlice(acct["pendingEnvUpdates"])
}

func (s *stateStore) pendingEnvironmentIDs(accountID string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range s.pendingEnvUpdates(accountID) {
		meta := asMap(asMap(raw)["meta"])
		envID := asString(meta["environmentId"])
		if envID != "" && !seen[envID] {
			seen[envID] = true
			out = append(out, envID)
		}
	}
	return out
}

func applyPendingToEnv(env map[string]any, pending []any) (map[string]any, error) {
	cloned, err := deepCopyJSON(env)
	if err != nil {
		return nil, err
	}
	out, _ := cloned.(map[string]any)
	for _, raw := range pending {
		action := asMap(raw)
		payload := asMap(action["payload"])
		diffs := payload["diffs"]
		if diffs == nil {
			continue
		}
		patch, err := json.Marshal(diffs)
		if err != nil {
			return nil, err
		}
		updated, err := coreproc.ApplyPatch(out, patch)
		if err != nil {
			return nil, err
		}
		out, _ = updated.(map[string]any)
	}
	return out, nil
}

func deepCopyJSON(value any) (any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}
