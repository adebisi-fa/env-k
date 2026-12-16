package server

// AUTHENTICATE_CLI_KEY parity (core_process handlers/cli_users.ts:155-279).

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const actionAuthenticateCliKey = "envkey/client/AUTHENTICATE_CLI_KEY"

func (s *stateStore) authenticateCLIKey(clientID string, payload map[string]any, client any, api apiPoster) (map[string]any, error) {
	cliKey := asString(payload["cliKey"])
	if cliKey == "" {
		return nil, errors.New("missing cliKey")
	}
	parts := strings.SplitN(cliKey, "-", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return nil, errors.New("invalid cliKey")
	}
	cliKeyID, encryptionKey := parts[0], parts[1]
	host := defaultAPIHost
	if len(parts) == 3 && parts[2] != "" {
		host = parts[2]
	}
	hostURL := host
	if !strings.HasPrefix(hostURL, "http://") && !strings.HasPrefix(hostURL, "https://") {
		hostURL = "https://" + hostURL
	}

	c := map[string]any{}
	if clientID != "" {
		c = s.clientSlice(clientID)
	}
	c["isAuthenticatingCliKey"] = true
	delete(c, "authenticateCliKeyError")
	end := func() { delete(c, "isAuthenticatingCliKey") }
	fail := func(err error) (map[string]any, error) {
		c["authenticateCliKeyError"] = clientError(err)
		end()
		return nil, err
	}

	res, err := postUnauthAt(api, s, hostURL, "envkey/api/AUTHENTICATE_CLI_KEY",
		map[string]any{"cliKeyIdPart": cliKeyID}, client, nil)
	if err != nil {
		return fail(err)
	}
	userID := asString(res["userId"])
	orgID := asString(res["orgId"])
	graph := asMap(res["graph"])
	cliUser := asMap(graph[userID])
	encryptedPrivkey := asMap(res["encryptedPrivkey"])
	if userID == "" || orgID == "" || cliUser == nil || encryptedPrivkey == nil {
		return fail(errors.New("invalid AUTHENTICATE_CLI_KEY response"))
	}

	var encrypted crypto.EncryptedData
	encrypted.Data = asString(encryptedPrivkey["data"])
	encrypted.Nonce = asString(encryptedPrivkey["nonce"])
	plain, err := crypto.DecryptSymmetric(&encrypted, []byte(encryptionKey))
	if err != nil {
		return fail(errors.New("CLI key decryption failed"))
	}
	var privkey crypto.Privkey
	if err := json.Unmarshal(plain, &privkey); err != nil {
		return fail(errors.New("CLI key private key invalid"))
	}
	pubkey, err := decodePubkey(cliUser["pubkey"])
	if err != nil {
		return fail(err)
	}
	if err := crypto.VerifyPubkeyWithPrivkey(pubkey, &privkey); err != nil {
		return fail(errors.New("CLI key verification failed"))
	}
	trustedRoot, err := decodeSignedTrustedRoot(res["signedTrustedRoot"], cliUser["pubkey"])
	if err != nil {
		return fail(errors.New("CLI key verification failed"))
	}

	acct := s.ensureAccount(userID)
	acct["graph"] = res["graph"]
	acct["graphUpdatedAt"] = res["graphUpdatedAt"]
	acct["signedTrustedRoot"] = res["signedTrustedRoot"]
	acct["trustedRoot"] = trustedRoot
	// TS stores the authenticated slice under the raw key
	// (handler.ts accountStates[action.meta.accountIdOrCliKey]); later
	// /state and action calls pass the raw key.
	cliAcct := s.ensureAccount(cliKey)
	cliAcct["graph"] = res["graph"]
	cliAcct["graphUpdatedAt"] = res["graphUpdatedAt"]
	cliAcct["signedTrustedRoot"] = res["signedTrustedRoot"]
	cliAcct["trustedRoot"] = trustedRoot

	result := map[string]any{
		"type":       "clientCliAuth",
		"userId":     userID,
		"orgId":      orgID,
		"privkey":    privkeyToRaw(&privkey),
		"hostUrl":    host,
		"lastAuthAt": res["timestamp"],
		"addedAt":    res["timestamp"],
	}
	if asString(res["hostType"]) == "cloud" {
		result["hostType"] = "cloud"
	} else {
		result["hostType"] = "self-hosted"
		result["deploymentTag"] = res["deploymentTag"]
	}
	cliAccounts := asMap(s.proc["cliKeyAccounts"])
	if cliAccounts == nil {
		cliAccounts = map[string]any{}
		s.proc["cliKeyAccounts"] = cliAccounts
	}
	cliAccounts[sha256Sum([]byte(cliKey))] = result

	end()
	return result, nil
}
