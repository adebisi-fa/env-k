package server

// CREATE_RECOVERY_KEY (task 7.3c): a 12-word phrase seals the recovery
// privkey; the recovery pubkey is signed by the device, the trusted root is
// signed by the recovery key, and the env keys the user can read are wrapped
// for it (core_process handlers/recovery_keys.ts:567-614).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

func sha256Sum(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

const (
	actionCreateRecoveryKey = "envkey/client/CREATE_RECOVERY_KEY"
	actionLoadRecoveryKey   = "envkey/client/LOAD_RECOVERY_KEY"
	actionRedeemRecoveryKey = "envkey/client/REDEEM_RECOVERY_KEY"
)

// trustChainFromRoot converts the account's RootTrustChain map (pubkeyId →
// ["root", pubkey]) into the SDK's ordered TrustChain.
func trustChainFromRoot(trustedRoot map[string]any) (*crypto.TrustChain, error) {
	chain := &crypto.TrustChain{}
	for pubkeyID, raw := range trustedRoot {
		entry := asSlice(raw)
		if len(entry) < 2 {
			return nil, errors.New("invalid trustedRoot entry")
		}
		pubkey, err := decodePubkey(entry[1])
		if err != nil {
			return nil, err
		}
		chain.Entries = append(chain.Entries, crypto.TrustEntry{
			PubkeyID: pubkeyID,
			Trusted:  crypto.TrustedPubkey{Type: asString(entry[0]), Pubkey: pubkey},
		})
	}
	return chain, nil
}

func (s *stateStore) createRecoveryKey(accountID, clientID string, client any, api apiPoster) (any, error) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return nil, errors.New("Action requires authentication")
	}
	c := s.clientSlice(clientID)
	c["isGeneratingRecoveryKey"] = true
	delete(c, "generateRecoveryKeyError")
	end := func() { delete(c, "isGeneratingRecoveryKey") }
	fail := func(err error) (any, error) {
		c["generateRecoveryKeyError"] = clientError(err)
		end()
		return nil, err
	}

	info, err := s.actorKeyInfo(accountID)
	if err != nil {
		return fail(err)
	}
	phrase, err := crypto.GenerateRecoveryPhrase()
	if err != nil {
		return fail(err)
	}
	chain, err := trustChainFromRoot(info.trustedRoot)
	if err != nil {
		return fail(err)
	}
	artifacts, _, err := crypto.NewRecoveryKey(info.hostURL, phrase, info.privkey, chain)
	if err != nil {
		return fail(err)
	}
	signedPubkeyRaw, err := orderedPubkeyJSON(artifacts.RecoveryKey.Pubkey)
	if err != nil {
		return fail(err)
	}
	envParams, err := s.encryptedKeyParamsForDeviceOrInvitee(accountID,
		artifacts.RecoveryKey.Pubkey, info.userID, nil, client, api)
	if err != nil {
		return fail(err)
	}

	requestPayload := map[string]any{
		"recoveryKey": map[string]any{
			"identityHash": artifacts.RecoveryKey.IdentityHash,
			"pubkey":       rawJSONValue(signedPubkeyRaw),
			"encryptedPrivkey": map[string]any{
				"data":  artifacts.RecoveryKey.EncryptedPrivkey.Data,
				"nonce": artifacts.RecoveryKey.EncryptedPrivkey.Nonce,
			},
		},
		"signedTrustedRoot": map[string]any{"data": artifacts.SignedTrustedRoot.Data},
	}
	for key, value := range envParams {
		requestPayload[key] = value
	}

	graphUpdatedAt := s.graphUpdatedAt(accountID)
	res, err := api.postAPIAction(s, accountID, "envkey/api/CREATE_RECOVERY_KEY",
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

	result := map[string]any{"encryptionKey": phrase}
	c["generatedRecoveryKey"] = result
	end()
	return result, nil
}

// clearRecoveryTrustState mirrors the LOAD/REDEEM recovery failure producers:
// drop graph, trust roots, and session pubkeys. With no account in context,
// fail closed for every loaded account.
func (s *stateStore) clearRecoveryTrustState(accountID string) {
	clear := func(acct map[string]any) {
		if acct == nil {
			return
		}
		acct["graph"] = map[string]any{}
		delete(acct, "graphUpdatedAt")
		delete(acct, "signedTrustedRoot")
		delete(acct, "trustedRoot")
		acct["trustedSessionPubkeys"] = map[string]any{}
	}
	if accountID != "" {
		clear(s.accountStates[accountID])
		return
	}
	for _, acct := range s.accountStates {
		clear(acct)
	}
}

func rawJSONValue(raw []byte) map[string]any {
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// loadRecoveryKey mirrors handlers/recovery_keys.ts LOAD_RECOVERY_KEY.
func (s *stateStore) loadRecoveryKey(accountID, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	lp, ok := api.(lifecyclePoster)
	if !ok {
		return nil, errors.New("custom-auth poster unavailable")
	}
	c := s.clientSlice(clientID)
	c["isLoadingRecoveryKey"] = true
	for _, key := range []string{"loadedRecoveryKey", "loadedRecoveryPrivkey", "loadedRecoveryKeyEmailToken",
		"loadedRecoveryKeyIdentityHash", "loadedRecoveryKeyHostUrl", "loadedRecoveryKeyOrgId"} {
		delete(c, key)
	}
	delete(c, "loadRecoveryKeyError")
	resolvedAccountID := ""
	end := func() { delete(c, "isLoadingRecoveryKey") }
	fail := func(err error) (any, error) {
		c["loadRecoveryKeyError"] = clientError(err)
		for _, key := range []string{"loadedRecoveryKey", "loadedRecoveryPrivkey", "loadedRecoveryKeyEmailToken",
			"loadedRecoveryKeyIdentityHash", "loadedRecoveryKeyHostUrl", "loadedRecoveryKeyOrgId"} {
			delete(c, key)
		}
		s.clearRecoveryTrustState(accountID)
		if resolvedAccountID != "" && resolvedAccountID != accountID {
			s.clearRecoveryTrustState(resolvedAccountID)
		}
		end()
		return nil, err
	}

	encryptionKey := asString(payload["encryptionKey"])
	hostURL := asString(payload["hostUrl"])
	emailToken := asString(payload["emailToken"])
	if encryptionKey == "" || hostURL == "" {
		return fail(errors.New("invalid LOAD_RECOVERY_KEY payload"))
	}
	identityHash, err := crypto.RecoveryKeyIdentityHash(hostURL, encryptionKey)
	if err != nil {
		return fail(err)
	}
	res, err := lp.postActionWithAuthAtHost(s, "https://"+hostURL, "envkey/api/LOAD_RECOVERY_KEY",
		map[string]any{"emailToken": emailToken}, client,
		map[string]any{"type": "loadRecoveryKeyAuthParams", "identityHash": identityHash},
		[]string{"fetchMetaAction", "authAction"}, nil)
	if err != nil {
		return fail(err)
	}
	if asString(res["type"]) != "loadedRecoveryKey" {
		return fail(errors.New("recovery key not available"))
	}
	recoveryKey := asMap(res["recoveryKey"])
	graph := asMap(res["graph"])
	if recoveryKey == nil || graph == nil {
		return fail(errors.New("invalid load response"))
	}
	resolvedAccountID = asString(recoveryKey["userId"])
	c["loadedRecoveryKey"] = recoveryKey
	if orgID := asString(res["orgId"]); orgID != "" {
		c["loadedRecoveryKeyOrgId"] = orgID
	}

	encryptedPrivkey := asMap(recoveryKey["encryptedPrivkey"])
	var encData crypto.EncryptedData
	encData.Data = asString(encryptedPrivkey["data"])
	encData.Nonce = asString(encryptedPrivkey["nonce"])
	privkey, err := crypto.DecryptRecoveryPrivkey(&encData, encryptionKey)
	if err != nil {
		return fail(errors.New("recovery key decryption failed"))
	}
	pubkey, err := decodePubkey(recoveryKey["pubkey"])
	if err != nil {
		return fail(err)
	}
	if err := crypto.VerifyPubkeyWithPrivkey(pubkey, privkey); err != nil {
		return fail(errors.New("recovery key verification failed"))
	}
	trustedRoot, err := decodeSignedTrustedRoot(res["signedTrustedRoot"], recoveryKey["pubkey"])
	if err != nil {
		return fail(errors.New("recovery key verification failed"))
	}
	// LOAD_RECOVERY_KEY decrypts env keys only; blobs are fetched after
	// redemption (TS passes keysOnly=true). Install graph/root first so
	// decryptEnvs verifies encryptedById keyables.
	acct := s.ensureAccount(resolvedAccountID)
	acct["graph"] = res["graph"]
	acct["graphUpdatedAt"] = res["graphUpdatedAt"]
	acct["signedTrustedRoot"] = res["signedTrustedRoot"]
	acct["trustedRoot"] = trustedRoot
	envs, changesets, err := s.decryptEnvsResponse(resolvedAccountID, res, privkey, true)
	if err != nil {
		return fail(err)
	}
	acct["envs"] = envs
	acct["changesets"] = changesets

	c["loadedRecoveryPrivkey"] = privkeyToRaw(privkey)
	c["loadedRecoveryKeyIdentityHash"] = identityHash
	c["loadedRecoveryKeyEmailToken"] = emailToken
	c["loadedRecoveryKeyHostUrl"] = hostURL
	end()
	return map[string]any{
		"envs": envs, "changesets": changesets,
		"loadedRecoveryPrivkey":         privkeyToRaw(privkey),
		"loadedRecoveryKeyIdentityHash": identityHash,
		"loadedRecoveryKeyEmailToken":   emailToken,
		"loadedRecoveryKeyHostUrl":      hostURL,
		"loadedRecoveryKeyOrgId":        c["loadedRecoveryKeyOrgId"],
		"timestamp":                     res["timestamp"],
	}, nil
}

// redeemRecoveryKey mirrors REDEEM_RECOVERY_KEY.
func (s *stateStore) redeemRecoveryKey(accountID, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	lp, ok := api.(lifecyclePoster)
	if !ok {
		return nil, errors.New("custom-auth poster unavailable")
	}
	c := s.clientSlice(clientID)
	recoveryKey := asMap(c["loadedRecoveryKey"])
	privkeyRaw := c["loadedRecoveryPrivkey"]
	identityHash := asString(c["loadedRecoveryKeyIdentityHash"])
	hostURL := asString(c["loadedRecoveryKeyHostUrl"])
	recoveryAccountID := accountID
	fail := func(err error) (any, error) {
		c["redeemRecoveryKeyError"] = clientError(err)
		delete(c, "isRedeemingRecoveryKey")
		for _, key := range []string{"loadedRecoveryKey", "loadedRecoveryPrivkey", "loadedRecoveryKeyEmailToken",
			"loadedRecoveryKeyIdentityHash", "loadedRecoveryKeyHostUrl", "loadedRecoveryKeyOrgId"} {
			delete(c, key)
		}
		s.clearRecoveryTrustState(recoveryAccountID)
		return nil, err
	}
	if recoveryKey == nil || privkeyRaw == nil || identityHash == "" || hostURL == "" {
		return fail(errors.New("recovery key not loaded"))
	}
	resolvedAccountID := asString(recoveryKey["userId"])
	recoveryAccountID = resolvedAccountID
	recoveryPrivkey, err := rawToPrivkey(privkeyRaw)
	if err != nil {
		return fail(err)
	}
	c["isRedeemingRecoveryKey"] = true
	acct := s.ensureAccount(resolvedAccountID)
	trustedRoot := asMap(acct["trustedRoot"])
	if len(trustedRoot) == 0 {
		return fail(errors.New("Requires trustedRoot"))
	}

	deviceName := asString(payload["deviceName"])
	pubkey, privkey, err := crypto.GenerateKeypair()
	if err != nil {
		return fail(err)
	}
	signedPubkey, err := crypto.SignPubkey(pubkey, recoveryPrivkey)
	if err != nil {
		return fail(err)
	}
	signedPubkeyRaw, err := pubkeyToRaw(signedPubkey)
	if err != nil {
		return fail(err)
	}
	creatorDevice := asMap(s.graph(resolvedAccountID)[asString(recoveryKey["creatorDeviceId"])])
	creatorPubkeyID := ""
	if creatorDevice != nil {
		creatorPubkeyID, err = rawPubkeyHash(creatorDevice["pubkey"])
		if err != nil {
			return fail(err)
		}
	}
	// ADD_TRUSTED_SESSION_PUBKEY: id = sha256(JSON.stringify([deviceId, pubkey])).
	sessionIDRaw, err := jsonNoHTML([]any{recoveryKey["deviceId"], signedPubkeyRaw})
	if err != nil {
		return fail(err)
	}
	sum := sha256Sum(sessionIDRaw)
	sessionPubkeys := asMap(acct["trustedSessionPubkeys"])
	if sessionPubkeys == nil {
		sessionPubkeys = map[string]any{}
		acct["trustedSessionPubkeys"] = sessionPubkeys
	}
	sessionPubkeys[sum] = []any{"orgUserDevice", signedPubkeyRaw, recoveryKey["pubkey"], creatorPubkeyID}

	signedTrustedRoot, err := crypto.SignJsonTS(trustedRoot, privkey)
	if err != nil {
		return fail(err)
	}
	signature, err := crypto.SignJsonDetachedTS([]string{identityHash}, recoveryPrivkey)
	if err != nil {
		return fail(err)
	}
	envParams, err := s.encryptedKeyParamsForDeviceOrInviteeWith(resolvedAccountID, privkey, signedPubkeyRaw, resolvedAccountID, nil, client, api, false)
	if err != nil {
		return fail(err)
	}
	requestPayload := map[string]any{
		"device": map[string]any{
			"name":              deviceName,
			"pubkey":            signedPubkeyRaw,
			"signedTrustedRoot": map[string]any{"data": signedTrustedRoot.Data},
		},
	}
	for key, value := range envParams {
		requestPayload[key] = value
	}
	if emailToken := asString(c["loadedRecoveryKeyEmailToken"]); emailToken != "" {
		requestPayload["emailToken"] = emailToken
	}
	res, err := lp.postActionWithAuthAtHost(s, "https://"+hostURL, "envkey/api/REDEEM_RECOVERY_KEY", requestPayload, client,
		map[string]any{"type": "redeemRecoveryKeyAuthParams", "identityHash": identityHash, "signature": signature},
		[]string{"orgAction", "authAction"}, acct["graphUpdatedAt"])
	if err != nil {
		return fail(err)
	}
	snap := s.snapshotAccount(resolvedAccountID)
	if err := s.applyNewAccount(resolvedAccountID, res, privkey, hostURL, deviceName, nil); err != nil {
		s.restoreAccount(resolvedAccountID, snap)
		return fail(err)
	}
	_, _, _, deviceID, _ := s.authIDs(resolvedAccountID)
	if deviceID != "" {
		// Verify the response root against the new device's key, then store
		// it (the load-time root is only a hint; this is the redeemed chain).
		deviceRaw := asMap(s.graph(resolvedAccountID)[deviceID])
		if deviceRaw == nil {
			s.restoreAccount(resolvedAccountID, snap)
			return fail(errors.New("recovery key verification failed"))
		}
		trustedRoot, err := decodeSignedTrustedRoot(res["signedTrustedRoot"], deviceRaw["pubkey"])
		if err != nil {
			s.restoreAccount(resolvedAccountID, snap)
			return fail(errors.New("recovery key verification failed"))
		}
		s.accountStates[resolvedAccountID]["trustedRoot"] = trustedRoot
		if err := s.verifyOrgKeyable(resolvedAccountID, deviceID); err != nil {
			s.restoreAccount(resolvedAccountID, snap)
			return fail(err)
		}
		devicePubkey, err := s.devicePubkey(resolvedAccountID, deviceID)
		if err != nil {
			s.restoreAccount(resolvedAccountID, snap)
			return fail(err)
		}
		if err := crypto.VerifyPubkeyWithPrivkey(devicePubkey, privkey); err != nil {
			s.restoreAccount(resolvedAccountID, snap)
			return fail(err)
		}
	}
	c["didRedeemRecoveryKey"] = true
	delete(c, "isRedeemingRecoveryKey")
	for _, key := range []string{"loadedRecoveryKey", "loadedRecoveryPrivkey", "loadedRecoveryKeyEmailToken",
		"loadedRecoveryKeyIdentityHash", "loadedRecoveryKeyHostUrl", "loadedRecoveryKeyOrgId"} {
		delete(c, key)
	}
	return nil, nil
}
