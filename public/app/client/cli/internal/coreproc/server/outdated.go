package server

// Recovery from the API's optimistic-concurrency rejection. handler.ts catches
// a 400 "client graph outdated", waits up to 200ms of jitter, refreshes the
// account's session (or re-authenticates a CLI key), then re-dispatches the
// root action. Without this, two devices/tabs editing an org make the slower
// one fail outright even though its view is only milliseconds stale.

import (
	"errors"
	"math/rand"
	"time"
)

// outdatedGraphRefreshMaxJitterMs mirrors
// OUTDATED_GRAPH_REFRESH_MAX_JITTER_MS. A var so tests can disable the wait.
var outdatedGraphRefreshMaxJitterMs = 200

func isOutdatedGraphError(err error) bool {
	var apiErr *apiError
	return errors.As(err, &apiErr) && apiErr.Code == 400 &&
		apiErr.Message == "client graph outdated"
}

// postAPI is the single graph-API call boundary for the whole core. It mirrors
// handler.ts: on a 400 "client graph outdated" it refreshes the session (or
// CLI-key auth), re-stamps the envelope's graphUpdatedAt, and re-posts this one
// action. Retrying at the call, not around the client action, preserves any
// earlier successful steps of a multi-call handler.
func postAPI(api apiPoster, store *stateStore, accountID, actionType string,
	payload any, client any, loggableTypes []string, graphUpdatedAt any,
	extraMeta map[string]any, noRetry ...bool) (map[string]any, error) {
	res, err := api.postAPIAction(store, accountID, actionType, payload, client,
		loggableTypes, graphUpdatedAt, extraMeta)
	if err == nil || !isOutdatedGraphError(err) || (len(noRetry) > 0 && noRetry[0]) {
		return res, err
	}
	if refreshErr := store.refreshAfterOutdatedGraph(accountID, actionType, payload, client, api); refreshErr != nil {
		return res, err
	}
	if store.logf != nil {
		store.logf("retrying %s after client graph outdated", actionType)
	}
	restampGraphUpdatedAt(payload, store.graphUpdatedAt(accountID))
	return api.postAPIAction(store, accountID, actionType, payload, client,
		loggableTypes, store.graphUpdatedAt(accountID), extraMeta)
}

// refreshAfterOutdatedGraph refreshes the stale account view before the retry.
// Custom-auth flows (invite/device-grant/recovery accept) never reach this:
// they post through postActionWithAuthAtHost, and TS has no session to refresh
// there either.
func (s *stateStore) refreshAfterOutdatedGraph(accountID, actionType string, payload any, client any, api apiPoster) error {
	auth := s.lookupAuth(accountID)
	if auth == nil {
		return errors.New("no account to refresh")
	}
	if max := outdatedGraphRefreshMaxJitterMs; max > 0 {
		// The dispatch lock is held here (handleAction holds it); this wait is
		// the TS jitter and only happens on the rare stale-graph conflict.
		time.Sleep(time.Duration(rand.Intn(max)) * time.Millisecond)
	}
	if asString(auth["type"]) == "clientCliAuth" {
		_, err := s.authenticateCLIKey("", map[string]any{"cliKey": accountID}, client, api)
		return err
	}
	refreshPayload := map[string]any{}
	switch actionType {
	case "envkey/api/UPDATE_ENVS", "envkey/api/REENCRYPT_ENVS":
		refreshPayload["skipWaitForReencryption"] = true
	}
	if _, err := s.refreshSession(accountID, refreshPayload, client, api); err != nil {
		return err
	}
	// handler.ts refetches the blobs' env parents after the refresh so the
	// retried UPDATE_ENVS/REENCRYPT_ENVS wraps against current env material.
	if actionType == "envkey/api/UPDATE_ENVS" || actionType == "envkey/api/REENCRYPT_ENVS" {
		if parents := blobEnvParentIDs(payload); len(parents) > 0 {
			if err := s.ensureEnvParentsFetched(accountID, parents, nil, false, client, api); err != nil {
				return err
			}
		}
	}
	return nil
}

// blobEnvParentIDs mirrors getBlobParamsEnvParentIds: the env-parent ids are
// the top-level keys of the payload's blobs map.
func blobEnvParentIDs(payload any) map[string]bool {
	out := map[string]bool{}
	for id := range asMap(asMap(payload)["blobs"]) {
		out[id] = true
	}
	return out
}

// restampGraphUpdatedAt rewrites the envelope's concurrency stamp in place.
// Bulk payloads carry one meta per sub-action, so every nested graphUpdatedAt
// (top-level payload fields and sub-action metas) moves together.
func restampGraphUpdatedAt(value any, at any) {
	switch v := value.(type) {
	case map[string]any:
		if _, ok := v["graphUpdatedAt"]; ok {
			if at == nil {
				delete(v, "graphUpdatedAt")
			} else {
				v["graphUpdatedAt"] = at
			}
		}
		for _, child := range v {
			restampGraphUpdatedAt(child, at)
		}
	case []any:
		for _, child := range v {
			restampGraphUpdatedAt(child, at)
		}
	}
}
