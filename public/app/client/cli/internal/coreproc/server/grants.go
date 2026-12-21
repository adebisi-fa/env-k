package server

// Bulk grant actions (task 7.3b): GRANT_APPS_ACCESS, CONNECT_BLOCKS,
// CREATE_GROUP_MEMBERSHIPS, UPDATE_USER_ROLES. handler.ts's bulkApiDispatcher
// runs each sub-action's local graphProposer to compute the key-set diff,
// wraps the newly granted config keys, and POSTs one
// envkey/api/BULK_GRAPH_ACTION carrying per-sub-action payloads enriched with
// EnvParams.

import (
	"errors"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

const (
	actionGrantAppsAccess        = "envkey/client/GRANT_APPS_ACCESS"
	actionConnectBlocks          = "envkey/client/CONNECT_BLOCKS"
	actionCreateGroupMemberships = "envkey/client/CREATE_GROUP_MEMBERSHIPS"
	actionUpdateUserRoles        = "envkey/client/UPDATE_USER_ROLES"
)

type bulkSubAction struct {
	actionType string
	payload    map[string]any
	proposed   coreproc.Graph
	scope      coreproc.OrgAccessScope
}

func pickDefined(source map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, key := range keys {
		if value, ok := source[key]; ok && value != nil {
			out[key] = value
		}
	}
	return out
}

func joinNonEmpty(sep string, values ...string) string {
	var parts []string
	for _, v := range values {
		if v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, sep)
}

// proposedGraph clones the account graph and lets mutate edit the raw shape,
// mirroring the TS immer graphProposer.
func (s *stateStore) proposedGraph(accountID string, mutate func(raw map[string]any)) (coreproc.Graph, error) {
	cloned, err := deepCopyJSON(s.graph(accountID))
	if err != nil {
		return nil, err
	}
	raw := asMap(cloned)
	mutate(raw)
	return graphForAuthz(raw)
}

// appIDsScope is {envParentIds: app + connected blocks}.
func (s *stateStore) appIDsScope(accountID, appID string) coreproc.ScopeSet {
	ids := []string{appID}
	graph, err := graphForAuthz(s.graph(accountID))
	if err == nil {
		for _, block := range graph.ConnectedBlocksForApp(appID) {
			ids = append(ids, block.ID)
		}
	}
	return coreproc.NewIDsScope(ids...)
}

func (s *stateStore) bulkSubAction(accountID, uiAction string, item map[string]any, now int64) (bulkSubAction, error) {
	switch uiAction {
	case actionGrantAppsAccess:
		appID, appGroupID := asString(item["appId"]), asString(item["appGroupId"])
		userID, userGroupID := asString(item["userId"]), asString(item["userGroupId"])
		appRoleID := asString(item["appRoleId"])
		id := joinNonEmpty("|", appID, appGroupID, userID, userGroupID)

		objectType, actionType := "", ""
		switch {
		case appID != "" && userID != "":
			objectType, actionType = "appUserGrant", "envkey/api/GRANT_APP_ACCESS"
		case appID != "" && userGroupID != "":
			objectType, actionType = "appUserGroup", "envkey/api/CREATE_APP_USER_GROUP"
		case appGroupID != "" && userID != "":
			objectType, actionType = "appGroupUser", "envkey/api/CREATE_APP_GROUP_USER"
		case appGroupID != "" && userGroupID != "":
			objectType, actionType = "appGroupUserGroup", "envkey/api/CREATE_APP_GROUP_USER_GROUP"
		default:
			return bulkSubAction{}, errors.New("invalid GRANT_APPS_ACCESS payload")
		}
		proposed, err := s.proposedGraph(accountID, func(raw map[string]any) {
			obj := map[string]any{
				"type": objectType, "id": id, "appRoleId": appRoleID,
				"createdAt": now, "updatedAt": now,
			}
			for _, key := range []string{"appId", "appGroupId", "userId", "userGroupId"} {
				if value, ok := item[key]; ok && value != nil {
					obj[key] = value
				}
			}
			raw[id] = obj
		})
		if err != nil {
			return bulkSubAction{}, err
		}
		graph, err := graphForAuthz(s.graph(accountID))
		if err != nil {
			return bulkSubAction{}, err
		}
		var scope coreproc.OrgAccessScope
		switch objectType {
		case "appUserGrant":
			scope = coreproc.OrgAccessScope{
				EnvParentIDs:     s.appIDsScope(accountID, appID),
				UserIDs:          coreproc.NewIDsScope(userID),
				EnvironmentIDs:   coreproc.AllScope(),
				KeyableParentIDs: coreproc.AllScope(),
			}
		case "appUserGroup":
			scope = coreproc.MergeScopes(
				graph.OrgAccessScopeForGroupMembers(userGroupID, false),
				coreproc.OrgAccessScope{EnvParentIDs: s.appIDsScope(accountID, appID)},
			)
		case "appGroupUser":
			scope = coreproc.MergeScopes(
				graph.OrgAccessScopeForGroupMembers(appGroupID, true),
				coreproc.OrgAccessScope{UserIDs: coreproc.NewIDsScope(userID)},
			)
		case "appGroupUserGroup":
			scope = coreproc.MergeScopes(
				graph.OrgAccessScopeForGroupMembers(appGroupID, true),
				graph.OrgAccessScopeForGroupMembers(userGroupID, false),
			)
		}
		return bulkSubAction{
			actionType: actionType,
			payload:    pickDefined(item, "appId", "appGroupId", "userId", "userGroupId", "appRoleId", "importId"),
			proposed:   proposed,
			scope:      scope,
		}, nil

	case actionConnectBlocks:
		appID, appGroupID := asString(item["appId"]), asString(item["appGroupId"])
		blockID, blockGroupID := asString(item["blockId"]), asString(item["blockGroupId"])
		id := joinNonEmpty("|", appID, appGroupID, blockID, blockGroupID)

		objectType, actionType := "", ""
		switch {
		case appID != "" && blockID != "":
			objectType, actionType = "appBlock", "envkey/api/CONNECT_BLOCK"
		case appID != "" && blockGroupID != "":
			objectType, actionType = "appBlockGroup", "envkey/api/CREATE_APP_BLOCK_GROUP"
		case appGroupID != "" && blockID != "":
			objectType, actionType = "appGroupBlock", "envkey/api/CREATE_APP_GROUP_BLOCK"
		case appGroupID != "" && blockGroupID != "":
			objectType, actionType = "appGroupBlockGroup", "envkey/api/CREATE_APP_GROUP_BLOCK_GROUP"
		default:
			return bulkSubAction{}, errors.New("invalid CONNECT_BLOCKS payload")
		}
		proposed, err := s.proposedGraph(accountID, func(raw map[string]any) {
			obj := map[string]any{
				"type": objectType, "id": id, "createdAt": now, "updatedAt": now,
			}
			for _, key := range []string{"appId", "appGroupId", "blockId", "blockGroupId", "orderIndex"} {
				if value, ok := item[key]; ok && value != nil {
					obj[key] = value
				}
			}
			raw[id] = obj
		})
		if err != nil {
			return bulkSubAction{}, err
		}
		graph, err := graphForAuthz(s.graph(accountID))
		if err != nil {
			return bulkSubAction{}, err
		}
		var scope coreproc.OrgAccessScope
		all := coreproc.AllScope()
		switch objectType {
		case "appBlock":
			scope = coreproc.OrgAccessScope{
				EnvParentIDs:     coreproc.NewIDsScope(appID, blockID),
				UserIDs:          all,
				KeyableParentIDs: all,
			}
		case "appBlockGroup":
			scope = coreproc.MergeScopes(
				graph.OrgAccessScopeForGroupMembers(blockGroupID, false),
				coreproc.OrgAccessScope{UserIDs: all, KeyableParentIDs: all, EnvParentIDs: coreproc.NewIDsScope(appID)},
			)
		case "appGroupBlock":
			scope = coreproc.MergeScopes(
				graph.OrgAccessScopeForGroupMembers(appGroupID, false),
				coreproc.OrgAccessScope{UserIDs: all, KeyableParentIDs: all, EnvParentIDs: coreproc.NewIDsScope(blockID)},
			)
		case "appGroupBlockGroup":
			scope = coreproc.MergeScopes(
				graph.OrgAccessScopeForGroupMembers(appGroupID, false),
				graph.OrgAccessScopeForGroupMembers(blockGroupID, false),
				coreproc.OrgAccessScope{UserIDs: all, KeyableParentIDs: all},
			)
		}
		return bulkSubAction{
			actionType: actionType,
			payload:    pickDefined(item, "appId", "appGroupId", "blockId", "blockGroupId", "orderIndex"),
			proposed:   proposed,
			scope:      scope,
		}, nil

	case actionCreateGroupMemberships:
		groupID, objectID := asString(item["groupId"]), asString(item["objectId"])
		if groupID == "" || objectID == "" {
			return bulkSubAction{}, errors.New("invalid CREATE_GROUP_MEMBERSHIPS payload")
		}
		id := groupID + "|" + objectID
		proposed, err := s.proposedGraph(accountID, func(raw map[string]any) {
			obj := map[string]any{
				"type": "groupMembership", "id": id, "groupId": groupID,
				"objectId": objectID, "createdAt": now, "updatedAt": now,
			}
			group := asMap(raw[groupID])
			if group != nil && asString(group["objectType"]) == "block" {
				obj["orderIndex"] = now
			}
			raw[id] = obj
		})
		if err != nil {
			return bulkSubAction{}, err
		}
		graph, err := graphForAuthz(s.graph(accountID))
		if err != nil {
			return bulkSubAction{}, err
		}
		return bulkSubAction{
			actionType: "envkey/api/CREATE_GROUP_MEMBERSHIP",
			payload:    pickDefined(item, "groupId", "objectId", "orderIndex"),
			proposed:   proposed,
			scope:      graph.OrgAccessScopeForGroupMembership(groupID, objectID),
		}, nil

	case actionUpdateUserRoles:
		userID, orgRoleID := asString(item["id"]), asString(item["orgRoleId"])
		if userID == "" || orgRoleID == "" {
			return bulkSubAction{}, errors.New("invalid UPDATE_USER_ROLES payload")
		}
		proposed, err := s.proposedGraph(accountID, func(raw map[string]any) {
			if user := asMap(raw[userID]); user != nil {
				user["orgRoleId"] = orgRoleID
			}
		})
		if err != nil {
			return bulkSubAction{}, err
		}
		return bulkSubAction{
			actionType: "envkey/api/UPDATE_USER_ROLE",
			payload:    pickDefined(item, "id", "orgRoleId"),
			proposed:   proposed,
			scope: coreproc.OrgAccessScope{
				UserIDs:          coreproc.NewIDsScope(userID),
				EnvParentIDs:     coreproc.AllScope(),
				KeyableParentIDs: coreproc.AllScope(),
			},
		}, nil
	}
	return bulkSubAction{}, errors.New("unsupported bulk grant action " + uiAction)
}

func (s *stateStore) envsNeedFetch(accountID, parentID string) bool {
	acct := s.accountStates[accountID]
	parent := asMap(s.graph(accountID)[parentID])
	if acct == nil || parent == nil {
		return false
	}
	updatedAt, ok := numberInt(parent["envsOrLocalsUpdatedAt"])
	if !ok || updatedAt == 0 {
		return false
	}
	fetchedAt, ok := numberInt(asMap(acct["envsFetchedAt"])[parentID])
	return !ok || fetchedAt == 0 || updatedAt > fetchedAt
}

func (s *stateStore) changesetsNeedFetch(accountID, parentID string) bool {
	acct := s.accountStates[accountID]
	parent := asMap(s.graph(accountID)[parentID])
	if acct == nil || parent == nil {
		return false
	}
	updatedAt, ok := numberInt(parent["envsOrLocalsUpdatedAt"])
	if !ok || updatedAt == 0 {
		return false
	}
	fetchedAt, ok := numberInt(asMap(acct["changesetsFetchedAt"])[parentID])
	return !ok || fetchedAt == 0 || updatedAt > fetchedAt
}

// ensureEnvParentsFetched mirrors fetchRequiredEnvs: fetch only the env and/or
// changeset keys that are required and stale, with keysOnly matching the TS
// graph-action prepass.
func (s *stateStore) ensureEnvParentsFetched(accountID string, envs, changesets map[string]bool, keysOnly bool, client any, api apiPoster) error {
	parents := map[string]bool{}
	for parentID := range envs {
		parents[parentID] = true
	}
	for parentID := range changesets {
		parents[parentID] = true
	}
	byParent := map[string]any{}
	for parentID := range parents {
		entry := map[string]any{}
		if envs[parentID] && s.envsNeedFetch(accountID, parentID) {
			entry["envs"] = true
		}
		if changesets[parentID] && s.changesetsNeedFetch(accountID, parentID) {
			entry["changesets"] = true
		}
		if len(entry) > 0 {
			byParent[parentID] = entry
		}
	}
	if len(byParent) == 0 {
		return nil
	}
	payload := map[string]any{"byEnvParentId": byParent}
	if keysOnly {
		payload["keysOnly"] = true
	}
	_, err := s.fetchEnvs(accountID, payload, client, api)
	return err
}

// bulkGrant mirrors handler.ts's bulkApiDispatcher flow for the grant actions.
func (s *stateStore) bulkGrant(accountID, uiAction string, items []any, client any, api apiPoster) (map[string]any, error) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return nil, errors.New("Action requires authentication")
	}
	if _, err := s.accountPrivkey(accountID); err != nil {
		return nil, err
	}
	currentGraph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return nil, err
	}
	now := nowMillis()

	type diffedSub struct {
		sub   bulkSubAction
		toSet map[string]any
	}
	var diffs []diffedSub
	requiredEnvs := map[string]bool{}
	requiredChangesets := map[string]bool{}

	for _, raw := range items {
		item := asMap(raw)
		if item == nil {
			return nil, errors.New("invalid bulk payload item")
		}
		sub, err := s.bulkSubAction(accountID, uiAction, item, now)
		if err != nil {
			return nil, err
		}
		toSet := coreproc.KeySetDifference(
			sub.proposed.CurrentEncryptedKeys(sub.scope, now, true),
			currentGraph.CurrentEncryptedKeys(sub.scope, now, true),
		)
		envs, changesets := coreproc.RequiredEnvsForKeySet(sub.proposed, toSet)
		for parentID := range envs {
			requiredEnvs[parentID] = true
		}
		for parentID := range changesets {
			requiredChangesets[parentID] = true
		}
		diffs = append(diffs, diffedSub{sub: sub, toSet: toSet})
	}

	if err := s.ensureEnvParentsFetched(accountID, requiredEnvs, requiredChangesets, true, client, api); err != nil {
		return nil, err
	}

	apiPayload := make([]any, 0, len(diffs))
	graphUpdatedAt := s.graphUpdatedAt(accountID)
	for _, d := range diffs {
		envParams, err := s.encryptedKeyParamsForKeySet(accountID, s.graph(accountID), d.sub.proposed, d.toSet)
		if err != nil {
			return nil, err
		}
		merged := map[string]any{}
		for key, value := range d.sub.payload {
			merged[key] = value
		}
		for key, value := range envParams {
			merged[key] = value
		}
		apiPayload = append(apiPayload, map[string]any{
			"type":    d.sub.actionType,
			"payload": merged,
			"meta": map[string]any{
				"loggableType":   "orgAction",
				"graphUpdatedAt": graphUpdatedAt,
			},
		})
	}

	if len(apiPayload) == 0 {
		return nil, errors.New("bulk action produced no sub-actions")
	}
	res, err := postAPI(api, s, accountID, "envkey/api/BULK_GRAPH_ACTION", apiPayload,
		client, []string{""}, graphUpdatedAt, nil)
	if err != nil {
		return nil, err
	}

	// BulkGraphAction is graphAction: the response replaces or patches the
	// graph exactly like the tier-A proxy.
	if graph, ok := res["graph"].(map[string]any); ok {
		acct["graph"] = graph
		acct["graphUpdatedAt"] = res["graphUpdatedAt"]
		s.clearOrphanedEnvUpdates(accountID)
	} else if diffsRaw, ok := res["diffs"]; ok {
		patched, err := applyGraphPatch(acct["graph"], diffsRaw)
		if err != nil {
			return nil, err
		}
		acct["graph"] = patched
		acct["graphUpdatedAt"] = res["graphUpdatedAt"]
		s.clearOrphanedEnvUpdates(accountID)
	}
	// The grant exposes env parents that were not readable before; load their
	// envs now, like the TS bulk dispatcher's post-grant fetch.
	if uiAction == actionConnectBlocks {
		byParent := map[string]any{}
		for _, raw := range items {
			if blockID := asString(asMap(raw)["blockId"]); blockID != "" {
				byParent[blockID] = map[string]any{"envs": true}
			}
		}
		if len(byParent) > 0 {
			if _, err := s.fetchEnvs(accountID, map[string]any{
				"byEnvParentId": byParent,
				"forceFull":     true,
			}, client, api); err != nil {
				return nil, err
			}
		}
	}
	return res, nil
}
