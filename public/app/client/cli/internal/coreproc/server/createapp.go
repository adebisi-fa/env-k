package server

// CREATE_APP (handlers/apps.ts:31): proxy the graph action, write the
// optional <path>/.envkey config, then initialize the new app's environments
// and the locals of every user the current user can update
// (COMMIT_ENVS {initEnvs:true}).

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
)

const actionCreateApp = "envkey/client/CREATE_APP"

func (s *stateStore) createAppInitialized(accountID, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	c := s.clientSlice(clientID)
	c["isCreatingApp"] = true
	delete(c, "createAppError")
	end := func() { delete(c, "isCreatingApp") }
	fail := func(err error) (any, error) {
		c["createAppError"] = failurePayload(err)
		end()
		return nil, err
	}

	auth := s.lookupAuth(accountID)
	if auth == nil {
		return fail(errors.New("Action requires authentication"))
	}
	if _, hasToken := auth["token"]; hasToken && asString(auth["token"]) == "" {
		return fail(errors.New("Action requires authentication"))
	}

	// The TS omits `path` from the API payload (it is a local .envkey write).
	apiPayload := map[string]any{}
	for key, value := range payload {
		if key != "path" {
			apiPayload[key] = value
		}
	}
	if _, err := s.proxyGraphAction(accountID, "envkey/api/CREATE_APP", apiPayload, client, api,
		recordedActionSubset["envkey/api/CREATE_APP"]); err != nil {
		return fail(err)
	}
	app := s.latestByCreatedAt(accountID, "app")
	if app == nil {
		return fail(errors.New("created app not found"))
	}
	appID := asString(app["id"])

	if dir := asString(payload["path"]); dir != "" {
		raw, err := json.Marshal(map[string]any{"orgId": asString(auth["orgId"]), "appId": appID})
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, ".envkey"), raw, 0o644)
		}
		if err != nil {
			// TS logs and continues: the app exists even if the config write fails.
			log.Printf("couldn't create new app .envkey config file at %s: %v", dir, err)
		}
	}

	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return fail(err)
	}
	envIDs := s.environmentIDsFor(accountID, appID)
	currentUserID := asString(auth["userId"])
	for _, user := range append(graph.OrgUsers(), graph.CliUsers()...) {
		if graph.CanUpdateLocals(currentUserID, appID, user.ID) {
			envIDs = append(envIDs, appID+"|"+user.ID)
		}
	}
	if len(envIDs) > 0 {
		if err := s.commitEnvs(accountID, map[string]any{
			"pendingEnvironmentIds": toAnyStrings(envIDs),
			"initEnvs":              true,
		}, client, api); err != nil {
			return fail(err)
		}
	}
	end()
	return nil, nil
}
