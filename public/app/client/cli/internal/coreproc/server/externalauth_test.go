package server

// External auth session tests (task 7.3e). The community API does not
// implement CREATE/GET_EXTERNAL_AUTH_SESSION (SAML/OAuth sessions are a
// cloud/enterprise feature), so the flows are proven against canned API
// responses; the live provider leg needs a real IdP.

import (
	"testing"
	"time"
)

func withFastExternalAuth(t *testing.T) {
	t.Helper()
	oldInterval, oldMax := externalAuthPollInterval, externalAuthMaxPolls
	oldOpen, oldBackground := externalAuthOpenURL, backgroundTask
	externalAuthPollInterval = time.Millisecond
	externalAuthMaxPolls = 5
	externalAuthOpenURL = func(string) {}
	backgroundTask = func(fn func()) { fn() }
	t.Cleanup(func() {
		externalAuthPollInterval, externalAuthMaxPolls = oldInterval, oldMax
		externalAuthOpenURL, backgroundTask = oldOpen, oldBackground
	})
}

func TestCreateExternalAuthSessionForLogin(t *testing.T) {
	withFastExternalAuth(t)
	f := newTestFixture(t)
	var opened []string
	externalAuthOpenURL = func(url string) { opened = append(opened, url) }

	var createPayload map[string]any
	polls := 0
	f.api.unauthHook = func(actionType string, payload any) (map[string]any, error) {
		switch actionType {
		case actionCreateExternalAuthSession:
			createPayload = asMap(payload)
			return map[string]any{
				"type": "pendingExternalAuthSession", "id": "session-1",
				"authUrl": "https://idp.test/auth", "authMethod": "saml",
			}, nil
		case actionGetExternalAuthSession:
			polls++
			if polls == 1 {
				// The API answers 422 with the structured result while the
				// provider has not verified the user yet.
				return nil, &apiError{Message: "External auth required", Code: 422, Body: map[string]any{
					"type": "requiresExternalAuthError", "error": true,
					"errorStatus": float64(422), "errorReason": "External auth required",
				}}
			}
			return map[string]any{
				"type":    "externalAuthSession",
				"session": map[string]any{"id": "session-1", "userId": testUserID, "orgId": testOrgID},
			}, nil
		}
		return nil, nil
	}

	err := f.store.createExternalAuthSessionForLogin(testUserID, "c1", map[string]any{
		"waitOpenMs": 0, "authMethod": "saml", "provider": "saml",
		"externalAuthProviderId": "prov-1", "orgId": testOrgID, "userId": testUserID,
	}, nil, f.api, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := asString(createPayload["authType"]); got != "sign_in" {
		t.Fatalf("create authType = %q", got)
	}
	if got := asString(createPayload["userId"]); got != testUserID {
		t.Fatalf("create userId = %q", got)
	}
	if f.api.lastHost != "https://test.local" {
		t.Fatalf("create host = %q", f.api.lastHost)
	}
	if len(opened) != 1 || opened[0] != "https://idp.test/auth" {
		t.Fatalf("opened = %v", opened)
	}
	if polls != 2 {
		t.Fatalf("polls = %d", polls)
	}

	c := f.store.clientSlice("c1")
	if _, ok := c["pendingExternalAuthSession"]; ok {
		t.Fatal("pendingExternalAuthSession must clear after auth")
	}
	if _, ok := c["isAuthorizingExternallyForSessionId"]; ok {
		t.Fatal("isAuthorizingExternallyForSessionId must clear")
	}
	if _, ok := c["startingExternalAuthSession"]; ok {
		t.Fatal("startingExternalAuthSession must clear")
	}
	completed := asMap(c["completedExternalAuth"])
	if completed == nil {
		t.Fatal("completedExternalAuth missing")
	}
	if asString(completed["externalAuthSessionId"]) != "session-1" ||
		asString(completed["externalAuthProviderId"]) != "prov-1" ||
		asString(completed["orgId"]) != testOrgID ||
		asString(completed["userId"]) != testUserID ||
		asString(completed["authType"]) != "sign_in" {
		t.Fatalf("completedExternalAuth = %v", completed)
	}
}

func TestCreateExternalAuthSessionForLoginWrongProvider(t *testing.T) {
	withFastExternalAuth(t)
	f := newTestFixture(t)
	auth := f.store.auth(testUserID)
	auth["provider"] = "saml"
	auth["externalAuthProviderId"] = "prov-1"

	f.api.unauthHook = func(actionType string, payload any) (map[string]any, error) {
		if actionType == actionCreateExternalAuthSession {
			return nil, &apiError{Message: "Sign-in with email", Code: 422, Body: map[string]any{
				"type": "requiresEmailAuthError", "error": true,
				"errorStatus": float64(422), "errorReason": "Email auth required",
			}}
		}
		return nil, nil
	}

	err := f.store.createExternalAuthSessionForLogin(testUserID, "c1", map[string]any{
		"authMethod": "saml", "provider": "saml", "externalAuthProviderId": "prov-1",
		"orgId": testOrgID, "userId": testUserID,
	}, nil, f.api, nil, nil)
	if err == nil {
		t.Fatal("expected failure")
	}
	result := failurePayload(err)
	if asString(result["type"]) != "requiresEmailAuthError" {
		t.Fatalf("failure payload = %v", result)
	}
	if asString(auth["provider"]) != "email" {
		t.Fatalf("provider = %v", auth["provider"])
	}
	if _, ok := auth["externalAuthProviderId"]; ok {
		t.Fatal("externalAuthProviderId must be cleared")
	}
	c := f.store.clientSlice("c1")
	if asMap(c["startingExternalAuthSessionError"]) == nil {
		t.Fatal("startingExternalAuthSessionError missing")
	}
	if _, ok := c["startingExternalAuthSession"]; ok {
		t.Fatal("startingExternalAuthSession must clear")
	}
}

func TestExternalAuthPollStopsOnShutdown(t *testing.T) {
	withFastExternalAuth(t)
	f := newTestFixture(t)
	polls := 0
	f.api.unauthHook = func(actionType string, payload any) (map[string]any, error) {
		switch actionType {
		case actionCreateExternalAuthSession:
			return map[string]any{
				"type": "pendingExternalAuthSession", "id": "session-1",
				"authUrl": "https://idp.test/auth",
			}, nil
		case actionGetExternalAuthSession:
			polls++
			return map[string]any{"type": "requiresExternalAuthError"}, nil
		}
		return nil, nil
	}
	done := make(chan struct{})
	close(done)
	if err := f.store.createExternalAuthSessionForLogin(testUserID, "c1", map[string]any{
		"authMethod": "saml", "provider": "saml", "externalAuthProviderId": "prov-1",
		"orgId": testOrgID, "userId": testUserID,
	}, nil, f.api, done, nil); err != nil {
		t.Fatal(err)
	}
	if polls != 0 {
		t.Fatalf("polls after shutdown = %d, want 0", polls)
	}
}

func TestCreateExternalAuthSessionForLoginTimeout(t *testing.T) {
	withFastExternalAuth(t)
	externalAuthMaxPolls = 2
	f := newTestFixture(t)
	f.api.unauthHook = func(actionType string, payload any) (map[string]any, error) {
		if actionType == actionCreateExternalAuthSession {
			return map[string]any{
				"type": "pendingExternalAuthSession", "id": "session-1",
				"authUrl": "https://idp.test/auth",
			}, nil
		}
		return map[string]any{"type": "requiresExternalAuthError"}, nil
	}

	if err := f.store.createExternalAuthSessionForLogin(testUserID, "c1", map[string]any{
		"authMethod": "saml", "provider": "saml", "externalAuthProviderId": "prov-1",
		"orgId": testOrgID, "userId": testUserID,
	}, nil, f.api, nil, nil); err != nil {
		t.Fatal(err)
	}

	c := f.store.clientSlice("c1")
	if got := asString(c["authorizingExternallyErrorMessage"]); got != "External login timed out for session session-1" {
		t.Fatalf("timeout message = %q", got)
	}
	if _, ok := c["pendingExternalAuthSession"]; ok {
		t.Fatal("pendingExternalAuthSession must clear on timeout")
	}
	if _, ok := c["completedExternalAuth"]; ok {
		t.Fatal("completedExternalAuth must stay unset")
	}
}

func TestCreateExternalAuthSessionForInvite(t *testing.T) {
	withFastExternalAuth(t)
	f, identityHash, emailToken, _, loadResponse := inviteLifecycleFixture(t)
	f.api.proxy = loadResponse

	origHook := f.api.actionHook
	loads := 0
	f.api.actionHook = func(actionType string, payload any) map[string]any {
		if actionType == "envkey/api/LOAD_INVITE" {
			loads++
			if loads == 1 {
				return map[string]any{
					"type": "requiresExternalAuthError", "error": true,
					"id": "invite-1", "provider": "saml",
					"externalAuthProviderId": "prov-1", "orgId": "org-2",
					"errorStatus": float64(422), "errorReason": "External auth required",
				}
			}
		}
		return origHook(actionType, payload)
	}

	var createPayload map[string]any
	f.api.unauthHook = func(actionType string, payload any) (map[string]any, error) {
		if actionType == actionCreateExternalAuthSession {
			createPayload = asMap(payload)
			return map[string]any{
				"type": "pendingExternalAuthSession", "id": "session-9",
				"authUrl": "https://idp.test/invite",
			}, nil
		}
		return nil, nil
	}

	err := f.store.createExternalAuthSessionForInvite("c1", map[string]any{
		"authType": "accept_invite", "authMethod": "saml", "provider": "saml",
		"authObjectId": "invite-1", "externalAuthProviderId": "prov-1", "orgId": "org-2",
		"emailToken":      emailToken,
		"encryptionToken": identityHash + "_" + testEncryptionKey,
		"loadActionType":  actionLoadInvite,
	}, nil, f.api, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := asString(createPayload["authType"]); got != "accept_invite" {
		t.Fatalf("create authType = %q", got)
	}
	if got := asString(createPayload["authObjectId"]); got != "invite-1" {
		t.Fatalf("create authObjectId = %q", got)
	}
	if _, ok := createPayload["userId"]; ok {
		t.Fatal("invite session must not send userId")
	}
	if f.api.lastHost != "https://api.test" {
		t.Fatalf("host = %q", f.api.lastHost)
	}
	if loads != 2 {
		t.Fatalf("loads = %d", loads)
	}

	c := f.store.clientSlice("c1")
	completed := asMap(c["completedExternalAuth"])
	if completed == nil {
		t.Fatal("completedExternalAuth missing")
	}
	if asString(completed["userId"]) != "user-2" ||
		asString(completed["sentById"]) != testUserID ||
		asString(completed["orgId"]) != "org-2" ||
		asString(completed["authType"]) != "accept_invite" ||
		asString(completed["externalAuthSessionId"]) != "session-9" {
		t.Fatalf("completedExternalAuth = %v", completed)
	}
	if asMap(c["loadedInvite"]) == nil {
		t.Fatal("loadedInvite missing after successful poll")
	}
	if _, ok := c["pendingExternalAuthSession"]; ok {
		t.Fatal("pendingExternalAuthSession must clear")
	}
	if _, ok := c["isAuthorizingExternallyForSessionId"]; ok {
		t.Fatal("isAuthorizingExternallyForSessionId must clear")
	}
}

func TestCreateExternalAuthSessionForDeviceGrant(t *testing.T) {
	withFastExternalAuth(t)
	f, identityHash, emailToken, _, loadResponse := keyableLifecycleFixture(t, deviceGrantFlow)
	f.api.proxy = loadResponse

	origHook := f.api.actionHook
	loads := 0
	f.api.actionHook = func(actionType string, payload any) map[string]any {
		if actionType == "envkey/api/LOAD_DEVICE_GRANT" {
			loads++
			if loads == 1 {
				return map[string]any{
					"type": "requiresExternalAuthError", "error": true,
					"id": "grant-1", "provider": "saml",
					"externalAuthProviderId": "prov-1", "orgId": "org-2",
					"errorStatus": float64(422), "errorReason": "External auth required",
				}
			}
		}
		return origHook(actionType, payload)
	}

	f.api.unauthHook = func(actionType string, payload any) (map[string]any, error) {
		if actionType == actionCreateExternalAuthSession {
			return map[string]any{
				"type": "pendingExternalAuthSession", "id": "session-dg",
				"authUrl": "https://idp.test/grant",
			}, nil
		}
		return nil, nil
	}

	if err := f.store.createExternalAuthSessionForInvite("c1", map[string]any{
		"authType": "accept_device_grant", "authMethod": "saml", "provider": "saml",
		"authObjectId": "grant-1", "externalAuthProviderId": "prov-1", "orgId": "org-2",
		"emailToken":      emailToken,
		"encryptionToken": identityHash + "_" + testEncryptionKey,
		"loadActionType":  actionLoadDeviceGrant,
	}, nil, f.api, nil, nil); err != nil {
		t.Fatal(err)
	}

	if f.api.lastHost != "https://api.test" {
		t.Fatalf("host = %q", f.api.lastHost)
	}
	c := f.store.clientSlice("c1")
	if asMap(c["loadedDeviceGrant"]) == nil {
		t.Fatal("loadedDeviceGrant missing after successful poll")
	}
	completed := asMap(c["completedExternalAuth"])
	if asString(completed["authType"]) != "accept_device_grant" ||
		asString(completed["userId"]) != "user-2" ||
		asString(completed["sentById"]) != testUserID {
		t.Fatalf("completedExternalAuth = %v", completed)
	}
}

func TestCreateExternalAuthSessionForInviteInvalidToken(t *testing.T) {
	f := newTestFixture(t)
	err := f.store.createExternalAuthSessionForInvite("c1", map[string]any{
		"authType": "accept_invite", "authMethod": "saml", "provider": "saml",
		"emailToken": "i_onlytwo", "encryptionToken": "hash_key", "loadActionType": actionLoadInvite,
	}, nil, f.api, nil, nil)
	if err == nil {
		t.Fatal("expected failure")
	}
	result := failurePayload(err)
	if asString(result["type"]) != "clientError" {
		t.Fatalf("payload = %v", result)
	}
	if got := asString(asMap(result["error"])["name"]); got != "InvalidInviteToken" {
		t.Fatalf("error name = %q", got)
	}
	if len(f.api.calls) != 0 {
		t.Fatalf("no API calls expected, got %v", f.api.calls)
	}
	if asMap(f.store.clientSlice("c1")["startingExternalAuthSessionInviteError"]) == nil {
		t.Fatal("startingExternalAuthSessionInviteError missing")
	}
}

func TestLoadInviteRequiresExternalAuth(t *testing.T) {
	f, identityHash, emailToken, _, _ := inviteLifecycleFixture(t)
	f.api.proxy = map[string]any{
		"type": "requiresExternalAuthError", "error": true,
		"id": "invite-1", "provider": "saml", "externalAuthProviderId": "prov-1",
		"orgId": "org-2", "errorStatus": float64(422), "errorReason": "External auth required",
	}
	_, err := f.store.loadKeyable(inviteFlow, "c1", map[string]any{
		"encryptionToken": identityHash + "_" + testEncryptionKey,
		"emailToken":      emailToken,
	}, nil, f.api)
	if err == nil {
		t.Fatal("expected failure")
	}
	result := failurePayload(err)
	if asString(result["type"]) != "requiresExternalAuthError" ||
		asString(result["id"]) != "invite-1" ||
		asString(result["externalAuthProviderId"]) != "prov-1" ||
		asString(result["orgId"]) != "org-2" {
		t.Fatalf("failure payload = %v", result)
	}
	c := f.store.clientSlice("c1")
	stored := asMap(c["loadInviteError"])
	if asString(stored["type"]) != "requiresExternalAuthError" {
		t.Fatalf("loadInviteError = %v", stored)
	}
	if asString(c["isLoadingInvite"]) != "" {
		t.Fatal("isLoadingInvite must clear")
	}
	if asMap(c["loadedInvite"]) != nil {
		t.Fatal("loadedInvite must clear")
	}
}
