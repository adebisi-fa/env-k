package server

// START_V1_UPGRADE (handlers/org_import_export.ts:1977-2235): resume or start
// a v1 upgrade. Registers a cloud org from the loaded v1 data when no account
// is supplied, decrypts the archive, then dispatches IMPORT_ORG in the
// background and returns the account id immediately.

import (
	"errors"
)

const actionStartV1Upgrade = "envkey/client/START_V1_UPGRADE"

// defaultUpgradeOrgSettings mirrors getDefaultOrgSettings (lib/client/defaults).
func defaultUpgradeOrgSettings() map[string]any {
	return map[string]any{
		"auth": map[string]any{
			"inviteExpirationMs":      int64(86400000),
			"deviceGrantExpirationMs": int64(86400000),
			"tokenExpirationMs":       int64(2419200000),
		},
		"crypto": map[string]any{"requiresPassphrase": false, "requiresLockout": false},
		"envs":   map[string]any{"autoCommitLocals": false, "autoCaps": true},
	}
}

func (s *stateStore) startV1Upgrade(accountID, clientID string, payload map[string]any, client any, api apiPoster, onUpdate func()) (any, error) {
	c := s.clientSlice(clientID)
	delete(c, "isRegistering")
	s.proc["v1IsUpgrading"] = true
	delete(s.proc, "v1UpgradeError")
	delete(s.proc, "importOrgError")
	delete(s.proc, "importOrgStatus")
	if asString(payload["accountId"]) == "" {
		c["isRegistering"] = true
	}
	s.proc["v1UpgradeStatus"] = "upgrading"
	s.proc["v1ActiveUpgrade"] = payload
	end := func() { delete(c, "isRegistering") }
	fail := func(err error) (any, error) {
		s.proc["v1UpgradeError"] = failurePayload(err)
		s.proc["v1UpgradeStatus"] = "error"
		delete(s.proc, "v1IsUpgrading")
		end()
		return nil, err
	}

	if existing := asString(s.proc["v1UpgradeAccountId"]); existing != "" {
		return fail(&namedClientError{name: "AlreadyUpgradingError", message: "Already upgrading"})
	}
	if aliveAt, ok := numberInt(s.proc["v1ClientAliveAt"]); !ok || nowMillis()-aliveAt > 40000 {
		return fail(&payloadError{payload: map[string]any{
			"type": "error", "error": true,
			"errorReason": "EnvKey v1 is not running", "errorStatus": float64(404),
		}})
	}

	loaded := asMap(s.proc["v1UpgradeLoaded"])
	if loaded == nil {
		return fail(&namedClientError{name: "NoV1UpgradeDataError", message: "No v1 upgrade data loaded"})
	}

	targetAccountID := asString(payload["accountId"])
	var numUsers int64
	if targetAccountID != "" {
		if auth := s.auth(targetAccountID); auth == nil || asString(auth["token"]) == "" {
			return fail(errors.New("Action requires authentication"))
		}
		acct := s.ensureAccount(targetAccountID)
		if asMap(acct["filteredOrgArchive"]) == nil {
			if _, err := s.decryptOrgArchive(targetAccountID, map[string]any{
				"fileName": loaded["fileName"], "filePath": loaded["filePath"],
				"encryptionKey": loaded["encryptionKey"], "isV1Upgrade": true,
			}); err != nil {
				return fail(err)
			}
		}
		numUsers = int64(len(asSlice(asMap(acct["filteredOrgArchive"])["orgUsers"])))
	} else {
		numUsers, _ = numberInt(loaded["numUsers"])
	}

	v1Upgrade := map[string]any{}
	for _, key := range []string{"ts", "signature", "stripeCustomerId", "stripeSubscriptionId", "signedPresetBilling"} {
		if value, ok := loaded[key]; ok {
			v1Upgrade[key] = value
		}
	}
	if !truthy(loaded["signedPresetBilling"]) {
		for _, key := range []string{"billingInterval", "ssoEnabled", "freeTier", "newProductId"} {
			if value, ok := payload[key]; ok {
				v1Upgrade[key] = value
			}
		}
	}
	v1Upgrade["numUsers"] = numUsers

	newRegistration := targetAccountID == ""
	if newRegistration {
		deviceName := asString(payload["deviceName"])
		if deviceName == "" {
			deviceName = asString(s.proc["defaultDeviceName"])
		}
		if deviceName == "" {
			deviceName = "v1-upgraded-device"
		}
		res, err := s.register(clientID, map[string]any{
			"hostType":               "cloud",
			"provider":               "email",
			"user":                   loaded["creator"],
			"org":                    map[string]any{"name": loaded["orgName"], "settings": defaultUpgradeOrgSettings()},
			"device":                 map[string]any{"name": deviceName},
			"emailVerificationToken": "v1-upgrade",
			"v1Upgrade":              v1Upgrade,
		}, client, api)
		if err != nil {
			return fail(err)
		}
		targetAccountID = asString(asMap(res)["userId"])
	}
	if targetAccountID == "" {
		return fail(&namedClientError{name: "Upgrade error", message: "No account id"})
	}

	if newRegistration {
		if _, err := s.decryptOrgArchive(targetAccountID, map[string]any{
			"fileName": loaded["fileName"], "filePath": loaded["filePath"],
			"encryptionKey": loaded["encryptionKey"], "isV1Upgrade": true,
		}); err != nil {
			return fail(err)
		}
	}

	importPayload := map[string]any{
		"importOrgUsers":             truthy(payload["importOrgUsers"]),
		"importLocalKeys":            truthy(payload["importLocalKeys"]),
		"importCliUsers":             false,
		"importServers":              true,
		"regenServerKeys":            true,
		"isV1Upgrade":                true,
		"isV1UpgradeIntoExistingOrg": !newRegistration,
		"v1Upgrade":                  v1Upgrade,
	}
	upgradeAccountID := targetAccountID
	backgroundTask(func() {
		s.mu.Lock()
		_, _ = s.importOrg(upgradeAccountID, clientID, importPayload, client, api)
		s.mu.Unlock()
		if onUpdate != nil {
			onUpdate()
		}
	})

	s.proc["v1UpgradeAccountId"] = targetAccountID
	end()
	return map[string]any{"accountId": targetAccountID}, nil
}
