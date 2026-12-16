package server

// CREATE_SESSION (port-cli-to-go §7.3 quick win): handlers/sessions.ts:25-180.
// The account's local signing key signs [userId, orgId, deviceId, provider];
// the API returns a fresh token session (graph + signed trusted root), which
// is applied and then verified against the device pubkey. Sign-in happens on
// the account's own host (self-hosted servers included).

import (
	"errors"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const actionCreateSession = "envkey/client/CREATE_SESSION"

func (s *stateStore) createSession(clientID string, payload map[string]any, client any, api apiPoster) (map[string]any, error) {
	// handlers/sessions.ts resolves auth from payload.accountId (the request
	// context may have no account yet on a fresh UI sign-in).
	accountID := asString(payload["accountId"])
	c := s.clientSlice(clientID)
	c["isCreatingSession"] = true
	delete(c, "createSessionError")
	acct := s.ensureAccount(accountID)
	if acct != nil {
		delete(acct, "trustedRoot")
		acct["graph"] = map[string]any{}
		delete(acct, "graphUpdatedAt")
		acct["trustedSessionPubkeys"] = map[string]any{}
		delete(acct, "fetchSessionError")
	}

	end := func() {
		delete(c, "isCreatingSession")
		delete(c, "verifyingEmail")
		delete(c, "emailVerificationCode")
	}
	fail := func(err error) (map[string]any, error) {
		c["createSessionError"] = clientError(err)
		end()
		return nil, err
	}

	auth := s.auth(accountID)
	if auth == nil {
		return fail(errors.New("Invalid account"))
	}
	provider := asString(auth["provider"])
	emailToken := asString(payload["emailVerificationToken"])
	externalSession := asString(payload["externalAuthSessionId"])
	if provider == "email" && emailToken == "" {
		return fail(errors.New("emailVerificationToken required"))
	}
	if provider != "email" && externalSession == "" {
		return fail(errors.New("externalAuthSessionId required"))
	}

	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return fail(err)
	}
	userID, orgID, deviceID := asString(auth["userId"]), asString(auth["orgId"]), asString(auth["deviceId"])
	signature, err := crypto.SignJsonDetachedTS(
		[]string{userID, orgID, deviceID, provider}, privkey,
	)
	if err != nil {
		return fail(err)
	}
	reqPayload := map[string]any{
		"orgId": orgID, "userId": userID, "deviceId": deviceID,
		"signature": signature,
		"provider":  provider,
	}
	if provider == "email" {
		reqPayload["emailVerificationToken"] = emailToken
	} else {
		reqPayload["externalAuthSessionId"] = externalSession
	}

	res, err := postUnauthAt(api, s, s.hostURL(accountID), "envkey/api/CREATE_SESSION", reqPayload, client, []string{"authAction"})
	if err != nil {
		return fail(err)
	}

	// api CREATE_SESSION successStateProducer.
	for _, key := range []string{"token", "email", "firstName", "lastName", "uid", "provider", "userId", "deviceId"} {
		if value, ok := res[key]; ok && value != nil {
			auth[key] = value
		}
	}
	auth["lastAuthAt"] = res["timestamp"]
	if org := asMap(asMap(res["graph"])[orgID]); org != nil {
		auth["orgName"] = org["name"]
		if settings := asMap(org["settings"]); settings != nil {
			if orgCrypto := asMap(settings["crypto"]); orgCrypto != nil {
				for _, key := range []string{"requiresPassphrase", "requiresLockout", "lockoutMs"} {
					if value, ok := orgCrypto[key]; ok {
						auth[key] = value
					} else {
						delete(auth, key)
					}
				}
			}
		}
	}
	if asString(res["type"]) == "tokenSession" {
		acct["signedTrustedRoot"] = res["signedTrustedRoot"]
	}
	acct["graph"] = res["graph"]
	acct["graphUpdatedAt"] = res["graphUpdatedAt"]

	// verifyCurrentUser: the trusted-root chain must verify against the
	// device pubkey, and the keypair must match.
	if err := s.verifySignedTrustedRoot(accountID); err != nil {
		return fail(err)
	}
	if deviceID != "" {
		if err := s.verifyOrgKeyable(accountID, deviceID); err != nil {
			return fail(err)
		}
		devicePubkey, err := s.devicePubkey(accountID, deviceID)
		if err != nil {
			return fail(err)
		}
		if err := crypto.VerifyPubkeyWithPrivkey(devicePubkey, privkey); err != nil {
			return fail(err)
		}
	}

	if err := s.syncSessionEnvs(accountID, client, api); err != nil {
		return fail(err)
	}
	if err := s.initSessionEnvironments(accountID, client, api); err != nil {
		return fail(err)
	}
	if err := s.upgradeSessionCrypto(accountID, client, api); err != nil {
		return fail(err)
	}
	end()
	return map[string]any{"timestamp": res["timestamp"]}, nil
}

// devicePubkey reads the account's orgUserDevice pubkey from the graph.
func (s *stateStore) devicePubkey(accountID, deviceID string) (*crypto.Pubkey, error) {
	graph := s.graph(accountID)
	device := asMap(graph[deviceID])
	if device == nil {
		return nil, errors.New("currentOrgUserDevice not found in graph")
	}
	return decodePubkey(device["pubkey"])
}
