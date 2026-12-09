package server

// External auth sessions (task 7.3e): CREATE_EXTERNAL_AUTH_SESSION_FOR_LOGIN
// and CREATE_EXTERNAL_AUTH_SESSION_FOR_INVITE. Both create a pending session
// on the API host, open the provider URL, return immediately, and poll in the
// background (GET_EXTERNAL_AUTH_SESSION for sign-in; LOAD_INVITE /
// LOAD_DEVICE_GRANT for invites) until the session is verified, cancelled, or
// times out. Mirrors core_process handlers/external_providers.ts.

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const (
	actionCreateExternalAuthSession          = "envkey/api/CREATE_EXTERNAL_AUTH_SESSION"
	actionGetExternalAuthSession             = "envkey/api/GET_EXTERNAL_AUTH_SESSION"
	actionCreateExternalAuthSessionForLogin  = "envkey/client/CREATE_EXTERNAL_AUTH_SESSION_FOR_LOGIN"
	actionCreateExternalAuthSessionForInvite = "envkey/client/CREATE_EXTERNAL_AUTH_SESSION_FOR_INVITE"
)

// Test seams: the TS uses wait(1000) and up to 1200 iterations; tests shrink
// both and run the background work inline.
var (
	externalAuthPollInterval = time.Second
	externalAuthMaxPolls     = 1200
	externalAuthOpenURL      = openExternalURL
	backgroundTask           = func(fn func()) { go fn() }
)

// payloadError carries a structured result payload as an action failure
// (TS dispatchFailure(payload), e.g. requiresExternalAuthError).
type payloadError struct{ payload map[string]any }

func (e *payloadError) Error() string {
	if reason := asString(e.payload["errorReason"]); reason != "" {
		return reason
	}
	if t := asString(e.payload["type"]); t != "" {
		return t
	}
	return "action failed"
}

// namedClientError is a clientError with a custom name (TS dispatchFailure
// with {type:"clientError", error:{name,...}}).
type namedClientError struct{ name, message string }

func (e *namedClientError) Error() string { return e.message }

// failurePayload mirrors the TS core: an HTTP error throws the parsed API
// body, which becomes the failure action payload; everything else is a
// clientError.
func failurePayload(err error) map[string]any {
	var pe *payloadError
	if errors.As(err, &pe) {
		return pe.payload
	}
	var ne *namedClientError
	if errors.As(err, &ne) {
		return map[string]any{
			"type":  "clientError",
			"error": map[string]any{"name": ne.name, "message": ne.message},
		}
	}
	var ae *apiError
	if errors.As(err, &ae) && ae.Body != nil {
		return ae.Body
	}
	return clientError(err)
}

// stopped reports whether the core is shutting down (nil done in tests).
func stopped(done <-chan struct{}) bool {
	if done == nil {
		return false
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// resultMessage mirrors TS errorStatus?.toString() ?? failure.type.
func resultMessage(result map[string]any) string {
	if raw := asString(result["errorStatus"]); raw != "" {
		return raw
	}
	if raw := asString(result["errorReason"]); raw != "" {
		return raw
	}
	if n, ok := numberInt(result["errorStatus"]); ok {
		return strconv.FormatInt(n, 10)
	}
	return asString(result["type"])
}

// createExternalAuthSessionForLogin mirrors the FOR_LOGIN asyncClientAction.
func (s *stateStore) createExternalAuthSessionForLogin(accountID, clientID string, payload map[string]any, client any, api apiPoster, done <-chan struct{}, onUpdate func()) error {
	c := s.clientSlice(clientID)
	c["startingExternalAuthSession"] = true
	delete(c, "pendingExternalAuthSession")
	delete(c, "startingExternalAuthSessionError")
	delete(c, "externalAuthSessionCreationError")
	delete(c, "authorizingExternallyErrorMessage")
	defer delete(c, "startingExternalAuthSession")

	userID := asString(payload["userId"])
	sessionPayload := map[string]any{
		"authType":               "sign_in",
		"authMethod":             payload["authMethod"],
		"provider":               payload["provider"],
		"orgId":                  payload["orgId"],
		"userId":                 payload["userId"],
		"externalAuthProviderId": payload["externalAuthProviderId"],
	}
	hostURL := s.hostURL(accountID)
	res, err := postUnauthAt(api, s, hostURL, actionCreateExternalAuthSession, sessionPayload, client, []string{"hostAction"})
	fail := func(result map[string]any) error {
		// TS failureStateProducer: rewrite the account's expected provider.
		if accounts, _ := s.proc["orgUserAccounts"].(map[string]any); accounts != nil {
			if auth := asMap(accounts[userID]); auth != nil {
				switch asString(result["type"]) {
				case "requiresEmailAuthError":
					auth["provider"] = "email"
					delete(auth, "externalAuthProviderId")
				case "signInWrongProviderError":
					if providers := asSlice(result["providers"]); len(providers) > 0 {
						if provider := asMap(providers[0]); provider != nil {
							auth["provider"] = provider["provider"]
							auth["externalAuthProviderId"] = provider["externalAuthProviderId"]
						}
					}
				}
			}
		}
		c["startingExternalAuthSessionError"] = result
		return &payloadError{payload: result}
	}
	if err != nil {
		return fail(failurePayload(err))
	}
	if asString(res["type"]) != "pendingExternalAuthSession" {
		// most likely the SAML provider was deleted and the user fell back to
		// email auth
		return fail(res)
	}

	sessionID := asString(res["id"])
	authURL := asString(res["authUrl"])
	c["pendingExternalAuthSession"] = map[string]any{"id": sessionID, "authUrl": authURL}
	waitOpenMs, _ := numberInt(payload["waitOpenMs"])
	backgroundTask(func() {
		// setTimeout(backgroundWork, waitOpenMs) before opening the URL.
		if waitOpenMs > 0 {
			time.Sleep(time.Duration(waitOpenMs) * time.Millisecond)
		}
		externalAuthOpenURL(authURL)
		s.waitForExternalAuth(accountID, clientID, sessionID, payload, client, api, done, onUpdate)
	})
	return nil
}

// waitForExternalAuth mirrors WAIT_FOR_EXTERNAL_AUTH: poll
// GET_EXTERNAL_AUTH_SESSION until verified, cancelled, or timed out.
func (s *stateStore) waitForExternalAuth(accountID, clientID, sessionID string, payload map[string]any, client any, api apiPoster, done <-chan struct{}, onUpdate func()) {
	var hostURL string
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		hostURL = s.hostURL(accountID)
	}()
	start := func() {
		s.mu.Lock()
		c := s.clientSlice(clientID)
		c["isAuthorizingExternallyForSessionId"] = sessionID
		delete(c, "completedExternalAuth")
		delete(c, "startingExternalAuthSessionError")
		delete(c, "externalAuthSessionCreationError")
		delete(c, "authorizingExternallyErrorMessage")
		s.mu.Unlock()
	}
	start()

	finished := func(apply func(c map[string]any)) {
		s.mu.Lock()
		c := s.clientSlice(clientID)
		apply(c)
		s.mu.Unlock()
		if onUpdate != nil {
			onUpdate()
		}
	}

	for i := 0; i < externalAuthMaxPolls; i++ {
		if stopped(done) {
			return
		}
		var result map[string]any
		var apiErr error
		func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			result, apiErr = postUnauthAt(api, s, hostURL, actionGetExternalAuthSession,
				map[string]any{"id": sessionID}, client, []string{"hostAction"})
		}()
		if apiErr != nil {
			var ae *apiError
			if errors.As(apiErr, &ae) && ae.Code == 404 {
				return // session deleted: TS returns quietly
			}
			result = failurePayload(apiErr)
		}

		s.mu.Lock()
		c := s.clientSlice(clientID)
		if asString(c["isAuthorizingExternallyForSessionId"]) != sessionID {
			s.mu.Unlock()
			return // a newer session started
		}
		sessionAlive := true
		if status, ok := numberInt(result["errorStatus"]); ok && status == 404 {
			s.mu.Unlock()
			return // session deleted while waiting
		}
		if asString(result["type"]) == "requiresExternalAuthError" {
			// still waiting on the provider
		} else if asString(result["type"]) != "externalAuthSession" {
			c["authorizingExternallyErrorMessage"] = resultMessage(result)
			delete(c, "isAuthorizingExternallyForSessionId")
			delete(c, "pendingExternalAuthSession")
			sessionAlive = false
		}
		s.mu.Unlock()
		if !sessionAlive {
			if onUpdate != nil {
				onUpdate()
			}
			return
		}

		if asString(result["type"]) == "requiresExternalAuthError" {
			time.Sleep(externalAuthPollInterval)
			continue
		}

		session := asMap(result["session"])
		finished(func(c map[string]any) {
			c["completedExternalAuth"] = map[string]any{
				"authType":               "sign_in",
				"externalAuthProviderId": payload["externalAuthProviderId"],
				"externalAuthSessionId":  sessionID,
				"orgId":                  session["orgId"],
				"userId":                 session["userId"],
			}
			delete(c, "isAuthorizingExternallyForSessionId")
			delete(c, "pendingExternalAuthSession")
		})
		return
	}

	// Timed out.
	finished(func(c map[string]any) {
		c["authorizingExternallyErrorMessage"] = "External login timed out for session " + sessionID
		delete(c, "isAuthorizingExternallyForSessionId")
		delete(c, "pendingExternalAuthSession")
	})
}

// createExternalAuthSessionForInvite mirrors FOR_INVITE: resolve the invite's
// own host from the email token, create the session there, open the URL, and
// poll LOAD_INVITE / LOAD_DEVICE_GRANT until the provider verifies the user.
func (s *stateStore) createExternalAuthSessionForInvite(clientID string, payload map[string]any, client any, api apiPoster, done <-chan struct{}, onUpdate func()) error {
	c := s.clientSlice(clientID)
	c["startingExternalAuthSessionInvite"] = true
	delete(c, "pendingExternalAuthSession")
	delete(c, "startingExternalAuthSessionInviteError")
	delete(c, "completedExternalAuth")
	defer delete(c, "startingExternalAuthSessionInvite")

	fail := func(result map[string]any) error {
		c["startingExternalAuthSessionInviteError"] = result
		return &payloadError{payload: result}
	}

	emailToken := asString(payload["emailToken"])
	parts := strings.Split(emailToken, "_")
	if len(parts) < 3 || parts[2] == "" {
		invalid := &namedClientError{name: "InvalidInviteToken", message: "Invalid invite token"}
		c["startingExternalAuthSessionInviteError"] = failurePayload(invalid)
		return invalid
	}
	decoded, err := crypto.DecodeBase58(parts[2])
	if err != nil || len(decoded) == 0 {
		invalid := &namedClientError{name: "InvalidInviteToken", message: "Invalid invite token"}
		c["startingExternalAuthSessionInviteError"] = failurePayload(invalid)
		return invalid
	}
	hostURL := "https://" + string(decoded)

	sessionPayload := map[string]any{
		"authType":               payload["authType"],
		"authMethod":             payload["authMethod"],
		"provider":               payload["provider"],
		"orgId":                  payload["orgId"],
		"authObjectId":           payload["authObjectId"],
		"externalAuthProviderId": payload["externalAuthProviderId"],
	}
	res, err := postUnauthAt(api, s, hostURL, actionCreateExternalAuthSession, sessionPayload, client, []string{"hostAction"})
	if err != nil {
		return fail(failurePayload(err))
	}
	if asString(res["type"]) != "pendingExternalAuthSession" {
		return fail(res)
	}

	sessionID := asString(res["id"])
	authURL := asString(res["authUrl"])
	c["pendingExternalAuthSession"] = map[string]any{"id": sessionID, "authUrl": authURL}
	backgroundTask(func() {
		externalAuthOpenURL(authURL)
		s.waitForInviteExternalAuth(clientID, sessionID, payload, client, api, done, onUpdate)
	})
	return nil
}

// waitForInviteExternalAuth mirrors WAIT_FOR_INVITE_EXTERNAL_AUTH: poll the
// load action until the invite/device grant becomes readable.
func (s *stateStore) waitForInviteExternalAuth(clientID, sessionID string, payload map[string]any, client any, api apiPoster, done <-chan struct{}, onUpdate func()) {
	loadActionType := asString(payload["loadActionType"])
	flow := inviteFlow
	if loadActionType == actionLoadDeviceGrant {
		flow = deviceGrantFlow
	}
	loadPayload := map[string]any{
		"emailToken":      payload["emailToken"],
		"encryptionToken": payload["encryptionToken"],
	}

	start := func() {
		s.mu.Lock()
		c := s.clientSlice(clientID)
		c["isAuthorizingExternallyForSessionId"] = sessionID
		delete(c, "completedExternalAuth")
		delete(c, "authorizingExternallyErrorMessage")
		s.mu.Unlock()
	}
	start()

	finished := func(apply func(c map[string]any)) {
		s.mu.Lock()
		c := s.clientSlice(clientID)
		apply(c)
		s.mu.Unlock()
		if onUpdate != nil {
			onUpdate()
		}
	}

	for i := 0; i < externalAuthMaxPolls; i++ {
		if stopped(done) {
			return
		}
		var loadErr error
		func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			_, loadErr = s.loadKeyable(flow, clientID, loadPayload, client, api)
		}()

		s.mu.Lock()
		c := s.clientSlice(clientID)
		if asString(c["isAuthorizingExternallyForSessionId"]) != sessionID {
			s.mu.Unlock()
			return
		}
		if loadErr != nil {
			result := failurePayload(loadErr)
			if asString(result["type"]) == "requiresExternalAuthError" {
				s.mu.Unlock()
				time.Sleep(externalAuthPollInterval)
				continue
			}
			c["authorizingExternallyErrorMessage"] = resultMessage(result)
			delete(c, "isAuthorizingExternallyForSessionId")
			delete(c, "pendingExternalAuthSession")
			s.mu.Unlock()
			if onUpdate != nil {
				onUpdate()
			}
			return
		}

		keyable := asMap(c[flow.prefix])
		s.mu.Unlock()
		if keyable == nil {
			// load succeeded but left no keyable: treat as a generic failure
			finished(func(c map[string]any) {
				c["authorizingExternallyErrorMessage"] = "clientError"
				delete(c, "isAuthorizingExternallyForSessionId")
				delete(c, "pendingExternalAuthSession")
			})
			return
		}

		userID := asString(keyable[flow.targetField])
		sentByID := asString(keyable[flow.byUserField])
		finished(func(c map[string]any) {
			c["completedExternalAuth"] = map[string]any{
				"authType":               payload["authType"],
				"orgId":                  payload["orgId"],
				"externalAuthSessionId":  sessionID,
				"externalAuthProviderId": payload["externalAuthProviderId"],
				"userId":                 userID,
				"sentById":               sentByID,
			}
			delete(c, "isAuthorizingExternallyForSessionId")
			delete(c, "pendingExternalAuthSession")
		})
		return
	}

	finished(func(c map[string]any) {
		c["authorizingExternallyErrorMessage"] = "External login timed out for session " + sessionID
		delete(c, "isAuthorizingExternallyForSessionId")
		delete(c, "pendingExternalAuthSession")
	})
}
