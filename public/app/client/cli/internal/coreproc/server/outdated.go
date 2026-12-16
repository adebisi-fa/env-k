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

// refreshAfterOutdatedGraph refreshes the stale account view before the retry.
// Custom-auth flows (invite/device-grant/recovery accept) have no session to
// refresh, so they keep the original failure, matching TS's behavior when no
// refresh action is available.
func (s *stateStore) refreshAfterOutdatedGraph(accountID, clientID, actionType string, payload map[string]any, client any, api apiPoster) error {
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
		_, err := s.authenticateCLIKey(clientID, map[string]any{"cliKey": accountID}, client, api)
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
			needed := make(map[string]bool, len(parents))
			for id := range parents {
				needed[id] = true
			}
			if err := s.ensureEnvParentsFetched(accountID, needed, nil, false, client, api); err != nil {
				return err
			}
		}
	}
	return nil
}

// blobEnvParentIDs mirrors getBlobParamsEnvParentIds: the env-parent ids are
// the top-level keys of the payload's blobs map.
func blobEnvParentIDs(payload map[string]any) map[string]bool {
	out := map[string]bool{}
	for id := range asMap(payload["blobs"]) {
		out[id] = true
	}
	return out
}
