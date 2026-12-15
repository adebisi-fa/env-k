package server

// REGISTER (port-cli-to-go §7.3 quick win): handlers/registrations.ts creates
// a fresh signing+encryption keypair locally, signs its own trusted root, and
// POSTs the registration unauthenticated. The response is the new account's
// session result, applied by newAccountStateProducer. The self-hosted
// deployment variant stays unsupported (it kicks off DEPLOY_SELF_HOSTED, which
// the Go core does not run).

import (
	"encoding/json"
	"errors"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const actionRegister = "envkey/client/REGISTER"

func (s *stateStore) register(clientID string, payload map[string]any, client any, api apiPoster) (map[string]any, error) {
	c := s.clientSlice(clientID)
	c["isRegistering"] = true
	delete(c, "registrationError")
	delete(c, "deploySelfHostedError")

	fail := func(err error) (map[string]any, error) {
		errPayload := clientError(err)
		c["registrationError"] = errPayload
		delete(c, "deploySelfHostedError")
		delete(c, "isRegistering")
		return nil, err
	}

	hostType := asString(payload["hostType"])
	devOnly := truthy(payload["devOnlyLocalSelfHosted"])
	if hostType == "self-hosted" && !devOnly {
		return fail(errors.New("Self-hosted deployment registration is not supported by the Go core"))
	}

	// generateKeys(): one signing+encryption keypair becomes the account's
	// identity; its pubkey is the root of the trusted chain.
	pubkey, privkey, err := crypto.GenerateKeypair()
	if err != nil {
		return fail(err)
	}
	pubkeyJSON, err := json.Marshal(wirePubkey{Keys: pubkey.Keys, Signature: pubkey.Signature})
	if err != nil {
		return fail(err)
	}
	var rawPubkey map[string]any
	if err := json.Unmarshal(pubkeyJSON, &rawPubkey); err != nil {
		return fail(err)
	}
	pubkeyID, err := pubkeyHash(pubkey)
	if err != nil {
		return fail(err)
	}
	trustedRoot := map[string]any{pubkeyID: []any{"root", rawPubkey}}
	signedRoot, err := crypto.SignJson(trustedRoot, privkey)
	if err != nil {
		return fail(err)
	}

	device := map[string]any{
		"name":   asString(asMap(payload["device"])["name"]),
		"pubkey": rawPubkey,
		"signedTrustedRoot": map[string]any{
			"data": signedRoot.Data,
		},
	}
	reqPayload := map[string]any{
		"device": device,
		"org":    payload["org"],
		"user":   payload["user"],
	}
	if test, ok := payload["test"]; ok {
		reqPayload["test"] = test
	}

	switch {
	case hostType == "community":
		reqPayload["hostType"] = "community"
		reqPayload["provider"] = "email"
		reqPayload["emailVerificationToken"] = payload["emailVerificationToken"]
		reqPayload["communityAuth"] = payload["communityAuth"]
	case devOnly:
		reqPayload["hostType"] = "self-hosted"
		reqPayload["provider"] = "email"
		reqPayload["domain"] = payload["domain"]
		reqPayload["selfHostedFailoverRegion"] = payload["failoverRegion"]
	case asString(payload["provider"]) == "email" || payload["provider"] == nil:
		reqPayload["hostType"] = hostType
		reqPayload["provider"] = "email"
		reqPayload["emailVerificationToken"] = payload["emailVerificationToken"]
		if v1, ok := payload["v1Upgrade"]; ok {
			reqPayload["v1Upgrade"] = v1
		}
	default:
		reqPayload["hostType"] = hostType
		reqPayload["provider"] = payload["provider"]
		reqPayload["externalAuthSessionId"] = payload["externalAuthSessionId"]
	}

	res, err := api.postUnauthAction(s, "envkey/api/REGISTER", reqPayload, client, []string{"authAction", "orgAction"})
	if err != nil {
		return fail(err)
	}

	userID := asString(res["userId"])
	if userID == "" {
		return fail(errors.New("register response missing userId"))
	}
	if err := s.applyNewAccount(userID, res, privkey, defaultAPIHost, asString(device["name"]), trustedRoot); err != nil {
		return fail(err)
	}

	delete(c, "verifyingEmail")
	delete(c, "emailVerificationCode")
	delete(c, "isRegistering")
	return res, nil
}

// applyNewAccount is newAccountStateProducer: the auth record plus the new
// account's graph/trusted state. trustedRoot may be nil when the account already
// has a trustedRoot verified from LOAD_* (accept/redeem flows retain it).
func (s *stateStore) applyNewAccount(userID string, res map[string]any, privkey *crypto.Privkey, hostURL, deviceName string, trustedRoot map[string]any) error {
	graph := asMap(res["graph"])
	org := asMap(graph[asString(res["orgId"])])
	orgCrypto := asMap(asMap(org["settings"])["crypto"])

	auth := map[string]any{
		"type":       "clientUserAuth",
		"privkey":    privkey,
		"deviceName": deviceName,
		"hostUrl":    hostURL,
		"orgName":    asString(org["name"]),
	}
	for _, k := range []string{"token", "userId", "orgId", "deviceId", "email", "firstName", "lastName", "provider", "uid"} {
		if v, ok := res[k]; ok && v != nil {
			auth[k] = v
		}
	}
	auth["addedAt"] = res["timestamp"]
	auth["lastAuthAt"] = res["timestamp"]
	for _, k := range []string{"requiresPassphrase", "requiresLockout", "lockoutMs"} {
		if v, ok := orgCrypto[k]; ok {
			auth[k] = v
		}
	}
	if asString(res["hostType"]) == "self-hosted" {
		auth["hostType"] = "self-hosted"
		if tag, ok := res["deploymentTag"]; ok {
			auth["deploymentTag"] = tag
		}
	} else {
		auth["hostType"] = "cloud"
	}

	accounts, _ := s.proc["orgUserAccounts"].(map[string]any)
	if accounts == nil {
		accounts = map[string]any{}
		s.proc["orgUserAccounts"] = accounts
	}
	if len(accounts) == 0 {
		s.proc["defaultAccountId"] = userID
	}
	accounts[userID] = auth

	acct := s.ensureAccount(userID)
	acct["graph"] = res["graph"]
	acct["graphUpdatedAt"] = res["graphUpdatedAt"]
	acct["trustedSessionPubkeys"] = map[string]any{}
	if trustedRoot != nil {
		acct["trustedRoot"] = trustedRoot
	}
	return nil
}
