package server

// INVITE_USERS / APPROVE_DEVICES (task 7.3c): generate the invitee/grantee
// keypair, sign its pubkey with the current user's privkey, sign the trusted
// root with the new privkey, wrap the env keys its accessParams allow
// (encryptedKeyParamsForDeviceOrInvitee), and POST one BULK_GRAPH_ACTION of
// CREATE_INVITE / CREATE_DEVICE_GRANT actions.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const (
	actionInviteUsers    = "envkey/client/INVITE_USERS"
	actionApproveDevices = "envkey/client/APPROVE_DEVICES"
)

// jsonNoHTML marshals like JSON.stringify (no HTML escaping).
func jsonNoHTML(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func writeJSONField(b *strings.Builder, name string, value any, first *bool) error {
	raw, err := jsonNoHTML(value)
	if err != nil {
		return err
	}
	if !*first {
		b.WriteString(",")
	}
	*first = false
	b.WriteString(`"` + name + `":`)
	b.Write(raw)
	return nil
}

// orderedPubkeyJSON serializes a pubkey in the TS property order
// (keys.signingKey, keys.encryptionKey, signature) — the server re-serializes
// the stored pubkey with that order, so the identity hash bytes depend on it.
func orderedPubkeyJSON(raw any) ([]byte, error) {
	pubkey, err := decodePubkey(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wirePubkey{Keys: pubkey.Keys, Signature: pubkey.Signature})
}

// keyableIdentityHash builds the invite/device-grant identity hash with the TS
// key order: {"invitedBy|deviceGrantedBy":{type,id,pubkey,email?},
// "invitee|grantee":{email},"host","encryptionKey"} (email omitted when the
// auth has none).
func keyableIdentityHash(byField, emailField string, byType, byID string, byPubkey any, byEmail *string, granteeEmail, host, encryptionKey string) (string, error) {
	var b strings.Builder
	b.WriteString(`{"` + byField + `":{`)
	first := true
	if err := writeJSONField(&b, "type", byType, &first); err != nil {
		return "", err
	}
	if err := writeJSONField(&b, "id", byID, &first); err != nil {
		return "", err
	}
	pubkeyJSON, err := orderedPubkeyJSON(byPubkey)
	if err != nil {
		return "", err
	}
	if err := writeJSONField(&b, "pubkey", json.RawMessage(pubkeyJSON), &first); err != nil {
		return "", err
	}
	if byEmail != nil {
		if err := writeJSONField(&b, "email", *byEmail, &first); err != nil {
			return "", err
		}
	}
	b.WriteString(`},"` + emailField + `":{`)
	first = true
	if err := writeJSONField(&b, "email", granteeEmail, &first); err != nil {
		return "", err
	}
	b.WriteString(`},"host":`)
	raw, err := jsonNoHTML(host)
	if err != nil {
		return "", err
	}
	b.Write(raw)
	b.WriteString(`,"encryptionKey":`)
	raw, err = jsonNoHTML(encryptionKey)
	if err != nil {
		return "", err
	}
	b.Write(raw)
	b.WriteString(`}`)
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:]), nil
}

// accessParamsFor builds Model.AccessParams from an INVITE_USERS item.
func accessParamsFor(item map[string]any) coreproc.AccessParams {
	user := asMap(item["user"])
	access := coreproc.AccessParams{OrgRoleID: asString(user["orgRoleId"])}
	if grantsRaw, ok := item["appUserGrants"]; ok && grantsRaw != nil {
		access.HasAppUserGrants = true
		for _, raw := range asSlice(grantsRaw) {
			grant := asMap(raw)
			if grant != nil {
				access.AppUserGrants = append(access.AppUserGrants, coreproc.AccessGrant{
					AppID: asString(grant["appId"]), AppRoleID: asString(grant["appRoleId"]),
				})
			}
		}
	}
	for _, raw := range asSlice(item["userGroupIds"]) {
		access.UserGroupIDs = append(access.UserGroupIDs, asString(raw))
	}
	return access
}

// ensureAccessEnvsFetched mirrors fetchEnvsForUserOrAccessParams: fetch the
// env parents whose keys the new keyable can read, so the actor holds them
// before wrapping.
func (s *stateStore) ensureAccessEnvsFetched(accountID, userID string, access *coreproc.AccessParams, client any, api apiPoster) error {
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return err
	}
	orgRoleID := ""
	if userID != "" {
		orgRoleID = graph.UserOrgRoleID(userID)
	} else if access != nil {
		orgRoleID = access.OrgRoleID
	}
	orgPerms := graph.OrgPermissions(orgRoleID)
	neededEnvs := map[string]bool{}
	neededChangesets := map[string]bool{}
	for _, env := range graph.Environments() {
		if env.EnvUpdatedAt == 0 {
			continue
		}
		var perms map[string]bool
		if userID != "" {
			perms = graph.EnvPermissions(userID, env.ID)
		} else if access != nil {
			perms = graph.EnvPermissionsForAccess(*access, env.ID)
		}
		if perms["read"] || perms["read_meta"] || perms["read_inherits"] {
			neededEnvs[env.EnvParentID] = true
		}
		if perms["read_history"] {
			neededChangesets[env.EnvParentID] = true
		}
	}
	for _, parent := range append(graph.Apps(), graph.Blocks()...) {
		if len(parent.LocalsUpdatedAtByUser) == 0 {
			continue
		}
		var parentPerms map[string]bool
		if userID != "" {
			parentPerms = graph.EnvParentPermissions(parent.ID, userID)
		} else if access != nil {
			parentPerms = graph.EnvParentPermissionsForAccess(*access, parent.ID)
		}
		allBlockLocals := parent.Type == coreproc.TypeBlock && orgPerms["blocks_read_all"]
		if allBlockLocals || parentPerms["app_read_user_locals"] {
			neededEnvs[parent.ID] = true
		}
		if allBlockLocals || parentPerms["app_read_user_locals_history"] {
			neededChangesets[parent.ID] = true
		}
	}
	return s.ensureEnvParentsFetched(accountID, neededEnvs, neededChangesets, true, client, api)
}

// encryptedKeyParamsForDeviceOrInvitee mirrors the newDevice envelope from
// lib/envs/invites.ts: every readable config part, box-sealed for the new
// pubkey.
func (s *stateStore) encryptedKeyParamsForDeviceOrInvitee(accountID string, targetPubkey any, userID string, access *coreproc.AccessParams, client any, api apiPoster) (map[string]any, error) {
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return nil, err
	}
	return s.encryptedKeyParamsForDeviceOrInviteeWith(accountID, privkey, targetPubkey, userID, access, client, api, true)
}

// encryptedKeyParamsForDeviceOrInviteeWith wraps from an explicit sender
// privkey (accept flows seal from the new device and already loaded keys-only
// env material in LOAD_*).
func (s *stateStore) encryptedKeyParamsForDeviceOrInviteeWith(accountID string, privkey *crypto.Privkey, targetPubkey any, userID string, access *coreproc.AccessParams, client any, api apiPoster, ensureFetched bool) (map[string]any, error) {
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return nil, err
	}
	if ensureFetched {
		if err := s.ensureAccessEnvsFetched(accountID, userID, access, client, api); err != nil {
			return nil, err
		}
	}
	target, err := decodePubkey(targetPubkey)
	if err != nil {
		return nil, err
	}

	keys := map[string]any{}
	wrap := func(path []string, key string) error {
		if key == "" {
			return nil
		}
		encrypted, err := crypto.Encrypt([]byte(key), target, privkey)
		if err != nil {
			return err
		}
		coreproc.SetPath(keys, path, map[string]any{"data": encrypted.Data, "nonce": encrypted.Nonce})
		return nil
	}

	orgRoleID := ""
	if userID != "" {
		orgRoleID = graph.UserOrgRoleID(userID)
	}
	if access != nil {
		orgRoleID = access.OrgRoleID
	}
	orgPerms := graph.OrgPermissions(orgRoleID)

	for _, env := range graph.Environments() {
		var perms map[string]bool
		if userID != "" {
			perms = graph.EnvPermissions(userID, env.ID)
		} else if access != nil {
			perms = graph.EnvPermissionsForAccess(*access, env.ID)
		} else {
			return nil, errors.New("Either userId or accessParams is required")
		}
		base := []string{"newDevice", env.EnvParentID, "environments", env.ID}
		if perms["read"] {
			if err := wrap(append(base, "env"), s.configKey(accountID, configComposite(env.ID, "env", ""))); err != nil {
				return nil, err
			}
		}
		if perms["read_meta"] {
			if err := wrap(append(base, "meta"), s.configKey(accountID, configComposite(env.ID, "meta", ""))); err != nil {
				return nil, err
			}
		}
		if perms["read_inherits"] {
			if err := wrap(append(base, "inherits"), s.configKey(accountID, configComposite(env.ID, "inherits", ""))); err != nil {
				return nil, err
			}
		}
		if perms["read_history"] {
			if err := wrap(append(base, "changesets"), s.changesetKey(accountID, env.ID)); err != nil {
				return nil, err
			}
		}
		if perms["read"] {
			for composite := range asMap(s.accountState(accountID)["envs"]) {
				envID, part, inheritsID := parseConfigComposite(composite)
				if envID != env.ID || part != "env" || inheritsID == "" {
					continue
				}
				key := asString(asMap(asMap(s.accountState(accountID)["envs"])[composite])["key"])
				if err := wrap(append(base, "inheritanceOverrides", inheritsID), key); err != nil {
					return nil, err
				}
			}
		}
	}

	for _, envParent := range append(graph.Apps(), graph.Blocks()...) {
		var parentPerms map[string]bool
		if userID != "" {
			parentPerms = graph.EnvParentPermissions(envParent.ID, userID)
		} else if access != nil {
			parentPerms = graph.EnvParentPermissionsForAccess(*access, envParent.ID)
		}
		for localsUserID := range envParent.LocalsUpdatedAtByUser {
			readLocals := localsUserID == userID ||
				(envParent.Type == coreproc.TypeBlock && orgPerms["blocks_read_all"]) ||
				parentPerms["app_read_user_locals"]
			readHistory := localsUserID == userID ||
				(envParent.Type == coreproc.TypeBlock && orgPerms["blocks_read_all"]) ||
				parentPerms["app_read_user_locals_history"]
			localsID := envParent.ID + "|" + localsUserID
			base := []string{"newDevice", envParent.ID, "locals", localsUserID}
			if readLocals {
				if err := wrap(append(base, "env"), s.configKey(accountID, configComposite(localsID, "env", ""))); err != nil {
					return nil, err
				}
				if err := wrap(append(base, "meta"), s.configKey(accountID, configComposite(localsID, "meta", ""))); err != nil {
					return nil, err
				}
			}
			if readHistory {
				if err := wrap(append(base, "changesets"), s.changesetKey(accountID, localsID)); err != nil {
					return nil, err
				}
			}
		}
	}

	return map[string]any{"keys": keys, "blobs": map[string]any{}}, nil
}

// parseConfigComposite splits environmentId||part[||inheritsId].
func parseConfigComposite(composite string) (environmentID, part, inheritsID string) {
	parts := strings.Split(composite, "||")
	if len(parts) > 0 {
		environmentID = parts[0]
	}
	if len(parts) > 1 {
		part = parts[1]
	}
	if len(parts) > 2 {
		inheritsID = parts[2]
	}
	return
}

// actorKeyInfo is the current auth's identity material for signing.
type actorKeyInfo struct {
	privkey     *crypto.Privkey
	trustedRoot map[string]any
	pubkey      any
	pubkeyID    string
	userID      string
	authType    string
	email       *string
	hostURL     string
}

func (s *stateStore) actorKeyInfo(accountID string) (*actorKeyInfo, error) {
	auth := s.lookupAuth(accountID)
	if auth == nil {
		return nil, errors.New("Action requires authentication")
	}
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return nil, err
	}
	trustedRoot := asMap(s.accountStates[accountID]["trustedRoot"])
	if len(trustedRoot) == 0 {
		return nil, errors.New("Verified trustedRoot required.")
	}
	deviceID := asString(auth["deviceId"])
	authType := "orgUser"
	if deviceID == "" {
		deviceID = asString(auth["userId"])
		authType = "cliUser"
	}
	pubkey := asMap(s.graph(accountID)[deviceID])["pubkey"]
	pubkeyID, err := rawPubkeyHash(pubkey)
	if err != nil {
		return nil, err
	}
	info := &actorKeyInfo{
		privkey: privkey, trustedRoot: trustedRoot, pubkey: pubkey, pubkeyID: pubkeyID,
		userID: asString(auth["userId"]), authType: authType,
		hostURL: asString(auth["hostUrl"]),
	}
	if email, ok := auth["email"].(string); ok {
		info.email = &email
	}
	return info, nil
}

// newKeyableKeys generates + signs the invite/grant keypair the way
// generateKeys({encryptionKey}) + signPublicKey + signJson do.
func newKeyableKeys(info *actorKeyInfo, encryptionKey string) (signedPubkey map[string]any, encryptedPrivkey map[string]any, signedTrustedRoot map[string]any, hash string, err error) {
	pubkey, privkey, err := crypto.GenerateKeypair()
	if err != nil {
		return nil, nil, nil, "", err
	}
	encPriv, err := crypto.EncryptRecoveryPrivkey(privkey, encryptionKey)
	if err != nil {
		return nil, nil, nil, "", err
	}
	signed, err := crypto.SignPubkey(pubkey, info.privkey)
	if err != nil {
		return nil, nil, nil, "", err
	}
	signedRoot, err := crypto.SignJsonTS(info.trustedRoot, privkey)
	if err != nil {
		return nil, nil, nil, "", err
	}
	rawPubkey, err := pubkeyToRaw(signed)
	if err != nil {
		return nil, nil, nil, "", err
	}
	hash, err = pubkeyHash(signed)
	if err != nil {
		return nil, nil, nil, "", err
	}
	return rawPubkey,
		map[string]any{"data": encPriv.Data, "nonce": encPriv.Nonce},
		map[string]any{"data": signedRoot.Data}, hash, nil
}

// bulkInvites mirrors the INVITE_USERS bulk dispatcher.
func (s *stateStore) bulkInvites(accountID, clientID string, items []any, client any, api apiPoster) (any, error) {
	info, err := s.actorKeyInfo(accountID)
	if err != nil {
		return nil, err
	}
	var apiActions []any
	var generated []any
	for _, raw := range items {
		item := asMap(raw)
		if item == nil {
			return nil, errors.New("invalid INVITE_USERS payload")
		}
		access := accessParamsFor(item)
		encryptionKey, err := crypto.GenerateSymmetricKey()
		if err != nil {
			return nil, err
		}
		signedPubkey, encryptedPrivkey, signedTrustedRoot, _, err := newKeyableKeys(info, encryptionKey)
		if err != nil {
			return nil, err
		}
		user := asMap(item["user"])
		inviteEmail := asString(user["email"])
		identityHash, err := keyableIdentityHash(
			"invitedBy", "invitee", info.authType, info.userID, info.pubkey, info.email,
			inviteEmail, info.hostURL, encryptionKey)
		if err != nil {
			return nil, err
		}
		envParams, err := s.encryptedKeyParamsForDeviceOrInvitee(accountID, signedPubkey, "", &access, client, api)
		if err != nil {
			return nil, err
		}
		payload := map[string]any{
			"identityHash":      identityHash,
			"pubkey":            signedPubkey,
			"encryptedPrivkey":  encryptedPrivkey,
			"signedTrustedRoot": signedTrustedRoot,
			"user":              item["user"],
		}
		if grants, ok := item["appUserGrants"]; ok && grants != nil {
			payload["appUserGrants"] = grants
		}
		if groups, ok := item["userGroupIds"]; ok && groups != nil {
			payload["userGroupIds"] = groups
		}
		for _, key := range []string{"scim", "v1Token"} {
			if value, ok := item[key]; ok && value != nil {
				payload[key] = value
			}
		}
		for key, value := range envParams {
			payload[key] = value
		}
		apiActions = append(apiActions, map[string]any{
			"type": "envkey/api/CREATE_INVITE", "payload": payload,
			"meta": map[string]any{"loggableType": "orgAction", "graphUpdatedAt": s.graphUpdatedAt(accountID)},
		})
		generated = append(generated, map[string]any{
			"identityHash": identityHash, "encryptionKey": encryptionKey,
			"user": item["user"], "appUserGrants": item["appUserGrants"],
		})
	}

	if _, err := s.postBulkGraph(accountID, client, api, apiActions); err != nil {
		return nil, err
	}
	c := s.clientSlice(clientID)
	c["generatedInvites"] = append(asSlice(c["generatedInvites"]), generated...)
	c["pendingInvites"] = []any{}
	return generated, nil
}

// bulkApproveDevices mirrors APPROVE_DEVICES.
func (s *stateStore) bulkApproveDevices(accountID, clientID string, items []any, client any, api apiPoster, now int64) (any, error) {
	info, err := s.actorKeyInfo(accountID)
	if err != nil {
		return nil, err
	}
	graph := s.graph(accountID)
	var apiActions []any
	var generated []any
	for _, raw := range items {
		item := asMap(raw)
		if item == nil || asString(item["granteeId"]) == "" {
			return nil, errors.New("invalid APPROVE_DEVICES payload")
		}
		granteeID := asString(item["granteeId"])
		grantee := asMap(graph[granteeID])
		if grantee == nil {
			return nil, errors.New("grantee not found")
		}
		encryptionKey, err := crypto.GenerateSymmetricKey()
		if err != nil {
			return nil, err
		}
		signedPubkey, encryptedPrivkey, signedTrustedRoot, _, err := newKeyableKeys(info, encryptionKey)
		if err != nil {
			return nil, err
		}
		identityHash, err := keyableIdentityHash(
			"deviceGrantedBy", "grantee", info.authType, info.userID, info.pubkey, info.email,
			asString(grantee["email"]), info.hostURL, encryptionKey)
		if err != nil {
			return nil, err
		}
		envParams, err := s.encryptedKeyParamsForDeviceOrInvitee(accountID, signedPubkey, granteeID, nil, client, api)
		if err != nil {
			return nil, err
		}
		payload := map[string]any{
			"identityHash":      identityHash,
			"pubkey":            signedPubkey,
			"encryptedPrivkey":  encryptedPrivkey,
			"signedTrustedRoot": signedTrustedRoot,
			"granteeId":         granteeID,
		}
		for key, value := range envParams {
			payload[key] = value
		}
		apiActions = append(apiActions, map[string]any{
			"type": "envkey/api/CREATE_DEVICE_GRANT", "payload": payload,
			"meta": map[string]any{"loggableType": "orgAction", "graphUpdatedAt": s.graphUpdatedAt(accountID)},
		})
		generated = append(generated, map[string]any{
			"identityHash": identityHash, "encryptionKey": encryptionKey,
			"granteeId": granteeID, "createdAt": now,
		})
	}

	if _, err := s.postBulkGraph(accountID, client, api, apiActions); err != nil {
		return nil, err
	}
	c := s.clientSlice(clientID)
	c["generatedDeviceGrants"] = append(asSlice(c["generatedDeviceGrants"]), generated...)
	return generated, nil
}

// postBulkGraph posts one BULK_GRAPH_ACTION and applies the response graph.
func (s *stateStore) postBulkGraph(accountID string, client any, api apiPoster, apiActions []any) (map[string]any, error) {
	if len(apiActions) == 0 {
		return nil, errors.New("bulk action produced no sub-actions")
	}
	graphUpdatedAt := s.graphUpdatedAt(accountID)
	res, err := api.postAPIAction(s, accountID, "envkey/api/BULK_GRAPH_ACTION", apiActions,
		client, []string{""}, graphUpdatedAt, nil)
	if err != nil {
		return nil, err
	}
	acct := s.accountStates[accountID]
	if graph, ok := res["graph"].(map[string]any); ok {
		acct["graph"] = graph
		acct["graphUpdatedAt"] = res["graphUpdatedAt"]
		s.clearOrphanedEnvUpdates(accountID)
	} else if diffsRaw, ok := res["diffs"]; ok {
		patched, err := applyGraphPatch(acct["graph"], diffsRaw)
		if err != nil {
			return nil, err
		}
		acct["graph"] = patched
		acct["graphUpdatedAt"] = res["graphUpdatedAt"]
		s.clearOrphanedEnvUpdates(accountID)
	}
	return res, nil
}
