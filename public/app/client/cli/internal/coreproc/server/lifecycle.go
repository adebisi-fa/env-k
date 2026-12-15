package server

// Invite / device-grant lifecycle (task 7.3c): LOAD_INVITE, ACCEPT_INVITE,
// LOAD_DEVICE_GRANT, ACCEPT_DEVICE_GRANT. The loaders fetch the keyable with a
// custom auth object (identityHash + emailToken), verify the integrity hash
// against the response graph, decrypt the keyable privkey, verify its pubkey
// and signed trusted root, and decrypt the envs. The accepts generate the new
// device keypair, sign its pubkey with the keyable privkey, wrap the readable
// env keys to the device (self-sealed envelope), and POST with the accept-auth
// signature.

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

type lifecyclePoster interface {
	postActionWithAuthAtHost(store *stateStore, hostURL, actionType string, payload any, client any, auth map[string]any, loggableTypes []string, graphUpdatedAt any) (map[string]any, error)
}

type keyableFlow struct {
	loadAction, acceptAction string
	apiLoad, apiAccept       string
	loadAuthType             string
	acceptAuthType           string
	keyField                 string // response field: "invite" | "deviceGrant"
	byUserField              string
	byDeviceField            string
	targetField              string
	hashByField              string // "invitedBy" | "deviceGrantedBy"
	hashTargetField          string // "invitee" | "grantee"
	prefix                   string // "loadedInvite" | "loadedDeviceGrant"
	loadErrorKey             string
	acceptErrorKey           string
	isLoadingKey             string
	isAcceptingKey           string
	didAcceptKey             string
}

const (
	actionLoadInvite        = "envkey/client/LOAD_INVITE"
	actionAcceptInvite      = "envkey/client/ACCEPT_INVITE"
	actionLoadDeviceGrant   = "envkey/client/LOAD_DEVICE_GRANT"
	actionAcceptDeviceGrant = "envkey/client/ACCEPT_DEVICE_GRANT"
)

var inviteFlow = keyableFlow{
	loadAction: actionLoadInvite, acceptAction: actionAcceptInvite,
	apiLoad: "envkey/api/LOAD_INVITE", apiAccept: "envkey/api/ACCEPT_INVITE",
	loadAuthType: "loadInviteAuthParams", acceptAuthType: "acceptInviteAuthParams",
	keyField: "invite", byUserField: "invitedByUserId", byDeviceField: "invitedByDeviceId",
	targetField: "inviteeId", hashByField: "invitedBy", hashTargetField: "invitee",
	prefix: "loadedInvite", loadErrorKey: "loadInviteError", acceptErrorKey: "acceptInviteError",
	isLoadingKey: "isLoadingInvite", isAcceptingKey: "isAcceptingInvite", didAcceptKey: "didAcceptInvite",
}

var deviceGrantFlow = keyableFlow{
	loadAction: actionLoadDeviceGrant, acceptAction: actionAcceptDeviceGrant,
	apiLoad: "envkey/api/LOAD_DEVICE_GRANT", apiAccept: "envkey/api/ACCEPT_DEVICE_GRANT",
	loadAuthType: "loadDeviceGrantAuthParams", acceptAuthType: "acceptDeviceGrantAuthParams",
	keyField: "deviceGrant", byUserField: "grantedByUserId", byDeviceField: "grantedByDeviceId",
	targetField: "granteeId", hashByField: "deviceGrantedBy", hashTargetField: "grantee",
	prefix: "loadedDeviceGrant", loadErrorKey: "loadDeviceGrantError", acceptErrorKey: "acceptDeviceGrantError",
	isLoadingKey: "isLoadingDeviceGrant", isAcceptingKey: "isAcceptingDeviceGrant", didAcceptKey: "didAcceptDeviceGrant",
}

func privkeyToRaw(privkey *crypto.Privkey) map[string]any {
	raw, err := json.Marshal(privkey)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func rawToPrivkey(raw any) (*crypto.Privkey, error) {
	bytes, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var privkey crypto.Privkey
	if err := json.Unmarshal(bytes, &privkey); err != nil {
		return nil, err
	}
	if privkey.Keys.SigningKey == "" {
		return nil, errors.New("privkey has no signingKey")
	}
	return &privkey, nil
}

// accountSnapshot captures the account/auth slices so a failed accept or
// redeem can roll back the half-applied new-account state (TS failure
// producers clear it; the Go core applies only after verification where
// possible, and restores this snapshot for the verify-after-apply steps).
type accountSnapshot struct {
	stateExists bool
	state       map[string]any
	authExists  bool
	auth        map[string]any
	defaultID   any
}

func (s *stateStore) snapshotAccount(accountID string) accountSnapshot {
	snap := accountSnapshot{defaultID: s.proc["defaultAccountId"]}
	if acct, ok := s.accountStates[accountID]; ok {
		snap.stateExists = true
		if copy, err := deepCopyJSON(acct); err == nil {
			snap.state, _ = copy.(map[string]any)
		}
	}
	if accounts, _ := s.proc["orgUserAccounts"].(map[string]any); accounts != nil {
		if auth, ok := accounts[accountID]; ok {
			snap.authExists = true
			if copy, err := deepCopyJSON(auth); err == nil {
				snap.auth, _ = copy.(map[string]any)
			}
		}
	}
	return snap
}

func (s *stateStore) restoreAccount(accountID string, snap accountSnapshot) {
	if snap.stateExists {
		s.accountStates[accountID] = snap.state
	} else {
		delete(s.accountStates, accountID)
	}
	accounts, _ := s.proc["orgUserAccounts"].(map[string]any)
	if snap.authExists {
		if accounts == nil {
			accounts = map[string]any{}
			s.proc["orgUserAccounts"] = accounts
		}
		accounts[accountID] = snap.auth
	} else if accounts != nil {
		delete(accounts, accountID)
	}
	if snap.defaultID == nil {
		delete(s.proc, "defaultAccountId")
	} else {
		s.proc["defaultAccountId"] = snap.defaultID
	}
}

// decodeEmailTokenHost mirrors base58-decode(emailToken.split("_")[2]).
func decodeEmailTokenHost(emailToken string) (string, error) {
	parts := strings.Split(emailToken, "_")
	if len(parts) < 3 {
		return "", errors.New("invalid email token")
	}
	decoded, err := crypto.DecodeBase58(parts[2])
	if err != nil {
		return "", err
	}
	host := string(decoded)
	if host == "" {
		return "", errors.New("invalid email token host")
	}
	return host, nil
}

// loadKeyable mirrors the LOAD_INVITE / LOAD_DEVICE_GRANT handlers.
func (s *stateStore) loadKeyable(flow keyableFlow, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	lp, ok := api.(lifecyclePoster)
	if !ok {
		return nil, errors.New("custom-auth poster unavailable")
	}
	c := s.clientSlice(clientID)
	c[flow.isLoadingKey] = true
	for _, suffix := range []string{"IdentityHash", "Privkey", "EmailToken", "OrgId", "HostUrl"} {
		delete(c, flow.prefix+suffix)
	}
	delete(c, flow.prefix)
	delete(c, flow.loadErrorKey)
	end := func() { delete(c, flow.isLoadingKey) }
	fail := func(err error) (any, error) {
		c[flow.loadErrorKey] = failurePayload(err)
		delete(c, flow.prefix)
		for _, suffix := range []string{"IdentityHash", "Privkey", "EmailToken", "OrgId", "HostUrl"} {
			delete(c, flow.prefix+suffix)
		}
		end()
		return nil, err
	}

	encryptionToken := asString(payload["encryptionToken"])
	emailToken := asString(payload["emailToken"])
	separator := strings.Index(encryptionToken, "_")
	if separator < 0 || emailToken == "" {
		return fail(errors.New("invalid invite/grant token"))
	}
	identityHash := encryptionToken[:separator]
	encryptionKey := encryptionToken[separator+1:]

	hostURL, err := decodeEmailTokenHost(emailToken)
	if err != nil {
		return fail(err)
	}
	baseURL := "https://" + hostURL

	res, err := lp.postActionWithAuthAtHost(s, baseURL, flow.apiLoad, map[string]any{}, client,
		map[string]any{"type": flow.loadAuthType, "identityHash": identityHash, "emailToken": emailToken},
		[]string{"fetchMetaAction", "authAction"}, nil)
	if err != nil {
		return fail(err)
	}
	if asString(res["type"]) == "requiresExternalAuthError" {
		// The UI switches to the SAML flow off this structured payload, so the
		// failure keeps the API result instead of a clientError.
		c[flow.loadErrorKey] = res
		delete(c, flow.prefix)
		for _, suffix := range []string{"IdentityHash", "Privkey", "EmailToken", "OrgId", "HostUrl"} {
			delete(c, flow.prefix+suffix)
		}
		end()
		return nil, &payloadError{payload: res}
	}

	keyable := asMap(res[flow.keyField])
	graph := asMap(res["graph"])
	if keyable == nil || graph == nil {
		return fail(errors.New("invalid load response"))
	}
	accountID := asString(keyable[flow.targetField])
	if accountID == "" {
		return fail(errors.New("invalid load response: missing target user"))
	}
	c[flow.prefix] = keyable
	if orgID := asString(res["orgId"]); orgID != "" {
		c[flow.prefix+"OrgId"] = orgID
	}

	// Identity hash integrity check against the response graph.
	byUserID := asString(keyable[flow.byUserField])
	byDeviceID := asString(keyable[flow.byDeviceField])
	byUser := asMap(graph[byUserID])
	target := asMap(graph[accountID])
	if byUser == nil || target == nil {
		return fail(errors.New("invite integrity check failed: missing users"))
	}
	byType := "orgUser"
	var byPubkey any
	if asString(byUser["type"]) == "cliUser" {
		byType = "cliUser"
		byPubkey = byUser["pubkey"]
	} else {
		byDevice := asMap(graph[byDeviceID])
		if byDevice == nil {
			return fail(errors.New("invite integrity check failed: missing device"))
		}
		byPubkey = byDevice["pubkey"]
	}
	var byEmail *string
	if byType == "orgUser" {
		if email, ok := byUser["email"].(string); ok {
			byEmail = &email
		}
	}
	serverHash, err := keyableIdentityHash(flow.hashByField, flow.hashTargetField, byType, byUserID, byPubkey, byEmail,
		asString(target["email"]), hostURL, encryptionKey)
	if err != nil {
		return fail(err)
	}
	if identityHash != serverHash {
		return fail(errors.New("invite integrity check failed"))
	}

	// Decrypt + verify the keyable.
	encryptedPrivkey := asMap(keyable["encryptedPrivkey"])
	var encData crypto.EncryptedData
	encData.Data = asString(encryptedPrivkey["data"])
	encData.Nonce = asString(encryptedPrivkey["nonce"])
	privkey, err := crypto.DecryptRecoveryPrivkey(&encData, encryptionKey)
	if err != nil {
		return fail(errors.New("invite keypair decryption failed"))
	}
	pubkey, err := decodePubkey(keyable["pubkey"])
	if err != nil {
		return fail(err)
	}
	if err := crypto.VerifyPubkeyWithPrivkey(pubkey, privkey); err != nil {
		return fail(errors.New("invite verification failed"))
	}
	trustedRoot, err := decodeSignedTrustedRoot(res["signedTrustedRoot"], keyable["pubkey"])
	if err != nil {
		return fail(errors.New("invite verification failed"))
	}
	// LOAD_INVITE / LOAD_DEVICE_GRANT only decrypts env keys; blobs are
	// fetched separately after the device exists (TS passes keysOnly=true).
	// Install the response graph/root so decryptEnvs can verify keyables,
	// rolling back if verification/decryption fails.
	snap := s.snapshotAccount(accountID)
	acct := s.ensureAccount(accountID)
	acct["graph"] = res["graph"]
	acct["graphUpdatedAt"] = res["graphUpdatedAt"]
	acct["signedTrustedRoot"] = res["signedTrustedRoot"]
	acct["trustedRoot"] = trustedRoot
	envs, changesets, err := s.decryptEnvsResponse(accountID, res, privkey, true)
	if err != nil {
		s.restoreAccount(accountID, snap)
		return fail(err)
	}
	acct["envs"] = envs
	acct["changesets"] = changesets
	if err := s.afterGraphUpdate(accountID, false, client, api); err != nil {
		return fail(err)
	}

	c[flow.prefix+"IdentityHash"] = identityHash
	c[flow.prefix+"Privkey"] = privkeyToRaw(privkey)
	c[flow.prefix+"EmailToken"] = emailToken
	c[flow.prefix+"HostUrl"] = hostURL
	end()
	return map[string]any{
		"envs": envs, "changesets": changesets,
		flow.prefix + "IdentityHash": identityHash,
		flow.prefix + "Privkey":      privkeyToRaw(privkey),
		flow.prefix + "EmailToken":   emailToken,
		flow.prefix + "HostUrl":      hostURL,
		"timestamp":                  res["timestamp"],
	}, nil
}

// acceptKeyable mirrors ACCEPT_INVITE / ACCEPT_DEVICE_GRANT.
func (s *stateStore) acceptKeyable(flow keyableFlow, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	lp, ok := api.(lifecyclePoster)
	if !ok {
		return nil, errors.New("custom-auth poster unavailable")
	}
	c := s.clientSlice(clientID)
	keyable := asMap(c[flow.prefix])
	identityHash := asString(c[flow.prefix+"IdentityHash"])
	emailToken := asString(c[flow.prefix+"EmailToken"])
	hostURL := asString(c[flow.prefix+"HostUrl"])
	privkeyRaw := c[flow.prefix+"Privkey"]
	fail := func(err error) (any, error) {
		c[flow.acceptErrorKey] = clientError(err)
		delete(c, flow.isAcceptingKey)
		return nil, err
	}
	if keyable == nil || identityHash == "" || emailToken == "" || hostURL == "" || privkeyRaw == nil ||
		c[flow.loadErrorKey] != nil {
		return fail(errors.New("invite not loaded"))
	}
	accountID := asString(keyable[flow.targetField])
	if accountID == "" {
		return fail(errors.New("invite not loaded"))
	}
	loadedPrivkey, err := rawToPrivkey(privkeyRaw)
	if err != nil {
		return fail(err)
	}

	c[flow.isAcceptingKey] = true
	acct := s.ensureAccount(accountID)
	trustedRoot := asMap(acct["trustedRoot"])
	if len(trustedRoot) == 0 {
		return fail(errors.New("Requires trustedRoot"))
	}

	deviceName := asString(payload["deviceName"])
	devicePubkey, devicePrivkey, err := crypto.GenerateKeypair()
	if err != nil {
		return fail(err)
	}
	signedPubkey, err := crypto.SignPubkey(devicePubkey, loadedPrivkey)
	if err != nil {
		return fail(err)
	}
	signedPubkeyRaw, err := pubkeyToRaw(signedPubkey)
	if err != nil {
		return fail(err)
	}
	signedTrustedRoot, err := crypto.SignJsonTS(trustedRoot, devicePrivkey)
	if err != nil {
		return fail(err)
	}
	signature, err := crypto.SignJsonDetachedTS([]string{identityHash, emailToken}, loadedPrivkey)
	if err != nil {
		return fail(err)
	}

	envParams, err := s.encryptedKeyParamsForDeviceOrInviteeWith(accountID, devicePrivkey, signedPubkeyRaw, accountID, nil, client, api, false)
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
	res, err := lp.postActionWithAuthAtHost(s, "https://"+hostURL, flow.apiAccept, requestPayload, client,
		map[string]any{
			"type": flow.acceptAuthType, "identityHash": identityHash,
			"emailToken": emailToken, "signature": signature,
		},
		[]string{"orgAction", "authAction"}, acct["graphUpdatedAt"])
	if err != nil {
		return fail(err)
	}
	snap := s.snapshotAccount(accountID)
	if err := s.applyNewAccount(accountID, res, devicePrivkey, hostURL, deviceName, nil); err != nil {
		s.restoreAccount(accountID, snap)
		return fail(err)
	}
	_, _, _, deviceID, _ := s.authIDs(accountID)
	if deviceID != "" {
		// Verify the response root against the new device's key, then store
		// it (the load-time root is only a hint; this is the accepted chain).
		deviceRaw := asMap(s.graph(accountID)[deviceID])
		if deviceRaw == nil {
			s.restoreAccount(accountID, snap)
			return fail(errors.New("invite verification failed"))
		}
		trustedRoot, err := decodeSignedTrustedRoot(res["signedTrustedRoot"], deviceRaw["pubkey"])
		if err != nil {
			s.restoreAccount(accountID, snap)
			return fail(errors.New("invite verification failed"))
		}
		s.accountStates[accountID]["trustedRoot"] = trustedRoot
		if err := s.verifyOrgKeyable(accountID, deviceID); err != nil {
			s.restoreAccount(accountID, snap)
			return fail(err)
		}
		devicePubkey, err := s.devicePubkey(accountID, deviceID)
		if err != nil {
			s.restoreAccount(accountID, snap)
			return fail(err)
		}
		if err := crypto.VerifyPubkeyWithPrivkey(devicePubkey, devicePrivkey); err != nil {
			s.restoreAccount(accountID, snap)
			return fail(err)
		}
	}

	c[flow.didAcceptKey] = true
	delete(c, flow.isAcceptingKey)
	delete(c, flow.prefix)
	delete(c, flow.prefix+"IdentityHash")
	delete(c, flow.prefix+"Privkey")
	delete(c, flow.prefix+"OrgId")
	delete(c, flow.prefix+"EmailToken")
	return nil, nil
}
