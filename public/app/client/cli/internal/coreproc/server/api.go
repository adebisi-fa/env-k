package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// var so the e2e replay can point the core at the local community stack.
var defaultAPIHost = "api-v2.envkey.com"

// apiPoster is the remote API seam. Production uses apiClient; tests inject
// canned API responses.
type apiPoster interface {
	postAPIAction(store *stateStore, accountID string, actionType string, payload any, client any, loggableTypes []string, graphUpdatedAt any, extraMeta map[string]any) (map[string]any, error)
	postUnauthAction(store *stateStore, actionType string, payload any, client any, loggableTypes []string) (map[string]any, error)
}

// apiClient posts EnvKey API actions from the core process, mirroring
// core_process/src/lib/actions/index.ts + handler.ts auth meta construction.
type apiClient struct {
	http *http.Client
}

func newAPIClient() *apiClient {
	return &apiClient{http: &http.Client{Timeout: 2 * time.Minute}}
}

type apiError struct {
	Message string
	Code    int
	Body    map[string]any
}

func (e *apiError) Error() string {
	return e.Message
}

func (s *stateStore) signedAuthParams(accountID string) (map[string]any, error) {
	auth := s.lookupAuth(accountID)
	if auth == nil {
		return nil, errors.New("Action requires authentication.")
	}
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return nil, err
	}
	if asString(auth["type"]) == "clientCliAuth" {
		userID, orgID := asString(auth["userId"]), asString(auth["orgId"])
		signature, err := crypto.SignJsonDetachedTS([]string{userID, orgID}, privkey)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"type":      "cliAuthParams",
			"userId":    userID,
			"orgId":     orgID,
			"signature": signature,
		}, nil
	}
	token, userID, orgID, deviceID, _ := s.authIDs(accountID)
	if token == "" {
		return nil, errors.New("Action requires authentication.")
	}
	signature, err := crypto.SignJsonDetachedTS([]string{token, userID, orgID, deviceID}, privkey)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"type":      "tokenAuthParams",
		"token":     token,
		"userId":    userID,
		"orgId":     orgID,
		"deviceId":  deviceID,
		"signature": signature,
	}, nil
}

func (s *stateStore) hostURL(accountID string) string {
	_, _, _, _, host := s.authIDs(accountID)
	if host == "" {
		host = defaultAPIHost
	}
	return "https://" + host
}

// effectiveHostURL applies the dispatch's context.hostUrl override.
func (s *stateStore) effectiveHostURL(accountID string) string {
	if s.hostOverride != "" {
		return s.hostOverride
	}
	return s.hostURL(accountID)
}

// postAPIAction sends one API request with the TS meta shape. graphUpdatedAt
// is only included for graphAction requests (the API rejects stale graphs by
// comparing it).
func (a *apiClient) postAPIAction(
	store *stateStore,
	accountID string,
	actionType string,
	payload any,
	client any,
	loggableTypes []string,
	graphUpdatedAt any,
	extraMeta map[string]any,
) (map[string]any, error) {
	auth, err := store.signedAuthParams(accountID)
	if err != nil {
		return nil, err
	}
	meta := applyLoggableTypes(map[string]any{
		"auth":   auth,
		"client": client,
	}, loggableTypes)
	if graphUpdatedAt != nil {
		meta["graphUpdatedAt"] = graphUpdatedAt
	}
	for k, v := range extraMeta {
		meta[k] = v
	}
	return a.postActionRequest(store, accountID, actionType, payload, meta)
}

// postUnauthAction sends an unauthenticated API action (TS authenticated:
// undefined, e.g. CLOUD_BILLING_LOAD_PRODUCTS): same envelope, no auth meta.
func (a *apiClient) postUnauthAction(store *stateStore, actionType string, payload any, client any, loggableTypes []string) (map[string]any, error) {
	meta := applyLoggableTypes(map[string]any{"client": client}, loggableTypes)
	return a.postActionRequest(store, "", actionType, payload, meta)
}

func (a *apiClient) postActionRequest(store *stateStore, accountID, actionType string, payload any, meta map[string]any) (map[string]any, error) {
	return a.postActionRequestAt(store.effectiveHostURL(accountID), actionType, payload, meta)
}

// apiRetryDelays mirrors lib/actions/index.ts: each of 502/503/504 is retried
// twice, after 1.5s and 3s.
var apiRetryDelays = []time.Duration{1500 * time.Millisecond, 3 * time.Second}

// apiRetrySleep is a test seam: production sleeps, tests record the requested
// delays without waiting.
var apiRetrySleep = time.Sleep

func (a *apiClient) postActionRequestAt(hostURL, actionType string, payload any, meta map[string]any) (map[string]any, error) {
	body := map[string]any{
		"type":    actionType,
		"payload": payload,
		"meta":    meta,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	var res *http.Response
	var respBody []byte
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequest(http.MethodPost, hostURL+"/action", bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		res, err = a.http.Do(req)
		if err != nil {
			return nil, err
		}
		respBody, err = io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		if (res.StatusCode == http.StatusBadGateway ||
			res.StatusCode == http.StatusServiceUnavailable ||
			res.StatusCode == http.StatusGatewayTimeout) && attempt < len(apiRetryDelays) {
			apiRetrySleep(apiRetryDelays[attempt])
			continue
		}
		break
	}
	if res.StatusCode == http.StatusNotModified {
		return map[string]any{"type": "notModified", "status": json.Number("304")}, nil
	}
	parsed, err := decodeJSONMap(respBody)
	if err != nil {
		return nil, fmt.Errorf("API %s: invalid JSON response: %w", actionType, err)
	}
	if res.StatusCode >= 400 {
		msg := fmt.Sprintf("API %s failed with status %d", actionType, res.StatusCode)
		if e, ok := parsed["error"].(map[string]any); ok {
			if m, ok := e["message"].(string); ok && m != "" {
				msg = m
			}
		}
		return nil, &apiError{Message: msg, Code: res.StatusCode, Body: parsed}
	}
	return parsed, nil
}

// applyLoggableTypes copies the first four loggable types into the API meta.
func applyLoggableTypes(meta map[string]any, loggableTypes []string) map[string]any {
	for i, key := range []string{"loggableType", "loggableType2", "loggableType3", "loggableType4"} {
		if i < len(loggableTypes) && loggableTypes[i] != "" {
			meta[key] = loggableTypes[i]
		}
	}
	return meta
}

// hostActionPoster posts unauthenticated actions to an explicit host (the
// account's own server), used by CREATE_SESSION.
type hostActionPoster interface {
	postUnauthActionAtHost(store *stateStore, hostURL, actionType string, payload any, client any, loggableTypes []string) (map[string]any, error)
}

// postUnauthAt routes an unauthenticated action to hostURL when the poster
// supports explicit hosts (production), falling back to the default host
// (tests' canned posters).
func postUnauthAt(api apiPoster, store *stateStore, hostURL, actionType string, payload any, client any, loggableTypes []string) (map[string]any, error) {
	if hp, ok := api.(hostActionPoster); ok {
		return hp.postUnauthActionAtHost(store, hostURL, actionType, payload, client, loggableTypes)
	}
	return api.postUnauthAction(store, actionType, payload, client, loggableTypes)
}

// postUnauthActionAtHost is postUnauthAction pinned to an explicit host URL.
func (a *apiClient) postUnauthActionAtHost(store *stateStore, hostURL, actionType string, payload any, client any, loggableTypes []string) (map[string]any, error) {
	meta := applyLoggableTypes(map[string]any{"client": client}, loggableTypes)
	return a.postActionRequestAt(hostURL, actionType, payload, meta)
}

// postActionWithAuthAtHost posts an action to an explicit host with a custom
// auth object in meta (invite/device-grant/recovery load & accept).
func (a *apiClient) postActionWithAuthAtHost(store *stateStore, hostURL, actionType string, payload any, client any, auth map[string]any, loggableTypes []string, graphUpdatedAt any) (map[string]any, error) {
	meta := applyLoggableTypes(map[string]any{"client": client, "auth": auth}, loggableTypes)
	if graphUpdatedAt != nil {
		meta["graphUpdatedAt"] = graphUpdatedAt
	}
	return a.postActionRequestAt(hostURL, actionType, payload, meta)
}
