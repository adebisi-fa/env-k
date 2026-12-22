package server

// IMPORT_ORG (task 7.3d): import a decrypted OrgArchiveV1 into the current org.
// Mirrors core_process handlers/org_import_export.ts: start/finish markers, org
// settings, apps, blocks, connections, custom environment roles, base/sub
// environments, users (invites), CLI users, app grants, servers/local keys
// (regenerated), then per-environment value import + commit. Idempotent via
// importId (existing graph objects) and duplicate-email reuse.

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const (
	actionImportOrg         = "envkey/client/IMPORT_ORG"
	actionStartedOrgImport  = "envkey/api/STARTED_ORG_IMPORT"
	actionFinishedOrgImport = "envkey/api/FINISHED_ORG_IMPORT"
)

const importEnvBatchSize = 10

// syncDefaultEnvironmentRoleSettings applies archive settings to mapped
// default environment roles when they differ.
func (s *stateStore) syncDefaultEnvironmentRoleSettings(accountID string, archiveRoles []map[string]any, idMap map[string]string, client any, api apiPoster) error {
	graph := s.graph(accountID)
	for _, archiveRole := range archiveRoles {
		targetID := idMap[asString(archiveRole["id"])]
		if targetID == "" {
			continue
		}
		target := asMap(graph[targetID])
		if target == nil {
			continue
		}
		settings := archiveRole["settings"]
		if settings == nil || jsonEqual(target["settings"], settings) {
			continue
		}
		if err := s.importProxy(accountID, "envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE_SETTINGS",
			map[string]any{"id": targetID, "settings": settings}, client, api); err != nil {
			return err
		}
	}
	return nil
}

// importExceedsMaxUsers mirrors the license guard before an import.
func importExceedsMaxUsers(graph, archive map[string]any, importOrgUsers, importCliUsers bool, orgSel, cliSel map[string]bool, isV1UpgradeIntoExistingOrg bool) bool {
	if isV1UpgradeIntoExistingOrg {
		return false
	}
	maxUsers := int64(-1)
	for _, raw := range graph {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "license" {
			if n, ok := numberInt(obj["maxUsers"]); ok {
				maxUsers = n
			}
			break
		}
	}
	if maxUsers <= 0 {
		return false
	}
	active := int64(0)
	for _, raw := range graph {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "org" {
			if n, ok := numberInt(obj["activeUserOrInviteCount"]); ok {
				active = n
			}
			break
		}
	}
	count := func(listKey string, importFlag bool, sel map[string]bool) int64 {
		var total int64
		for _, obj := range archiveList(archive, listKey) {
			if selectedByImport(importFlag, sel, asString(obj["id"])) {
				total++
			}
		}
		return total
	}
	return active+
		count("orgUsers", importOrgUsers, orgSel)+
		count("cliUsers", importCliUsers, cliSel) > maxUsers
}

func archiveList(archive map[string]any, key string) []map[string]any {
	var out []map[string]any
	for _, raw := range asSlice(archive[key]) {
		if obj := asMap(raw); obj != nil {
			out = append(out, obj)
		}
	}
	return out
}

// selectedByImport mirrors the TS id sets: a false import flag selects none;
// otherwise an absent id list selects all.
func selectedByImport(importFlag bool, selection map[string]bool, id string) bool {
	if !importFlag {
		return false
	}
	return selection == nil || selection[id]
}

func stringSet(raw any) map[string]bool {
	if raw == nil {
		return nil
	}
	set := map[string]bool{}
	for _, id := range asSlice(raw) {
		if s := asString(id); s != "" {
			set[s] = true
		}
	}
	return set
}

func (s *stateStore) objectsByType(accountID, objectType string) []map[string]any {
	var out []map[string]any
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == objectType && !jsTruthy(obj["deletedAt"]) {
			out = append(out, obj)
		}
	}
	return out
}

func (s *stateStore) importProxy(accountID string, actionType string, payload map[string]any, client any, api apiPoster) error {
	spec, ok := recordedActionSubset[actionType]
	if !ok {
		return errors.New("unregistered import action " + actionType)
	}
	_, err := s.proxyGraphAction(accountID, actionType, payload, client, api, spec)
	if err != nil {
		return fmt.Errorf("%s: %w", actionType, err)
	}
	return nil
}

// importOrg runs the phase machine. Hard failures abort and set importOrgError;
// per-server/local-key failures are collected and returned.
//
// ponytail: the dispatch lock is held across the whole import (all API calls),
// matching how every proxy action runs under store.mu. The TS core interleaves
// waits; here a long import blocks /state until it finishes. Upgrade path:
// run phases outside the lock with a dedicated import mutex and atomic state
// snapshots if import latency becomes a UI problem.
func (s *stateStore) importOrg(accountID, clientID string, payload map[string]any, client any, api apiPoster) (map[string]any, error) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return nil, errors.New("Action requires authentication")
	}
	archive := asMap(acct["filteredOrgArchive"])
	unfiltered := asMap(acct["unfilteredOrgArchive"])
	if archive == nil || unfiltered == nil {
		return nil, errors.New("Archive not loaded")
	}
	auth := s.lookupAuth(accountID)
	if auth == nil || asString(auth["token"]) == "" {
		return nil, errors.New("Action requires authentication")
	}

	// Same-org guard.
	org := map[string]any{}
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "org" {
			org = obj
			break
		}
	}
	archiveOrg := asMap(archive["org"])
	if archiveOrg != nil && asString(archiveOrg["id"]) == asString(org["id"]) {
		return nil, errors.New("Cannot import back into the same org")
	}
	// License guard (community: no license object / expiresAt -1).
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "license" {
			if expires, ok := numberInt(obj["expiresAt"]); ok && expires != -1 && nowMillis() > expires {
				return nil, errors.New("License expired")
			}
		}
	}

	isV1Upgrade := truthy(payload["isV1Upgrade"])
	isV1UpgradeIntoExistingOrg := truthy(payload["isV1UpgradeIntoExistingOrg"])
	v1Upgrade := asMap(payload["v1Upgrade"])

	acct["isImportingOrg"] = true
	delete(acct, "importOrgError")
	delete(acct, "importOrgServerErrors")
	delete(acct, "importOrgLocalKeyErrors")
	delete(acct, "importOrgStatus")
	finish := func() { delete(acct, "isImportingOrg") }
	fail := func(err error) (map[string]any, error) {
		acct["importOrgError"] = failurePayload(err)
		if isV1Upgrade {
			s.proc["v1UpgradeStatus"] = "error"
			s.proc["v1UpgradeError"] = failurePayload(err)
			delete(s.proc, "v1IsUpgrading")
			delete(s.proc, "v1UpgradeAccountId")
		}
		finish()
		return nil, err
	}
	status := func(text string) { acct["importOrgStatus"] = text }

	// Selections.
	envParentSel := stringSet(payload["importEnvParentIds"])
	orgUserSel := stringSet(payload["importOrgUserIds"])
	cliUserSel := stringSet(payload["importCliUserIds"])
	importOrgUsers := true
	if v, ok := payload["importOrgUsers"].(bool); ok {
		importOrgUsers = v
	}
	importServers := true
	if v, ok := payload["importServers"].(bool); ok {
		importServers = v
	}
	importLocalKeys := false
	if v, ok := payload["importLocalKeys"].(bool); ok {
		importLocalKeys = v
	}
	importCliUsers := true
	if v, ok := payload["importCliUsers"].(bool); ok {
		importCliUsers = v
	}
	regenServerKeys := true
	if v, ok := payload["regenServerKeys"].(bool); ok {
		regenServerKeys = v
	}
	selectedParent := func(id string) bool {
		return envParentSel == nil || envParentSel[id]
	}
	selectedUser := func(id string) bool {
		return orgUserSel == nil || orgUserSel[id]
	}
	selectedCliUser := func(id string) bool {
		return selectedByImport(importCliUsers, cliUserSel, id)
	}

	// idMap: previously imported objects + duplicate emails.
	idMap := map[string]string{}
	existingUsersByEmail := map[string]string{}
	for _, user := range s.objectsByType(accountID, "orgUser") {
		existingUsersByEmail[asString(user["email"])] = asString(user["id"])
	}
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj == nil {
			continue
		}
		if importID := asString(obj["importId"]); importID != "" {
			idMap[importID] = asString(obj["id"])
		}
	}
	for _, archiveUser := range archiveList(unfiltered, "orgUsers") {
		if existing, ok := existingUsersByEmail[asString(archiveUser["email"])]; ok {
			idMap[asString(archiveUser["id"])] = existing
		}
	}

	if importExceedsMaxUsers(s.graph(accountID), archive, importOrgUsers, importCliUsers,
		orgUserSel, cliUserSel, isV1UpgradeIntoExistingOrg) {
		return fail(errors.New("Import exceeds the license user limit"))
	}

	status("Starting import")
	startedPayload := map[string]any{"isV1UpgradeIntoExistingOrg": false}
	if isV1UpgradeIntoExistingOrg && v1Upgrade != nil {
		startedPayload = map[string]any{"isV1UpgradeIntoExistingOrg": true, "v1Upgrade": v1Upgrade}
	}
	if err := s.importProxy(accountID, actionStartedOrgImport, startedPayload, client, api); err != nil {
		return fail(err)
	}

	// Default role id mapping (org/app/environment roles by defaultName).
	for _, pair := range [][2]string{
		{"defaultOrgRoles", "orgRole"},
		{"defaultAppRoles", "appRole"},
		{"defaultEnvironmentRoles", "environmentRole"},
	} {
		for _, archiveRole := range archiveList(archive, pair[0]) {
			defaultName := asString(archiveRole["defaultName"])
			if defaultName == "" {
				continue
			}
			for _, role := range s.objectsByType(accountID, pair[1]) {
				if asString(role["defaultName"]) == defaultName {
					idMap[asString(archiveRole["id"])] = asString(role["id"])
					break
				}
			}
		}
	}
	mapped := func(id string) string { return idMap[id] }

	if err := s.syncDefaultEnvironmentRoleSettings(accountID,
		archiveList(archive, "defaultEnvironmentRoles"), idMap, client, api); err != nil {
		return fail(err)
	}

	// Org settings.
	archiveSettings := asMap(archiveOrg["settings"])
	orgSettingsNeedUpdate := archiveSettings != nil && !truthy(org["orgSettingsImported"]) &&
		!jsonEqual(archiveSettings, org["settings"])
	if orgSettingsNeedUpdate {
		status("Importing org settings")
		if err := s.importProxy(accountID, "envkey/api/UPDATE_ORG_SETTINGS", archiveSettings, client, api); err != nil {
			return fail(err)
		}
	}

	// Apps.
	apps := archiveList(archive, "apps")
	filteredApps := make([]map[string]any, 0, len(apps))
	for _, app := range apps {
		if selectedParent(asString(app["id"])) {
			filteredApps = append(filteredApps, app)
		}
	}
	if len(filteredApps) > 0 {
		status("Importing apps")
		for i, app := range filteredApps {
			req := pickDefinedMap(app, "name", "settings")
			req["importId"] = app["id"]
			if err := s.importProxy(accountID, "envkey/api/CREATE_APP", req, client, api); err != nil {
				return fail(err)
			}
			created := s.latestByCreatedAt(accountID, "app")
			if created == nil {
				return fail(errors.New("created app not found"))
			}
			idMap[asString(app["id"])] = asString(created["id"])
			status("Imported " + itoa(i+1) + "/" + itoa(len(filteredApps)) + " apps")
		}
	}

	// Blocks.
	blocks := archiveList(archive, "blocks")
	filteredBlocks := make([]map[string]any, 0, len(blocks))
	for _, block := range blocks {
		if selectedParent(asString(block["id"])) {
			filteredBlocks = append(filteredBlocks, block)
		}
	}
	for i, block := range filteredBlocks {
		status("Importing " + itoa(len(filteredBlocks)) + " blocks")
		req := pickDefinedMap(block, "name", "settings")
		req["importId"] = block["id"]
		if _, err := s.createBlockInitialized(accountID, clientID, req, client, api); err != nil {
			return fail(err)
		}
		created := s.latestByCreatedAt(accountID, "block")
		if created == nil {
			return fail(errors.New("created block not found"))
		}
		idMap[asString(block["id"])] = asString(created["id"])
		status("Imported " + itoa(i+1) + "/" + itoa(len(filteredBlocks)) + " blocks")
	}

	// App/block connections.
	var connections []any
	for _, ab := range archiveList(archive, "appBlocks") {
		appID, blockID := mapped(asString(ab["appId"])), mapped(asString(ab["blockId"]))
		if appID == "" || blockID == "" {
			continue
		}
		item := map[string]any{"appId": appID, "blockId": blockID}
		if order, ok := ab["orderIndex"]; ok {
			item["orderIndex"] = order
		}
		item["importId"] = asString(ab["appId"]) + "|" + asString(ab["blockId"])
		connections = append(connections, item)
	}
	if len(connections) > 0 {
		status("Importing app-block connections")
		if _, err := s.bulkGrant(accountID, actionConnectBlocks, connections, client, api); err != nil {
			return fail(err)
		}
	}

	// Custom environment roles (+ their app-role permissions).
	customRoles := archiveList(archive, "nonDefaultEnvironmentRoles")
	appRoleEnvRoles := archiveList(archive, "nonDefaultAppRoleEnvironmentRoles")
	if len(customRoles) > 0 {
		status("Importing environment roles")
		for _, role := range customRoles {
			req := map[string]any{"importId": role["id"]}
			for _, key := range []string{"name", "description", "hasLocalKeys", "hasServers", "defaultAllApps", "defaultAllBlocks", "settings"} {
				if value, ok := role[key]; ok && value != nil {
					req[key] = value
				}
			}
			permissions := map[string]any{}
			for _, rel := range appRoleEnvRoles {
				if asString(rel["environmentRoleId"]) != asString(role["id"]) {
					continue
				}
				appRoleID := mapped(asString(rel["appRoleId"]))
				if appRoleID == "" {
					continue
				}
				if appRole := asMap(s.graph(accountID)[appRoleID]); appRole != nil && truthy(appRole["hasFullEnvironmentPermissions"]) {
					continue
				}
				permissions[appRoleID] = rel["permissions"]
			}
			if len(permissions) > 0 {
				req["appRoleEnvironmentRoles"] = permissions
			}
			if err := s.importProxy(accountID, "envkey/api/RBAC_CREATE_ENVIRONMENT_ROLE", req, client, api); err != nil {
				return fail(err)
			}
			created := s.latestByCreatedAt(accountID, "environmentRole")
			if created == nil {
				return fail(errors.New("created environment role not found"))
			}
			idMap[asString(role["id"])] = asString(created["id"])
		}
	}

	// Org/app firewall settings need the custom-role id map above.
	if err := s.applyImportedFirewall(accountID, archive, idMap, orgSettingsNeedUpdate, client, api); err != nil {
		return fail(err)
	}

	// Environments: reuse existing (parent+role) base envs, create the rest.
	existingBase := map[string]string{}
	for _, env := range s.objectsByType(accountID, "environment") {
		if truthy(env["isSub"]) {
			continue
		}
		existingBase[asString(env["envParentId"])+"|"+asString(env["environmentRoleId"])] = asString(env["id"])
	}
	status("Importing environment and branch metadata")
	for _, env := range archiveList(archive, "baseEnvironments") {
		parentID, roleID := mapped(asString(env["envParentId"])), mapped(asString(env["environmentRoleId"]))
		if parentID == "" || roleID == "" {
			continue
		}
		if existing := existingBase[parentID+"|"+roleID]; existing != "" {
			idMap[asString(env["id"])] = existing
			continue
		}
		req := map[string]any{
			"environmentRoleId": roleID, "envParentId": parentID, "importId": env["id"],
		}
		if settings, ok := env["settings"]; ok && settings != nil {
			req["settings"] = settings
		}
		if err := s.importProxy(accountID, "envkey/api/CREATE_ENVIRONMENT", req, client, api); err != nil {
			return fail(err)
		}
		created := s.latestByCreatedAt(accountID, "environment")
		if created == nil {
			return fail(errors.New("created environment not found"))
		}
		idMap[asString(env["id"])] = asString(created["id"])
	}
	for _, env := range archiveList(archive, "subEnvironments") {
		parentID, roleID := mapped(asString(env["envParentId"])), mapped(asString(env["environmentRoleId"]))
		baseID := mapped(asString(env["parentEnvironmentId"]))
		if parentID == "" || baseID == "" {
			continue
		}
		req := map[string]any{
			"isSub": true, "envParentId": parentID,
			"environmentRoleId":   roleID,
			"parentEnvironmentId": baseID,
			"subName":             env["subName"],
			"importId":            env["id"],
		}
		if err := s.importProxy(accountID, "envkey/api/CREATE_ENVIRONMENT", req, client, api); err != nil {
			return fail(err)
		}
		created := s.latestByCreatedAt(accountID, "environment")
		if created == nil {
			return fail(errors.New("created branch environment not found"))
		}
		idMap[asString(env["id"])] = asString(created["id"])
	}

	// Org users (invites).
	if importOrgUsers {
		var invites []any
		for _, user := range archiveList(archive, "orgUsers") {
			if !selectedUser(asString(user["id"])) {
				continue
			}
			if mapped(asString(user["id"])) != "" {
				continue
			}
			item := map[string]any{"user": map[string]any{
				"email": user["email"], "firstName": user["firstName"],
				"lastName": user["lastName"], "provider": user["provider"],
				"uid": user["uid"], "orgRoleId": mapped(asString(user["orgRoleId"])),
				"importId": user["id"],
			}}
			if token, ok := user["v1Token"]; ok && token != nil {
				item["v1Token"] = token
			}
			invites = append(invites, item)
		}
		if len(invites) > 0 {
			status("Re-inviting " + itoa(len(invites)) + " users")
			if _, err := s.bulkInvites(accountID, clientID, invites, client, api); err != nil {
				return fail(err)
			}
			for _, user := range archiveList(archive, "orgUsers") {
				email := asString(user["email"])
				for _, target := range s.objectsByType(accountID, "orgUser") {
					if asString(target["email"]) == email {
						idMap[asString(user["id"])] = asString(target["id"])
						break
					}
				}
			}
		}
	}

	// CLI users (regenerated keys).
	var cliUsers []map[string]any
	for _, cliUser := range archiveList(archive, "cliUsers") {
		if selectedCliUser(asString(cliUser["id"])) {
			cliUsers = append(cliUsers, cliUser)
		}
	}
	if len(cliUsers) > 0 {
		status("Regenerating " + itoa(len(cliUsers)) + " CLI keys")
		for i, cliUser := range cliUsers {
			req := map[string]any{
				"name": cliUser["name"], "orgRoleId": mapped(asString(cliUser["orgRoleId"])),
				"importId": cliUser["id"],
			}
			if err := func() error {
				_, err := s.createCliUser(accountID, clientID, req, client, api, nowMillis())
				return err
			}(); err != nil {
				return fail(err)
			}
			created := s.latestByCreatedAt(accountID, "cliUser")
			if created != nil {
				idMap[asString(cliUser["id"])] = asString(created["id"])
			}
			status("Regenerated " + itoa(i+1) + "/" + itoa(len(cliUsers)) + " CLI keys")
		}
	}

	// App grants (filtered like the TS import: skip grants the current user
	// cannot replay, e.g. a target whose org role auto-assigns an app role).
	var grants []any
	targetGraph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return fail(err)
	}
	archiveCliUsers := map[string]bool{}
	for _, cliUser := range archiveList(archive, "cliUsers") {
		archiveCliUsers[asString(cliUser["id"])] = true
	}
	for _, grant := range archiveList(archive, "appUserGrants") {
		if archiveCliUsers[asString(grant["userId"])] && !importCliUsers {
			continue
		}
		appID, userID := mapped(asString(grant["appId"])), mapped(asString(grant["userId"]))
		roleID := mapped(asString(grant["appRoleId"]))
		if appID == "" || userID == "" || roleID == "" {
			continue
		}
		if !targetGraph.CanGrantAppRoleToUser(asString(auth["userId"]), appID, userID, roleID) {
			continue
		}
		grants = append(grants, map[string]any{
			"appId": appID, "userId": userID, "appRoleId": roleID,
			"importId": asString(grant["appId"]) + "|" + asString(grant["userId"]),
		})
	}
	if len(grants) > 0 {
		status("Importing app access grants")
		if _, err := s.bulkGrant(accountID, actionGrantAppsAccess, grants, client, api); err != nil {
			return fail(err)
		}
	}

	// Servers (regenerated keys) and local keys.
	serverErrors := map[string]any{}
	if importServers {
		servers := archiveList(archive, "servers")
		if len(servers) > 0 {
			status("Regenerating servers")
			for i, server := range servers {
				req := map[string]any{
					"appId":           mapped(asString(server["appId"])),
					"environmentId":   mapped(asString(server["environmentId"])),
					"name":            server["name"],
					"skipGenerateKey": !regenServerKeys,
					"importId":        asString(server["environmentId"]) + "|" + asString(server["name"]),
				}
				if _, err := s.createKeyableParent(accountID, clientID, actionCreateServer, req, client, api, nowMillis()); err != nil {
					label := asString(server["name"])
					serverErrors[label] = err.Error()
					continue
				}
				status("Regenerated " + itoa(i+1) + "/" + itoa(len(servers)) + " servers")
			}
		}
	}
	localKeyErrors := map[string]any{}
	if importLocalKeys {
		for _, localKey := range archiveList(archive, "localKeys") {
			req := map[string]any{
				"appId":         mapped(asString(localKey["appId"])),
				"environmentId": mapped(asString(localKey["environmentId"])),
				"name":          localKey["name"],
				"userId":        mapped(asString(localKey["userId"])),
				"importId":      asString(localKey["environmentId"]) + "|" + asString(localKey["userId"]) + "|" + asString(localKey["name"]),
			}
			if _, err := s.createKeyableParent(accountID, clientID, actionCreateLocalKey, req, client, api, nowMillis()); err != nil {
				localKeyErrors[asString(localKey["name"])] = err.Error()
			}
		}
	}

	// Environment values: import then commit (init keys for new envs).
	archiveEnvs := asMap(archive["envs"])
	if len(archiveEnvs) > 0 {
		status("Importing, encrypting, and syncing environments and locals")
		var pendingOrder []string
		for archiveEnvID, rawEnv := range archiveEnvs {
			var mappedEnvID string
			env := asMap(s.graph(accountID)[mapped(archiveEnvID)])
			if env != nil {
				mappedEnvID = asString(env["id"])
			} else if parts := strings.SplitN(archiveEnvID, "|", 2); len(parts) == 2 {
				parentID, userID := mapped(parts[0]), mapped(parts[1])
				if parentID != "" && userID != "" {
					mappedEnvID = parentID + "|" + userID
				}
			}
			if mappedEnvID == "" {
				continue
			}
			envData := asMap(rawEnv)
			variables := asMap(envData["variables"])
			parsed := map[string]any{}
			for key, rawCell := range variables {
				cell := asMap(rawCell)
				if cell == nil {
					continue
				}
				if inheritsID := mapped(asString(cell["inheritsEnvironmentId"])); inheritsID != "" {
					parsed[key] = "inherits:" + inheritsID
				} else if val, ok := cell["val"]; ok && val != nil {
					parsed[key] = val
				} else if truthy(cell["isEmpty"]) {
					parsed[key] = ""
				}
			}
			envParentID := mappedEnvID
			if env != nil {
				envParentID = asString(env["envParentId"])
			} else if idx := strings.Index(mappedEnvID, "|"); idx > 0 {
				envParentID = mappedEnvID[:idx]
			}
			if err := s.importEnvironment(accountID, map[string]any{
				"envParentId": envParentID, "environmentId": mappedEnvID, "parsed": parsed,
			}, nowMillis(), client, api); err != nil {
				return fail(err)
			}
			pendingOrder = append(pendingOrder, mappedEnvID)
		}

		sort.Strings(pendingOrder)
		for start := 0; start < len(pendingOrder); start += importEnvBatchSize {
			end := start + importEnvBatchSize
			if end > len(pendingOrder) {
				end = len(pendingOrder)
			}
			batch := pendingOrder[start:end]
			if err := s.commitEnvs(accountID, map[string]any{
				"pendingEnvironmentIds": toAnyStrings(batch),
				"initEnvs":              true,
			}, client, api); err != nil {
				return fail(err)
			}
			status("Imported " + itoa(end) + "/" + itoa(len(pendingOrder)) + " environments")
		}
	}

	// Finish. A v1 upgrade aborts if the v1 client stopped heartbeating.
	if v1Upgrade != nil {
		if aliveAt, ok := numberInt(s.proc["v1ClientAliveAt"]); !ok || nowMillis()-aliveAt > 40000 {
			return fail(&payloadError{payload: map[string]any{
				"type": "error", "error": true,
				"errorReason": "EnvKey v1 is not running", "errorStatus": float64(404),
			}})
		}
	}
	status("Finishing import")
	if err := s.importProxy(accountID, actionFinishedOrgImport, map[string]any{}, client, api); err != nil {
		return fail(err)
	}
	if isV1Upgrade {
		s.proc["v1UpgradeStatus"] = "finished"
		s.captureV1InviteTokens(clientID)
		s.clientSlice(clientID)["generatedEnvkeys"] = map[string]any{}
	}
	acct["importOrgServerErrors"] = serverErrors
	acct["importOrgLocalKeyErrors"] = localKeyErrors
	finish()
	return map[string]any{
		"importOrgServerErrors":   serverErrors,
		"importOrgLocalKeyErrors": localKeyErrors,
	}, nil
}

// captureV1InviteTokens mirrors the TS main-process v1 upgrade message: the
// route returns {id, identityHash, encryptionKey} keyed by the v1 import id.
func (s *stateStore) captureV1InviteTokens(clientID string) {
	tokens := map[string]any{}
	for _, raw := range asSlice(s.clientSlice(clientID)["generatedInvites"]) {
		entry := asMap(raw)
		user := asMap(entry["user"])
		importID := asString(user["importId"])
		if importID == "" {
			continue
		}
		tokens[importID] = map[string]any{
			"id":            importID,
			"identityHash":  asString(entry["identityHash"]),
			"encryptionKey": asString(entry["encryptionKey"]),
		}
	}
	if len(tokens) > 0 {
		s.proc["v1UpgradeInviteTokensById"] = tokens
	} else {
		delete(s.proc, "v1UpgradeInviteTokensById")
	}
}

func itoa(value int) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}
