package server

// CREATE_CLI_USER (task 7.3c): generate the CLI user's keypair (cliKeyIdPart +
// encryptionKey are what the operator copies as the CLI key), sign its pubkey
// with the current user's privkey, wrap the env keys its accessParams allow,
// and POST CREATE_CLI_USER (core_process handlers/cli_users.ts).

import (
	"errors"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const actionCreateCliUser = "envkey/client/CREATE_CLI_USER"

func (s *stateStore) createCliUser(accountID, clientID string, payload map[string]any, client any, api apiPoster, now int64) (any, error) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return nil, errors.New("Action requires authentication")
	}
	info, err := s.actorKeyInfo(accountID)
	if err != nil {
		return nil, err
	}
	name := asString(payload["name"])
	orgRoleID := asString(payload["orgRoleId"])
	if name == "" || orgRoleID == "" {
		return nil, errors.New("invalid CREATE_CLI_USER payload")
	}

	// Status producers (keyed by the dispatch temp id; the Go core uses the
	// name as a stable stand-in).
	c := s.clientSlice(clientID)
	tempID := name
	generating := asMap(c["generatingCliUsers"])
	if generating == nil {
		generating = map[string]any{}
		c["generatingCliUsers"] = generating
	}
	generating[tempID] = payload
	c["generateCliUserErrors"] = map[string]any{}
	end := func() { delete(asMap(c["generatingCliUsers"]), tempID) }
	fail := func(err error) (any, error) {
		c["generateCliUserErrors"] = map[string]any{tempID: map[string]any{
			"error": clientError(err), "payload": payload,
		}}
		end()
		return nil, err
	}

	access := coreproc.AccessParams{
		OrgRoleID:        orgRoleID,
		HasAppUserGrants: true,
	}
	for _, raw := range asSlice(payload["appUserGrants"]) {
		grant := asMap(raw)
		if grant != nil {
			access.AppUserGrants = append(access.AppUserGrants, coreproc.AccessGrant{
				AppID: asString(grant["appId"]), AppRoleID: asString(grant["appRoleId"]),
			})
		}
	}

	cliKeyIDPart, err := crypto.GenerateSymmetricKey()
	if err != nil {
		return fail(err)
	}
	encryptionKey, err := crypto.GenerateSymmetricKey()
	if err != nil {
		return fail(err)
	}
	pubkey, privkey, err := crypto.GenerateKeypair()
	if err != nil {
		return fail(err)
	}
	encryptedPrivkey, err := crypto.EncryptRecoveryPrivkey(privkey, encryptionKey)
	if err != nil {
		return fail(err)
	}
	signedPubkey, err := crypto.SignPubkey(pubkey, info.privkey)
	if err != nil {
		return fail(err)
	}
	signedTrustedRoot, err := crypto.SignJsonTS(info.trustedRoot, privkey)
	if err != nil {
		return fail(err)
	}
	rawUnsigned, err := pubkeyToRaw(pubkey)
	if err != nil {
		return fail(err)
	}
	rawSigned, err := pubkeyToRaw(signedPubkey)
	if err != nil {
		return fail(err)
	}

	// TS wraps for the unsigned pubkey (same keys as the signed one).
	envParams, err := s.encryptedKeyParamsForDeviceOrInviteeWith(accountID, info.privkey, rawUnsigned, "", &access, client, api, true)
	if err != nil {
		return fail(err)
	}
	requestPayload := map[string]any{
		"pubkey":            rawSigned,
		"encryptedPrivkey":  map[string]any{"data": encryptedPrivkey.Data, "nonce": encryptedPrivkey.Nonce},
		"signedTrustedRoot": map[string]any{"data": signedTrustedRoot.Data},
		"cliKeyIdPart":      cliKeyIDPart,
		"name":              name,
		"orgRoleId":         orgRoleID,
	}
	if grants, ok := payload["appUserGrants"]; ok && grants != nil {
		requestPayload["appUserGrants"] = grants
	}
	if importID, ok := payload["importId"]; ok && importID != nil {
		requestPayload["importId"] = importID
	}
	for key, value := range envParams {
		requestPayload[key] = value
	}

	graphUpdatedAt := s.graphUpdatedAt(accountID)
	res, err := api.postAPIAction(s, accountID, "envkey/api/CREATE_CLI_USER",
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

	parts := []string{cliKeyIDPart, encryptionKey}
	auth := s.lookupAuth(accountID)
	if asString(info.hostURL) != "" && asString(auth["hostType"]) == "self-hosted" {
		parts = append(parts, asString(auth["hostUrl"]))
	}
	result := map[string]any{
		"user":          map[string]any{"name": name, "orgRoleId": orgRoleID},
		"appUserGrants": payload["appUserGrants"],
		"cliKey":        strings.Join(parts, "-"),
	}
	c["generatedCliUsers"] = append(asSlice(c["generatedCliUsers"]), result)
	end()
	return result, nil
}
