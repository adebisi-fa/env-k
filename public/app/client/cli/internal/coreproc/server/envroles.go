package server

// RBAC_UPDATE_ENVIRONMENT_ROLE (task 7.3c): a single apiRequestAction whose
// graphProposer (core/src/lib/graph/producers.ts getUpdateEnvironmentRoleProducer)
// edits the role, may create default environments for every app/block, edits
// app-role permissions, and soft-deletes local keys/servers when the role
// stops supporting them. The key-set diff runs with the default "all" scope,
// so permission upgrades wrap the newly readable config keys.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

const actionUpdateEnvironmentRole = "envkey/client/RBAC_UPDATE_ENVIRONMENT_ROLE"

func newUUID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	dst := make([]byte, 36)
	hex.Encode(dst[0:8], buf[0:4])
	dst[8] = '-'
	hex.Encode(dst[9:13], buf[4:6])
	dst[13] = '-'
	hex.Encode(dst[14:18], buf[6:8])
	dst[18] = '-'
	hex.Encode(dst[19:23], buf[8:10])
	dst[23] = '-'
	hex.Encode(dst[24:36], buf[10:16])
	return string(dst)
}

func sortedStrings(in []any) []string {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		out = append(out, asString(raw))
	}
	sort.Strings(out)
	return out
}

// proposeUpdateEnvironmentRole applies the TS producer to a raw graph clone.
func (s *stateStore) proposeUpdateEnvironmentRole(raw map[string]any, payload map[string]any, now int64) error {
	roleID := asString(payload["id"])
	role := asMap(raw[roleID])
	if role == nil || asString(role["type"]) != "environmentRole" {
		return errors.New("environment role not found")
	}

	updated := map[string]any{}
	for key, value := range role {
		updated[key] = value
	}
	for _, key := range []string{
		"name", "description", "hasLocalKeys", "hasServers",
		"defaultAllApps", "defaultAllBlocks", "settings",
	} {
		if value, ok := payload[key]; ok && value != nil {
			updated[key] = value
		}
	}
	updated["updatedAt"] = now
	raw[roleID] = updated

	wasDefault, _ := role["isDefault"].(bool)
	defaultAllApps, _ := role["defaultAllApps"].(bool)
	paramsDefaultAllApps, paramsHasApps := payload["defaultAllApps"].(bool)
	defaultAllBlocks, _ := role["defaultAllBlocks"].(bool)
	paramsDefaultAllBlocks, paramsHasBlocks := payload["defaultAllBlocks"].(bool)

	createDefaultEnv := func(parentID string) {
		for _, rawEnv := range s.envsByParentRaw(raw, parentID) {
			if asString(asMap(rawEnv)["environmentRoleId"]) == roleID {
				return
			}
		}
		id := newUUID()
		raw[id] = map[string]any{
			"type": "environment", "id": id, "envParentId": parentID,
			"environmentRoleId": roleID, "envUpdatedAt": now, "isSub": false,
			"settings": map[string]any{}, "createdAt": now, "updatedAt": now,
		}
	}

	if !wasDefault && !defaultAllApps && paramsHasApps && paramsDefaultAllApps {
		for id, rawObj := range raw {
			if obj := asMap(rawObj); obj != nil && asString(obj["type"]) == "app" {
				createDefaultEnv(id)
			}
		}
	}
	if !wasDefault && !defaultAllBlocks && paramsHasBlocks && paramsDefaultAllBlocks {
		for id, rawObj := range raw {
			if obj := asMap(rawObj); obj != nil && asString(obj["type"]) == "block" {
				createDefaultEnv(id)
			}
		}
	}

	if appRolesRaw := asMap(payload["appRoleEnvironmentRoles"]); appRolesRaw != nil {
		for appRoleID, permsRaw := range appRolesRaw {
			appRole := asMap(raw[appRoleID])
			if appRole == nil || truthy(appRole["hasFullEnvironmentPermissions"]) {
				continue
			}
			relationID := appRoleID + "|" + roleID
			relation := asMap(raw[relationID])
			if relation == nil {
				continue // the API creates missing relations; nothing to diff
			}
			updatedPerms := asSlice(permsRaw)
			existing := asSlice(relation["permissions"])
			if strings.Join(sortedStrings(existing), "\x00") == strings.Join(sortedStrings(updatedPerms), "\x00") {
				continue
			}
			next := map[string]any{}
			for key, value := range relation {
				next[key] = value
			}
			next["permissions"] = updatedPerms
			next["updatedAt"] = now
			raw[relationID] = next
		}
	}

	deleteByType := func(objectType string, enabled bool, paramKey string) {
		nextEnabled, ok := payload[paramKey].(bool)
		if !enabled || !ok || nextEnabled {
			return
		}
		for id, rawObj := range raw {
			obj := asMap(rawObj)
			if obj == nil || asString(obj["type"]) != objectType {
				continue
			}
			env := asMap(raw[asString(obj["environmentId"])])
			if env == nil || asString(env["environmentRoleId"]) != roleID {
				continue
			}
			obj["deletedAt"] = now
			raw[id] = obj
		}
	}
	hasLocalKeys, _ := role["hasLocalKeys"].(bool)
	hasServers, _ := role["hasServers"].(bool)
	deleteByType("localKey", hasLocalKeys, "hasLocalKeys")
	deleteByType("server", hasServers, "hasServers")
	return nil
}

func (s *stateStore) envsByParentRaw(raw map[string]any, parentID string) []any {
	var out []any
	for _, rawObj := range raw {
		obj := asMap(rawObj)
		if obj != nil && asString(obj["type"]) == "environment" && asString(obj["envParentId"]) == parentID {
			out = append(out, rawObj)
		}
	}
	return out
}

// updateEnvironmentRole mirrors the api action: propose, diff, wrap, POST.
func (s *stateStore) updateEnvironmentRole(accountID, clientID string, payload map[string]any, client any, api apiPoster, now int64) error {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return errors.New("Action requires authentication")
	}
	roleID := asString(payload["id"])
	if roleID == "" {
		return errors.New("invalid RBAC_UPDATE_ENVIRONMENT_ROLE payload")
	}
	// updateObjectProducers: isUpdating/updateErrors keyed by id.
	c := s.clientSlice(clientID)
	status := asMap(c["isUpdating"])
	if status == nil {
		status = map[string]any{}
		c["isUpdating"] = status
	}
	status[roleID] = true
	if errs := asMap(c["updateErrors"]); errs != nil {
		delete(errs, roleID)
	}
	end := func() {
		delete(asMap(c["isUpdating"]), roleID)
	}
	fail := func(err error) error {
		errs := asMap(c["updateErrors"])
		if errs == nil {
			errs = map[string]any{}
			c["updateErrors"] = errs
		}
		errs[roleID] = map[string]any{
			"payload": payload,
			"error":   clientError(err),
		}
		end()
		return err
	}

	current, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return fail(err)
	}
	cloned, err := deepCopyJSON(s.graph(accountID))
	if err != nil {
		return fail(err)
	}
	raw := asMap(cloned)
	if err := s.proposeUpdateEnvironmentRole(raw, payload, now); err != nil {
		return fail(err)
	}
	proposed, err := graphForAuthz(raw)
	if err != nil {
		return fail(err)
	}

	toSet := coreproc.KeySetDifference(
		proposed.CurrentEncryptedKeys(coreproc.OrgAccessScope{}, now, true),
		current.CurrentEncryptedKeys(coreproc.OrgAccessScope{}, now, true),
	)
	envs, changesets := coreproc.RequiredEnvsForKeySet(proposed, toSet)
	if err := s.ensureEnvParentsFetched(accountID, envs, changesets, true, client, api); err != nil {
		return fail(err)
	}
	envParams, err := s.encryptedKeyParamsForKeySet(accountID, s.graph(accountID), proposed, toSet)
	if err != nil {
		return fail(err)
	}
	requestPayload := map[string]any{}
	for key, value := range payload {
		requestPayload[key] = value
	}
	for key, value := range envParams {
		requestPayload[key] = value
	}

	graphUpdatedAt := s.graphUpdatedAt(accountID)
	res, err := api.postAPIAction(s, accountID, "envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE",
		requestPayload, client, []string{"orgAction"}, graphUpdatedAt, nil)
	if err != nil {
		return fail(err)
	}
	if graph, ok := res["graph"].(map[string]any); ok {
		acct["graph"] = graph
		acct["graphUpdatedAt"] = res["graphUpdatedAt"]
		s.clearOrphanedEnvUpdates(accountID)
	} else if diffsRaw, ok := res["diffs"]; ok {
		patched, err := applyGraphPatch(acct["graph"], diffsRaw)
		if err != nil {
			return fail(err)
		}
		acct["graph"] = patched
		acct["graphUpdatedAt"] = res["graphUpdatedAt"]
		s.clearOrphanedEnvUpdates(accountID)
	}
	end()
	return nil
}
