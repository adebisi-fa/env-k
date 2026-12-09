package server

// CREATE_ENVIRONMENT / CREATE_BLOCK / RBAC_CREATE_ENVIRONMENT_ROLE (task
// 7.3c): the api graph actions create the objects, then the success handlers
// initialize the new environments/locals with fresh config keys
// (COMMIT_ENVS {initEnvs:true}); RBAC_CREATE_ENVIRONMENT_ROLE runs the general
// initEnvironmentsIfNeeded sweep.

import (
	"errors"
)

const (
	actionCreateBlock           = "envkey/client/CREATE_BLOCK"
	actionCreateEnvironment     = "envkey/client/CREATE_ENVIRONMENT"
	actionCreateEnvironmentRole = "envkey/client/RBAC_CREATE_ENVIRONMENT_ROLE"
)

func (s *stateStore) latestByCreatedAt(accountID, objectType string) map[string]any {
	var latest map[string]any
	latestAt := int64(-1)
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj == nil || asString(obj["type"]) != objectType {
			continue
		}
		createdAt, _ := numberInt(obj["createdAt"])
		if createdAt >= latestAt {
			latest = obj
			latestAt = createdAt
		}
	}
	return latest
}

func (s *stateStore) environmentIDsFor(accountID, envParentID string) []string {
	var out []string
	for id, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "environment" && asString(obj["envParentId"]) == envParentID {
			out = append(out, id)
		}
	}
	return out
}

func toAnyStrings(in []string) []any {
	out := make([]any, len(in))
	for i, value := range in {
		out[i] = value
	}
	return out
}

// initEnvironmentsIfNeeded mirrors lib/envs/updates.ts: commit initEnvs for
// envs the current user can write and locals they can update that lack keys.
func (s *stateStore) initEnvironmentsIfNeeded(accountID, clientID string, client any, api apiPoster) error {
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return err
	}
	currentUserID := ""
	if auth := s.auth(accountID); auth != nil {
		currentUserID = asString(auth["userId"])
	}
	if currentUserID == "" {
		return errors.New("Action requires authentication")
	}

	var ids []string
	allUsers := append(graph.OrgUsers(), graph.CliUsers()...)
	for _, parent := range append(graph.Apps(), graph.Blocks()...) {
		for _, user := range allUsers {
			if graph.CanReadLocals(user.ID, parent.ID, user.ID) &&
				graph.CanUpdateLocals(currentUserID, parent.ID, user.ID) &&
				parent.LocalsUpdatedAtByUser[user.ID] == 0 {
				ids = append(ids, parent.ID+"|"+user.ID)
			}
		}
	}
	for _, env := range graph.Environments() {
		if env.EnvUpdatedAt == 0 && graph.EnvPermissions(currentUserID, env.ID)["write"] {
			ids = append(ids, env.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return s.commitEnvs(accountID, map[string]any{
		"pendingEnvironmentIds": toAnyStrings(ids),
		"initEnvs":              true,
	}, client, api)
}

// createBlockInitialized mirrors handlers/blocks.ts CREATE_BLOCK: create the
// block, then init its environments and the locals of every user the current
// user can update.
func (s *stateStore) createBlockInitialized(accountID, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	c := s.clientSlice(clientID)
	c["isCreatingBlock"] = true
	delete(c, "createBlockError")
	end := func() { delete(c, "isCreatingBlock") }
	fail := func(err error) (any, error) {
		c["createBlockError"] = clientError(err)
		end()
		return nil, err
	}

	if _, err := s.proxyGraphAction(accountID, "envkey/api/CREATE_BLOCK", payload, client, api,
		recordedActionSubset["envkey/api/CREATE_BLOCK"]); err != nil {
		return fail(err)
	}
	block := s.latestByCreatedAt(accountID, "block")
	if block == nil {
		return fail(errors.New("created block not found"))
	}
	blockID := asString(block["id"])
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return fail(err)
	}
	envIDs := s.environmentIDsFor(accountID, blockID)
	auth := s.auth(accountID)
	currentUserID := asString(auth["userId"])
	for _, user := range append(graph.OrgUsers(), graph.CliUsers()...) {
		if graph.CanUpdateLocals(currentUserID, blockID, user.ID) {
			envIDs = append(envIDs, blockID+"|"+user.ID)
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

// createEnvironmentInitialized mirrors handlers/envs.ts CREATE_ENVIRONMENT.
func (s *stateStore) createEnvironmentInitialized(accountID, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	c := s.clientSlice(clientID)
	envParentID := asString(payload["envParentId"])
	envRoleID := asString(payload["environmentRoleId"])
	creating := asMap(c["isCreatingEnvironment"])
	if creating == nil {
		creating = map[string]any{}
		c["isCreatingEnvironment"] = creating
	}
	byRole := asMap(creating[envParentID])
	if byRole == nil {
		byRole = map[string]any{}
		creating[envParentID] = byRole
	}
	byRole[envRoleID] = true
	delete(asMap(c["createEnvironmentErrors"]), envParentID) // best effort
	end := func() {
		delete(asMap(asMap(c["isCreatingEnvironment"])[envParentID]), envRoleID)
	}

	// The new environment has no users' keys yet, so the key-set diff is
	// empty; the wire body carries an empty config envelope.
	if _, err := s.proxyGraphAction(accountID, "envkey/api/CREATE_ENVIRONMENT", payload, client, api,
		recordedActionSubset["envkey/api/CREATE_ENVIRONMENT"]); err != nil {
		errs := asMap(c["createEnvironmentErrors"])
		if errs == nil {
			errs = map[string]any{}
			c["createEnvironmentErrors"] = errs
		}
		roleErrs := asMap(errs[envParentID])
		if roleErrs == nil {
			roleErrs = map[string]any{}
			errs[envParentID] = roleErrs
		}
		roleErrs[envRoleID] = clientError(err)
		end()
		return nil, err
	}
	environment := s.latestByCreatedAt(accountID, "environment")
	if environment == nil {
		end()
		return nil, errors.New("created environment not found")
	}
	if err := s.commitEnvs(accountID, map[string]any{
		"pendingEnvironmentIds": []any{asString(environment["id"])},
		"initEnvs":              true,
	}, client, api); err != nil {
		end()
		return nil, err
	}
	end()
	return nil, nil
}

// createEnvironmentRoleInitialized mirrors RBAC_CREATE_ENVIRONMENT_ROLE: the
// role may create default environments server-side, so run the general
// initEnvironmentsIfNeeded sweep afterwards.
func (s *stateStore) createEnvironmentRoleInitialized(accountID, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	c := s.clientSlice(clientID)
	c["isCreatingRbacEnvironmentRole"] = true
	delete(c, "createRbacEnvironmentRoleError")
	end := func() { delete(c, "isCreatingRbacEnvironmentRole") }
	fail := func(err error) (any, error) {
		c["createRbacEnvironmentRoleError"] = clientError(err)
		end()
		return nil, err
	}
	if _, err := s.proxyGraphAction(accountID, "envkey/api/RBAC_CREATE_ENVIRONMENT_ROLE", payload, client, api,
		recordedActionSubset["envkey/api/RBAC_CREATE_ENVIRONMENT_ROLE"]); err != nil {
		return fail(err)
	}
	if err := s.initEnvironmentsIfNeeded(accountID, clientID, client, api); err != nil {
		return fail(err)
	}
	end()
	return nil, nil
}
