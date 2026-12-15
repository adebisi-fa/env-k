package server

// Tier B (port-cli-to-go §7.2): the local-state client actions and the
// apiRequestActions whose only custom behavior is status/error producers.
//
// Slice placement follows the TS split (core/src/types/client/state.ts):
// CLIENT_STATE_KEYS live in the per-client slice (ensureClient), ACCOUNT_STATE_KEYS
// in the account slice, the rest in proc. TS drops producer writes to keys in
// no slice list (pick() in handler.ts:722-737); Go keeps them in the client
// slice — the UI never reads them, and the extra keys are inert.

import (
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"runtime"
)

// --- slice helpers ---------------------------------------------------------

// clientSlice is the client-slice target for producer writes. Falls back to
// the proc map only when there is no client id (internal core dispatches).
func (s *stateStore) clientSlice(clientID string) map[string]any {
	if c := s.ensureClient(clientID); c != nil {
		return c
	}
	return s.proc
}

// authedOrg mirrors the TS producer guard getAuth(draft, accountId) +
// "token" in auth && !auth.token: skip when the account is missing or its
// token key is present but empty.
func (s *stateStore) authedOrg(accountID string) (orgID string, auth map[string]any, ok bool) {
	auth = s.lookupAuth(accountID)
	if auth == nil {
		return "", nil, false
	}
	if _, has := auth["token"]; has {
		if asString(auth["token"]) == "" {
			return "", nil, false
		}
	}
	return asString(auth["orgId"]), auth, true
}

// setKeyed writes sliceMap[field][key] = value, creating the inner map.
func setKeyed(sliceMap map[string]any, field, key string, value any) {
	m, _ := sliceMap[field].(map[string]any)
	if m == nil {
		m = map[string]any{}
		sliceMap[field] = m
	}
	m[key] = value
}

// deleteKeyed removes sliceMap[field][key].
func deleteKeyed(sliceMap map[string]any, field, key string) {
	if m, _ := sliceMap[field].(map[string]any); m != nil {
		delete(m, key)
	}
}

// --- status producers --------------------------------------------------------

// statusSpec mirrors lib/status.ts statusProducers (keyedBy "") and
// objectStatusProducers (keyedBy "id"/"objectType"); keyedBy "org" is the
// explicit auth-orgId variant used by the org actions (RENAME_ORG et al.).
type statusSpec struct {
	statusKey string
	errorKey  string
	keyedBy   string
}

func (p *statusSpec) key(s *stateStore, accountID string, payload map[string]any) (string, map[string]any, bool) {
	switch p.keyedBy {
	case "id":
		return asString(payload["id"]), nil, true
	case "objectType":
		return asString(payload["objectType"]), nil, true
	case "org":
		orgID, _, ok := s.authedOrg(accountID)
		return orgID, nil, ok
	}
	return "", nil, true
}

func (p *statusSpec) start(s *stateStore, clientID, accountID string, payload map[string]any) bool {
	key, _, ok := p.key(s, accountID, payload)
	if !ok {
		return false
	}
	c := s.clientSlice(clientID)
	if p.keyedBy == "" {
		c[p.statusKey] = true
		delete(c, p.errorKey)
	} else {
		setKeyed(c, p.statusKey, key, true)
		deleteKeyed(c, p.errorKey, key)
	}
	return true
}

func (p *statusSpec) failure(s *stateStore, clientID, accountID string, payload map[string]any, errPayload any) {
	key, _, ok := p.key(s, accountID, payload)
	if !ok {
		return
	}
	c := s.clientSlice(clientID)
	if p.keyedBy == "" {
		c[p.errorKey] = errPayload
	} else {
		setKeyed(c, p.errorKey, key, errPayload)
	}
}

func (p *statusSpec) end(s *stateStore, clientID, accountID string, payload map[string]any) {
	key, _, ok := p.key(s, accountID, payload)
	if !ok {
		return
	}
	c := s.clientSlice(clientID)
	if p.keyedBy == "" {
		delete(c, p.statusKey)
	} else {
		deleteKeyed(c, p.statusKey, key)
	}
}

// actionProducers are the lifecycle hooks around the tier-A proxy. start runs
// before the API call, success after a 2xx, failure on error (with the
// clientError payload the UI receives), end on both paths unless noEnd.
type actionProducers struct {
	status  *statusSpec
	start   func(s *stateStore, clientID, accountID string, payload map[string]any)
	success func(s *stateStore, clientID, accountID string, reqPayload, res map[string]any)
	failure func(s *stateStore, clientID, accountID string, reqPayload map[string]any, errPayload any)
	end     func(s *stateStore, clientID, accountID string, payload map[string]any)
	noEnd   bool
}

func (p actionProducers) runStart(s *stateStore, clientID, accountID string, payload map[string]any) {
	if p.status != nil {
		p.status.start(s, clientID, accountID, payload)
	}
	if p.start != nil {
		p.start(s, clientID, accountID, payload)
	}
}

func (p actionProducers) runFailure(s *stateStore, clientID, accountID string, payload map[string]any, errPayload any) {
	if p.status != nil {
		p.status.failure(s, clientID, accountID, payload, errPayload)
	}
	if p.failure != nil {
		p.failure(s, clientID, accountID, payload, errPayload)
	}
}

func (p actionProducers) runEnd(s *stateStore, clientID, accountID string, payload map[string]any) {
	if p.noEnd {
		return
	}
	if p.status != nil {
		p.status.end(s, clientID, accountID, payload)
	}
	if p.end != nil {
		p.end(s, clientID, accountID, payload)
	}
}

// proxiedActions are tier-A-style forwards that additionally run producers.
// loggableType/graphAction stay on the recordedActionSubset row.
var proxiedActions = map[string]actionProducers{
	"envkey/api/RENAME_ORG": {
		status: &statusSpec{statusKey: "isRenaming", errorKey: "renameErrors", keyedBy: "org"},
		success: func(s *stateStore, _, accountID string, reqPayload, _ map[string]any) {
			if _, auth, ok := s.authedOrg(accountID); ok && asString(auth["type"]) == "clientUserAuth" {
				auth["orgName"] = reqPayload["name"]
			}
		},
	},
	"envkey/api/UPDATE_ORG_SETTINGS": {
		status: &statusSpec{statusKey: "isUpdatingSettings", errorKey: "updateSettingsErrors", keyedBy: "org"},
		success: func(s *stateStore, _, accountID string, reqPayload, _ map[string]any) {
			cryptoSettings := asMap(reqPayload["crypto"])
			if cryptoSettings == nil {
				return
			}
			_, auth, ok := s.authedOrg(accountID)
			if !ok || asString(auth["type"]) != "clientUserAuth" {
				return
			}
			if v, isBool := authBool(cryptoSettings["requiresPassphrase"]); isBool {
				auth["requiresPassphrase"] = v
			}
			if v, isBool := authBool(cryptoSettings["requiresLockout"]); isBool {
				auth["requiresLockout"] = v
				if !v {
					delete(auth, "lockoutMs")
				}
			}
			if n, ok := numberInt(cryptoSettings["lockoutMs"]); ok {
				auth["lockoutMs"] = n
			}
		},
	},
	"envkey/api/SET_ORG_ALLOWED_IPS": {
		status: &statusSpec{statusKey: "isUpdatingFirewall", errorKey: "updateFirewallErrors", keyedBy: "org"},
	},
	"envkey/api/REMOVE_FROM_ORG": {
		status: &statusSpec{statusKey: "isRemoving", errorKey: "removeErrors", keyedBy: "id"},
		success: func(s *stateStore, clientID, accountID string, reqPayload, _ map[string]any) {
			id := asString(reqPayload["id"])
			accounts, _ := s.proc["orgUserAccounts"].(map[string]any)
			if accounts == nil {
				return
			}
			if _, exists := accounts[id]; !exists {
				return
			}
			orgID, _, authOK := s.authedOrg(accountID)
			_ = orgID
			delete(accounts, id)
			// defaultAccountId fixup (REMOVE_FROM_ORG successStateProducer)
			defaultID := asString(s.proc["defaultAccountId"])
			if defaultID == id {
				delete(s.proc, "defaultAccountId")
				defaultID = ""
			}
			if len(accounts) == 1 {
				for _, raw := range accounts {
					defaultID = asString(asMap(raw)["userId"])
				}
				s.proc["defaultAccountId"] = defaultID
			}
			// Removing your own account resets the account + client slices.
			if authOK && id == accountID {
				s.resetAccountToDefaults(accountID)
				delete(s.clientStates, clientID)
			}
		},
	},
	"envkey/api/DELETE_ORG": {
		status: &statusSpec{statusKey: "isRemoving", errorKey: "removeErrors", keyedBy: "org"},
		success: func(s *stateStore, clientID, accountID string, _ map[string]any, _ map[string]any) {
			s.resetAccountToDefaults(accountID)
			delete(s.clientStates, clientID)
			if accounts, _ := s.proc["orgUserAccounts"].(map[string]any); accounts != nil {
				delete(accounts, accountID)
			}
		},
		noEnd: true, // TS deletes isRemoving in the failure producer; success resets state
		failure: func(s *stateStore, clientID, accountID string, payload map[string]any, _ any) {
			if orgID, _, ok := s.authedOrg(accountID); ok {
				deleteKeyed(s.clientSlice(clientID), "isRemoving", orgID)
			}
		},
	},
	"envkey/api/FETCH_ORG_STATS": {
		status: &statusSpec{statusKey: "isFetchingOrgStats", errorKey: "fetchOrgStatsError"},
		success: func(s *stateStore, _, accountID string, _ map[string]any, res map[string]any) {
			if acct := s.ensureAccount(accountID); acct != nil {
				setOrDelete(acct, "orgStats", res["orgStats"])
			}
		},
	},
	"envkey/api/CHECK_EMAIL_TOKEN_VALID": {
		status: &statusSpec{statusKey: "isVerifyingEmailCode", errorKey: "verifyEmailCodeError"},
	},
	"envkey/api/CREATE_EMAIL_VERIFICATION": {
		start: func(s *stateStore, clientID, accountID string, payload map[string]any) {
			c := s.clientSlice(clientID)
			c["isVerifyingEmail"] = true
			c["verifyingEmail"] = payload["email"]
			for _, k := range []string{"verifyEmailError", "verifyEmailCodeError", "isVerifyingEmailCode", "emailVerificationCode"} {
				delete(c, k)
			}
		},
		end: func(s *stateStore, clientID, _ string, _ map[string]any) {
			delete(s.clientSlice(clientID), "isVerifyingEmail")
		},
		failure: func(s *stateStore, clientID, accountID string, _ map[string]any, errPayload any) {
			// signInWrongProviderError rewrites the account's expected provider.
			err := asMap(errPayload)
			if asString(err["type"]) == "signInWrongProviderError" && accountID != "" {
				if providers := asSlice(err["providers"]); len(providers) > 0 {
					provider := asMap(providers[0])
					if auth := s.auth(accountID); auth != nil && provider != nil {
						auth["provider"] = provider["provider"]
						auth["externalAuthProviderId"] = provider["externalAuthProviderId"]
					}
				}
			}
			s.clientSlice(clientID)["verifyEmailError"] = errPayload
		},
	},
	"envkey/api/CLOUD_BILLING_CHECK_PROMOTION_CODE": {
		status: &statusSpec{statusKey: "cloudBillingIsCheckingPromotionCode", errorKey: "cloudBillingCheckPromotionCodeError"},
		success: func(s *stateStore, clientID, _ string, reqPayload, res map[string]any) {
			c := s.clientSlice(clientID)
			if exists, _ := res["exists"].(bool); exists {
				c["cloudBillingPromotionCode"] = map[string]any{
					"code":       reqPayload["code"],
					"amountOff":  res["amountOff"],
					"percentOff": res["percentOff"],
				}
			} else {
				delete(c, "cloudBillingPromotionCode")
			}
		},
	},
	"envkey/api/CLOUD_BILLING_FETCH_INVOICES": {
		status: &statusSpec{statusKey: "cloudBillingIsFetchingInvoices", errorKey: "cloudBillingFetchInvoicesError"},
		success: func(s *stateStore, clientID, _ string, _ map[string]any, res map[string]any) {
			s.clientSlice(clientID)["cloudBillingInvoices"] = res["invoices"]
		},
	},
	"envkey/api/CLOUD_BILLING_LOAD_PRODUCTS": {
		// authenticated: undefined in TS — posts without auth meta; the
		// fields are proc-slice (ephemeral, excluded from persistence).
		start: func(s *stateStore, _ string, _ string, _ map[string]any) {
			s.proc["isLoadingCloudProducts"] = true
			delete(s.proc, "loadCloudProductsError")
		},
		success: func(s *stateStore, _ string, _ string, _ map[string]any, res map[string]any) {
			s.proc["cloudProducts"] = res["products"]
			s.proc["cloudPrices"] = res["prices"]
		},
		failure: func(s *stateStore, _ string, _ string, _ map[string]any, errPayload any) {
			s.proc["loadCloudProductsError"] = errPayload
		},
		end: func(s *stateStore, _ string, _ string, _ map[string]any) {
			delete(s.proc, "isLoadingCloudProducts")
		},
	},
	"envkey/api/GET_EXTERNAL_AUTH_PROVIDERS": {
		status: &statusSpec{statusKey: "isFetchingAuthProviders", errorKey: "fetchAuthProvidersError"},
		success: func(s *stateStore, clientID, _ string, _ map[string]any, res map[string]any) {
			c := s.clientSlice(clientID)
			c["externalAuthProviders"] = res["providers"]
			saml := asMap(res["samlSettingsByProviderId"])
			if saml == nil {
				saml = map[string]any{}
			}
			c["samlSettingsByProviderId"] = saml
		},
	},
	"envkey/api/CREATE_ORG_SAML_PROVIDER": {
		status: &statusSpec{statusKey: "isCreatingSamlProvider", errorKey: "createSamlError"},
	},
	"envkey/api/CREATE_GROUP": {
		status: &statusSpec{statusKey: "isCreatingGroup", errorKey: "createGroupErrors", keyedBy: "objectType"},
	},
	"envkey/api/UPGRADE_SELF_HOSTED": {
		status: &statusSpec{statusKey: "isDispatchingSelfHostedUpgrade", errorKey: "upgradeSelfHostedError"},
		success: func(s *stateStore, _ string, _ string, _ map[string]any, _ map[string]any) {
			delete(s.proc, "skippedSelfHostedUpgradeAt")
			s.proc["selfHostedUpgradesAvailable"] = map[string]any{}
		},
	},
	// removeObjectProducers = objectStatusProducers("isRemoving","removeErrors")
	// keyed by payload.id (lib/status.ts:25-60,138).
	"envkey/api/DELETE_APP":              {status: &statusSpec{statusKey: "isRemoving", errorKey: "removeErrors", keyedBy: "id"}},
	"envkey/api/DELETE_APP_USER_GROUP":   {status: &statusSpec{statusKey: "isRemoving", errorKey: "removeErrors", keyedBy: "id"}},
	"envkey/api/DELETE_ENVIRONMENT":      {status: &statusSpec{statusKey: "isRemoving", errorKey: "removeErrors", keyedBy: "id"}},
	"envkey/api/DELETE_GROUP":            {status: &statusSpec{statusKey: "isRemoving", errorKey: "removeErrors", keyedBy: "id"}},
	"envkey/api/DELETE_GROUP_MEMBERSHIP": {status: &statusSpec{statusKey: "isRemoving", errorKey: "removeErrors", keyedBy: "id"}},
	"envkey/api/DISCONNECT_BLOCK":        {status: &statusSpec{statusKey: "isRemoving", errorKey: "removeErrors", keyedBy: "id"}},
	"envkey/api/REMOVE_APP_ACCESS":       {status: &statusSpec{statusKey: "isRemoving", errorKey: "removeErrors", keyedBy: "id"}},
	"envkey/api/CLOUD_BILLING_CHECK_V1_PENDING_UPGRADE": {
		status: &statusSpec{statusKey: "isCheckingV1PendingUpgrade", errorKey: "checkV1PendingUpgradeError"},
		success: func(s *stateStore, _, _ string, _, res map[string]any) {
			// billing.ts successStateProducer: draft.hasV1PendingUpgrade =
			// payload.hasPendingUpgrade (proc slice).
			s.proc["hasV1PendingUpgrade"] = res["hasPendingUpgrade"]
		},
	},
}

func authBool(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

// proxiedAction runs the producer lifecycle around the tier-A forward.
func (s *stateStore) proxiedAction(accountID, clientID, actionType string, payload map[string]any, client any, api apiPoster, spec actionSpec) (any, error) {
	p := proxiedActions[actionType]
	p.runStart(s, clientID, accountID, payload)
	res, err := s.proxyGraphAction(accountID, actionType, payload, client, api, spec)
	if err != nil {
		p.runFailure(s, clientID, accountID, payload, failurePayload(err))
		p.runEnd(s, clientID, accountID, payload)
		return nil, err
	}
	if p.success != nil {
		p.success(s, clientID, accountID, payload, res)
	}
	p.runEnd(s, clientID, accountID, payload)
	return res, nil
}

// --- account lifecycle -------------------------------------------------------

// resetAccountToDefaults replaces the account slice with defaults, keeping the
// three pending fields (TS: R.omit(pending fields, defaultAccountState) spread).
func (s *stateStore) resetAccountToDefaults(accountID string) {
	acct := s.accountStates[accountID]
	if acct == nil {
		return
	}
	fresh := cloneMap(s.defaults.Account)
	for _, k := range []string{"pendingEnvUpdates", "pendingEnvsUpdatedAt", "pendingInvites"} {
		if v, ok := acct[k]; ok {
			fresh[k] = v
		}
	}
	s.accountStates[accountID] = fresh
}

const actionSignOut = "envkey/client/SIGN_OUT"

// signOut mirrors handlers/sessions.ts SIGN_OUT: CLEAR_TOKEN best-effort,
// then reset the account (keeping pending fields) and client slices and drop
// the token from the auth record. Always succeeds.
func (s *stateStore) signOut(contextAccountID, clientID string, payload map[string]any, client any, api apiPoster) {
	accountID := asString(payload["accountId"])
	if accountID == "" {
		accountID = contextAccountID
	}
	// "if it fails we still just sign out on the client-side"
	_, _ = api.postAPIAction(s, accountID, "envkey/api/CLEAR_TOKEN", map[string]any{}, client, nil, nil, nil)
	s.resetAccountToDefaults(accountID)
	delete(s.clientStates, clientID)
	if accounts, _ := s.proc["orgUserAccounts"].(map[string]any); accounts != nil {
		if auth := asMap(accounts[accountID]); auth != nil {
			delete(auth, "token")
		}
	}
}

const actionOpenURL = "envkey/client/OPEN_URL"

// openExternalURL mirrors lib/open.ts (the `open` npm package): fire and
// forget, http(s) only.
func openExternalURL(url string) {
	if len(url) < 8 || (url[:7] != "http://" && url[:8] != "https://") {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err == nil {
		go func() { _ = cmd.Wait() }()
	}
}

// --- state-only client actions ----------------------------------------------

// stateOnlyActions are pure state writes (clientAction stateProducer /
// procStateProducer). rawPayload carries the untyped payload for the one
// action (REMOVE_PENDING_INVITE) whose payload is a bare number.
var stateOnlyActions = map[string]func(s *stateStore, clientID, accountID string, payload map[string]any, rawPayload any){
	"envkey/client/SET_UI_LAST_SELECTED_ACCOUNT_ID": func(s *stateStore, _, _ string, payload map[string]any, _ any) {
		setOrDelete(s.proc, "uiLastSelectedAccountId", payload["selectedAccountId"])
	},
	"envkey/client/SET_DEFAULT_DEVICE_NAME": func(s *stateStore, _, _ string, payload map[string]any, _ any) {
		setOrDelete(s.proc, "defaultDeviceName", payload["name"])
	},
	"envkey/client/SELECT_DEFAULT_ACCOUNT": func(s *stateStore, clientID, accountID string, payload map[string]any, _ any) {
		// TS resets the account + client slices to defaults and sets
		// proc.defaultAccountId (handlers/sessions.ts).
		acct := s.ensureAccount(accountID)
		if defaults, err := deepCopyJSON(s.defaults.Account); err == nil {
			fresh := asMap(defaults)
			for k := range acct {
				delete(acct, k)
			}
			for k, v := range fresh {
				acct[k] = v
			}
		}
		client := s.clientSlice(clientID)
		if defaults, err := deepCopyJSON(s.defaults.Client); err == nil {
			fresh := asMap(defaults)
			for k := range client {
				delete(client, k)
			}
			for k, v := range fresh {
				client[k] = v
			}
		}
		setOrDelete(s.proc, "defaultAccountId", payload["accountId"])
	},
	"envkey/client/SKIP_SELF_HOSTED_UPGRADE_FOR_NOW": func(s *stateStore, _, _ string, _ map[string]any, _ any) {
		s.proc["skippedSelfHostedUpgradeAt"] = nowMillis()
	},
	"envkey/client/CLEAR_THROTTLE_ERROR": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		delete(s.clientSlice(clientID), "throttleError")
	},
	"envkey/client/CLEAR_GENERATED_CLI_USERS": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		s.clientSlice(clientID)["generatedCliUsers"] = []any{}
	},
	"envkey/client/CLEAR_GENERATED_DEVICE_GRANTS": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		s.clientSlice(clientID)["generatedDeviceGrants"] = []any{}
	},
	"envkey/client/CLEAR_GENERATED_INVITES": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		s.clientSlice(clientID)["generatedInvites"] = []any{}
	},
	"envkey/client/CLEAR_GENERATED_ENVKEY": func(s *stateStore, clientID, _ string, payload map[string]any, _ any) {
		deleteKeyed(s.clientSlice(clientID), "generatedEnvkeys", asString(payload["keyableParentId"]))
	},
	"envkey/client/CLEAR_ALL_GENERATED_ENVKEYS": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		s.clientSlice(clientID)["generatedEnvkeys"] = map[string]any{}
	},
	"envkey/client/CLEAR_GENERATED_RECOVERY_KEY": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		delete(s.clientSlice(clientID), "generatedRecoveryKey")
	},
	"envkey/client/RESET_INVITE": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		c := s.clientSlice(clientID)
		for _, k := range []string{"loadedInviteIdentityHash", "loadedInvitePrivkey", "loadedInvite", "loadInviteError", "loadedInviteEmailToken", "loadedInviteOrgId"} {
			delete(c, k)
		}
	},
	"envkey/client/RESET_DEVICE_GRANT": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		c := s.clientSlice(clientID)
		for _, k := range []string{"loadedDeviceGrantIdentityHash", "loadedDeviceGrantPrivkey", "loadedDeviceGrant", "loadDeviceGrantError", "loadedDeviceGrantEmailToken", "loadedDeviceGrantOrgId"} {
			delete(c, k)
		}
	},
	"envkey/client/RESET_RECOVERY_KEY": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		c := s.clientSlice(clientID)
		for _, k := range []string{"loadedRecoveryKeyIdentityHash", "loadedRecoveryPrivkey", "loadedRecoveryKey", "loadRecoveryKeyError", "loadedRecoveryKeyEmailToken", "loadedRecoveryKeyOrgId"} {
			delete(c, k)
		}
	},
	"envkey/client/RESET_EMAIL_VERIFICATION": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		c := s.clientSlice(clientID)
		for _, k := range []string{"verifyEmailError", "verifyEmailCodeError", "verifyingEmail", "emailVerificationCode", "isVerifyingEmail", "isVerifyingEmailCode"} {
			delete(c, k)
		}
	},
	"envkey/client/RESET_EXTERNAL_AUTH": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		c := s.clientSlice(clientID)
		for _, k := range []string{
			"completedExternalAuth", "startingExternalAuthSession", "startingExternalAuthSessionInvite",
			"startingExternalAuthSessionError", "startingExternalAuthSessionInviteError",
			"externalAuthSessionCreationError", "authorizingExternallyErrorMessage",
			"isAuthorizingExternallyForSessionId", "pendingExternalAuthSession",
		} {
			delete(c, k)
		}
	},
	"envkey/client/RESET_ORG_IMPORT": func(s *stateStore, _ string, accountID string, _ map[string]any, _ any) {
		if acct := s.ensureAccount(accountID); acct != nil {
			for _, k := range []string{"unfilteredOrgArchive", "filteredOrgArchive", "decryptOrgArchiveError", "isDecryptingOrgArchive", "isImportingOrg", "importOrgStatus", "importOrgError"} {
				delete(acct, k)
			}
		}
	},
	// INTEGRATIONS_VANTA_RESET_EXTERNAL_AUTH: client-slice vanta fields
	// (handlers/integrations/vanta.ts:258-272).
	"envkey/client/INTEGRATIONS_VANTA_RESET_EXTERNAL_AUTH": func(s *stateStore, clientID, _ string, _ map[string]any, _ any) {
		c := s.clientSlice(clientID)
		for _, k := range []string{
			"vantaCompletedExternalAuth", "vantaStartingExternalAuthSessionError",
			"vantaExternalAuthSessionCreationError", "vantaAuthorizingExternallyErrorMessage",
			"vantaConnectingAccount", "vantaIsAuthorizingExternallyForSessionId",
			"vantaPendingExternalAuthSession",
		} {
			delete(c, k)
		}
	},
	// RESET_V1_UPGRADE (handlers/org_import_export.ts:2239-2278): proc v1
	// fields, account archive/import fields, and updateImportStatus(undefined)
	// (SET_IMPORT_ORG_STATUS dispatches inline; the worker socket message has no
	// Go equivalent).
	"envkey/client/RESET_V1_UPGRADE": func(s *stateStore, clientID, accountID string, payload map[string]any, _ any) {
		for _, k := range []string{
			"v1UpgradeLoaded", "v1IsUpgrading", "v1UpgradeError", "v1UpgradeInviteToken",
			"v1UpgradeEncryptionToken", "v1UpgradeAccountId", "v1UpgradeStatus",
			"v1UpgradeAcceptedInvite", "v1ActiveUpgrade", "v1ClientAliveAt",
			"hasV1PendingUpgrade",
		} {
			delete(s.proc, k)
		}
		if acct := s.ensureAccount(accountID); acct != nil {
			for _, k := range []string{
				"unfilteredOrgArchive", "filteredOrgArchive", "decryptOrgArchiveError",
				"isDecryptingOrgArchive", "isImportingOrg", "importOrgStatus", "importOrgError",
			} {
				delete(acct, k)
			}
		}
		delete(s.clientSlice(clientID), "importStatus")
		if cancel, _ := payload["cancelUpgrade"].(bool); cancel {
			s.proc["v1UpgradeStatus"] = "canceled"
		}
	},
	"envkey/client/ADD_PENDING_INVITE": func(s *stateStore, _ string, accountID string, payload map[string]any, _ any) {
		acct := s.ensureAccount(accountID)
		if acct == nil {
			return
		}
		acct["pendingInvites"] = append(asSlice(acct["pendingInvites"]), payload)
	},
	// UPDATE_PENDING_INVITE's wire name is envkey/client/EDIT_PENDING_INVITE
	// (core/src/types/client/action_type.ts:51).
	"envkey/client/EDIT_PENDING_INVITE": func(s *stateStore, _ string, accountID string, payload map[string]any, _ any) {
		acct := s.ensureAccount(accountID)
		if acct == nil {
			return
		}
		idx, ok := numberInt(payload["index"])
		invites := asSlice(acct["pendingInvites"])
		if !ok || idx < 0 || idx >= int64(len(invites)) {
			return
		}
		invites[idx] = payload["pending"]
		acct["pendingInvites"] = invites
	},
	"envkey/client/REMOVE_PENDING_INVITE": func(s *stateStore, _ string, accountID string, _ map[string]any, rawPayload any) {
		acct := s.ensureAccount(accountID)
		if acct == nil {
			return
		}
		idx, ok := numberInt(rawPayload)
		invites := asSlice(acct["pendingInvites"])
		if !ok || idx < 0 || idx >= int64(len(invites)) {
			return
		}
		acct["pendingInvites"] = append(invites[:idx], invites[idx+1:]...)
	},
	"envkey/client/DISCONNECT_CLIENT": func(s *stateStore, clientID, accountID string, _ map[string]any, _ any) {
		delete(s.clientStates, clientID)
		if accountID != "" {
			if cliKeys, _ := s.proc["cliKeyAccounts"].(map[string]any); cliKeys != nil {
				sum := sha256.Sum256([]byte(accountID))
				delete(cliKeys, hex.EncodeToString(sum[:]))
			}
		}
	},
	"envkey/client/RESET_ENVS": func(s *stateStore, _, accountID string, payload map[string]any, _ any) {
		s.resetEnvs(accountID, payload, nowMillis())
	},
}

// resetEnvs mirrors handlers/envs.ts RESET_ENVS: drop pending updates for the
// targeted environments/entry keys, then recalc every kept update's reverse
// patch (recalcReverseDiffsProducer). The IMPORT_ENVIRONMENT entry-key filter
// is a no-op here: Go never queues IMPORT_ENVIRONMENT updates (org import is
// tier C).
func (s *stateStore) resetEnvs(accountID string, payload map[string]any, now int64) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return
	}
	updates := asSlice(acct["pendingEnvUpdates"])

	pendingSet := map[string]bool{}
	for _, raw := range updates {
		if id := asString(asMap(asMap(raw)["meta"])["environmentId"]); id != "" {
			pendingSet[id] = true
		}
	}
	target := map[string]bool{}
	if list := asSlice(payload["pendingEnvironmentIds"]); len(list) > 0 {
		for _, raw := range list {
			if id := asString(raw); pendingSet[id] {
				target[id] = true
			}
		}
	} else {
		target = pendingSet
	}
	entryKeys := toStringSlice(payload["entryKeys"])

	kept := make([]any, 0, len(updates))
	for _, raw := range updates {
		action := asMap(raw)
		meta := asMap(action["meta"])
		if len(asSlice(asMap(action["payload"])["diffs"])) == 0 || len(toStringSlice(meta["entryKeys"])) == 0 {
			continue
		}
		envID := asString(meta["environmentId"])
		if !target[envID] {
			kept = append(kept, raw)
			continue
		}
		if len(entryKeys) > 0 && !intersectsStrings(entryKeys, toStringSlice(meta["entryKeys"])) {
			kept = append(kept, raw)
		}
	}

	// recalcReverseDiffsProducer: reverse = patch(next, previous) where
	// previous is the committed env plus all earlier kept updates for the env.
	for i, raw := range kept {
		action := asMap(raw)
		meta := asMap(action["meta"])
		envID := asString(meta["environmentId"])
		prev, err := s.envBase(accountID, envID)
		if err != nil {
			continue
		}
		for _, prior := range kept[:i] {
			if asString(asMap(asMap(prior)["meta"])["environmentId"]) != envID {
				continue
			}
			if next, err := applyPendingToEnv(prev, []any{prior}); err == nil {
				prev = next
			}
		}
		next, err := applyPendingToEnv(prev, []any{action})
		if err != nil {
			continue
		}
		asMap(action["payload"])["reverse"] = toAnySlice(createPatch(next, prev))
	}

	acct["pendingEnvUpdates"] = kept
	acct["pendingEnvsUpdatedAt"] = now
}

func toStringSlice(v any) []string {
	out := []string{}
	for _, item := range asSlice(v) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func intersectsStrings(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}
