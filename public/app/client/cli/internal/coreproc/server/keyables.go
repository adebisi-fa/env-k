package server

// Keyable key generation (task 7.3c): CREATE_SERVER / CREATE_LOCAL_KEY create
// the keyable parent via the ordinary graph proxy, then GENERATE_KEY generates
// its envkey (keypair + encrypted privkey + signed pubkey + signed trusted
// root) and wraps the environment's config keys for it
// (core_process/src/handlers/keyable_parents.ts).

import (
	"encoding/json"
	"errors"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const (
	actionGenerateKey    = "envkey/client/GENERATE_KEY"
	actionCreateServer   = "envkey/client/CREATE_SERVER"
	actionCreateLocalKey = "envkey/client/CREATE_LOCAL_KEY"
)

func omitKeys(source map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for key, value := range source {
		out[key] = value
	}
	for _, key := range keys {
		delete(out, key)
	}
	return out
}

// createKeyableParent mirrors getCreateKeyableParentHandler.
func (s *stateStore) createKeyableParent(accountID, clientID, actionType string, payload map[string]any, client any, api apiPoster, now int64) (any, error) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return nil, errors.New("Authentication required.")
	}
	keyableParentType := "server"
	createAction := "envkey/api/CREATE_SERVER"
	statusKey, errorKey := "isCreatingServer", "createServerErrors"
	if actionType == actionCreateLocalKey {
		keyableParentType = "localKey"
		createAction = "envkey/api/CREATE_LOCAL_KEY"
		statusKey, errorKey = "isCreatingLocalKey", "createLocalKeyErrors"
	}
	environmentID := asString(payload["environmentId"])

	c := s.clientSlice(clientID)
	status := asMap(c[statusKey])
	if status == nil {
		status = map[string]any{}
		c[statusKey] = status
	}
	status[environmentID] = true
	if errs := asMap(c[errorKey]); errs != nil {
		delete(errs, environmentID)
	}
	end := func() { delete(asMap(c[statusKey]), environmentID) }
	fail := func(err error) (any, error) {
		errs := asMap(c[errorKey])
		if errs == nil {
			errs = map[string]any{}
			c[errorKey] = errs
		}
		errs[environmentID] = clientError(err)
		end()
		return nil, err
	}

	apiPayload := omitKeys(payload, "skipGenerateKey", "v1EnvkeyIdPart", "v1EncryptionKey", "v1Payload")
	if _, err := s.proxyGraphAction(accountID, createAction, apiPayload, client, api, recordedActionSubset[createAction]); err != nil {
		return fail(err)
	}
	if skip, _ := payload["skipGenerateKey"].(bool); skip {
		end()
		return nil, nil
	}

	// Find the created keyable parent: createdAt == the new graphUpdatedAt in
	// the target environment.
	graphUpdatedAt, _ := numberInt(acct["graphUpdatedAt"])
	var created map[string]any
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj == nil || asString(obj["type"]) != keyableParentType {
			continue
		}
		if asString(obj["environmentId"]) != environmentID {
			continue
		}
		if createdAt, _ := numberInt(obj["createdAt"]); createdAt == graphUpdatedAt {
			created = obj
			break
		}
	}
	if created == nil {
		return fail(errors.New("created keyable parent not found"))
	}

	generatePayload := map[string]any{
		"appId":             payload["appId"],
		"keyableParentType": created["type"],
		"keyableParentId":   created["id"],
	}
	for _, key := range []string{"v1Payload", "v1EnvkeyIdPart", "v1EncryptionKey"} {
		if value, ok := payload[key]; ok && value != nil {
			generatePayload[key] = value
		}
	}
	if _, err := s.generateKey(accountID, clientID, generatePayload, client, api, now); err != nil {
		return fail(err)
	}
	end()
	return nil, nil
}

// generateKey mirrors the api GENERATE_KEY action: handlers/keyable_parents.ts.
func (s *stateStore) generateKey(accountID, clientID string, payload map[string]any, client any, api apiPoster, now int64) (map[string]any, error) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return nil, errors.New("Action requires authentication")
	}
	auth := s.lookupAuth(accountID)
	keyableParentID := asString(payload["keyableParentId"])
	if auth == nil || keyableParentID == "" {
		return nil, errors.New("Action requires authentication")
	}
	trustedRoot := asMap(acct["trustedRoot"])
	if len(trustedRoot) == 0 {
		return nil, errors.New("Requires trustedRoot")
	}

	c := s.clientSlice(clientID)
	generating := asMap(c["isGeneratingKey"])
	if generating == nil {
		generating = map[string]any{}
		c["isGeneratingKey"] = generating
	}
	generating[keyableParentID] = true
	if errs := asMap(c["generateKeyErrors"]); errs != nil {
		delete(errs, keyableParentID)
	}
	end := func() { delete(asMap(c["isGeneratingKey"]), keyableParentID) }
	fail := func(err error) (map[string]any, error) {
		errs := asMap(c["generateKeyErrors"])
		if errs == nil {
			errs = map[string]any{}
			c["generateKeyErrors"] = errs
		}
		errs[keyableParentID] = clientError(err)
		end()
		return nil, err
	}

	currentPrivkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return fail(err)
	}
	envkeyIDPart := asString(payload["v1EnvkeyIdPart"])
	if envkeyIDPart == "" {
		key, err := crypto.GenerateSymmetricKey()
		if err != nil {
			return fail(err)
		}
		envkeyIDPart = "ek" + key
	}
	encryptionKey := asString(payload["v1EncryptionKey"])
	if encryptionKey == "" {
		key, err := crypto.GenerateSymmetricKey()
		if err != nil {
			return fail(err)
		}
		encryptionKey = key
	}

	pubkey, generatedPrivkey, err := crypto.GenerateKeypair()
	if err != nil {
		return fail(err)
	}
	encryptedPrivkey, err := crypto.EncryptRecoveryPrivkey(generatedPrivkey, encryptionKey)
	if err != nil {
		return fail(err)
	}
	signedPubkey, err := crypto.SignPubkey(pubkey, currentPrivkey)
	if err != nil {
		return fail(err)
	}
	signedTrustedRoot, err := crypto.SignJsonTS(trustedRoot, generatedPrivkey)
	if err != nil {
		return fail(err)
	}
	rawPubkey, err := pubkeyToRaw(signedPubkey)
	if err != nil {
		return fail(err)
	}
	pubkeyID, err := pubkeyHash(signedPubkey)
	if err != nil {
		return fail(err)
	}

	currentDeviceID := asString(auth["deviceId"])
	if currentDeviceID == "" {
		currentDeviceID = asString(auth["userId"])
	}
	currentUserPubkeyID, err := rawPubkeyHash(asMap(s.graph(accountID)[currentDeviceID])["pubkey"])
	if err != nil {
		return fail(err)
	}

	// ADD_TRUSTED_SESSION_PUBKEY (account slice).
	sessionPubkeys := asMap(acct["trustedSessionPubkeys"])
	if sessionPubkeys == nil {
		sessionPubkeys = map[string]any{}
		acct["trustedSessionPubkeys"] = sessionPubkeys
	}
	sessionPubkeys[pubkeyID] = []any{"generatedEnvkey", rawPubkey, currentUserPubkeyID}

	keyableParent := asMap(s.graph(accountID)[keyableParentID])
	if keyableParent == nil {
		return fail(errors.New("keyable parent not found"))
	}
	keyableParentType := asString(payload["keyableParentType"])
	if keyableParentType == "" {
		keyableParentType = asString(keyableParent["type"])
	}
	appID := asString(payload["appId"])
	if appID == "" {
		appID = asString(keyableParent["appId"])
	}

	cloned, err := deepCopyJSON(s.graph(accountID))
	if err != nil {
		return fail(err)
	}
	proposedRaw := asMap(cloned)
	proposedRaw["generatedEnvkey"] = map[string]any{
		"type": "generatedEnvkey", "id": "generatedEnvkey",
		"appId": appID, "keyableParentId": keyableParentID,
		"keyableParentType": keyableParentType,
		"pubkey":            rawPubkey, "pubkeyId": pubkeyID,
		"creatorId":       asString(auth["userId"]),
		"signedById":      currentDeviceID,
		"pubkeyUpdatedAt": now, "envkeyShort": "", "envkeyIdPartHash": "",
		"environmentId": asString(keyableParent["environmentId"]),
		"createdAt":     now, "updatedAt": now, "blobsUpdatedAt": now,
	}
	proposed, err := graphForAuthz(proposedRaw)
	if err != nil {
		return fail(err)
	}
	current, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return fail(err)
	}
	scope := coreproc.OrgAccessScope{KeyableParentIDs: coreproc.NewIDsScope(keyableParentID)}
	toSet := coreproc.KeySetDifference(
		proposed.CurrentEncryptedKeys(scope, now, true),
		current.CurrentEncryptedKeys(scope, now, true),
	)
	envs, changesets := coreproc.RequiredEnvsForKeySet(proposed, toSet)
	if err := s.ensureEnvParentsFetched(accountID, envs, changesets, true, client, api); err != nil {
		return fail(err)
	}
	envParams, err := s.encryptedKeyParamsForKeySet(accountID, proposedRaw, proposed, toSet)
	if err != nil {
		return fail(err)
	}

	requestPayload := map[string]any{
		"appId": appID, "keyableParentId": keyableParentID,
		"keyableParentType": keyableParentType,
		"pubkey":            rawPubkey,
		"encryptedPrivkey":  map[string]any{"data": encryptedPrivkey.Data, "nonce": encryptedPrivkey.Nonce},
		"envkeyIdPart":      envkeyIDPart,
		"signedTrustedRoot": map[string]any{"data": signedTrustedRoot.Data},
	}
	if v1, ok := payload["v1Payload"]; ok && v1 != nil {
		requestPayload["v1Payload"] = v1
	}
	for key, value := range envParams {
		requestPayload[key] = value
	}

	graphUpdatedAt := s.graphUpdatedAt(accountID)
	res, err := api.postAPIAction(s, accountID, "envkey/api/GENERATE_KEY",
		requestPayload, client, []string{"orgAction"}, graphUpdatedAt, nil)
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

	result := map[string]any{
		"envkeyIdPart": envkeyIDPart, "encryptionKey": encryptionKey,
		"keyableParentId": keyableParentID,
	}
	generated := asMap(c["generatedEnvkeys"])
	if generated == nil {
		generated = map[string]any{}
		c["generatedEnvkeys"] = generated
	}
	generated[keyableParentID] = result
	end()
	return result, nil
}

func pubkeyToRaw(pubkey *crypto.Pubkey) (map[string]any, error) {
	raw, err := json.Marshal(wirePubkey{Keys: pubkey.Keys, Signature: pubkey.Signature})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
