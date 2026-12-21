package server

// EXPORT_ORG (task 7.3c): assemble OrgArchiveV1, encrypt it under a fresh key
// (secretbox under sha256(encryptionKey)) and write it to the caller's path
// (core_process handlers/org_import_export.ts EXPORT_ORG).

import (
	"encoding/json"
	"errors"
	"os"
	"sort"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const actionExportOrg = "envkey/client/EXPORT_ORG"

// sanitizeDebugEnv replaces variable names and values with salted hashes,
// mirroring getEnvWithMeta's debugData branch. Inherits lists follow the
// hashed names.
func sanitizeDebugEnv(env map[string]any) map[string]any {
	salt, err := crypto.GenerateSymmetricKey()
	if err != nil {
		salt = ""
	}
	keyMap := map[string]string{}
	variables := map[string]any{}
	for name, rawCell := range asMap(env["variables"]) {
		keyHash := sha256Sum([]byte(salt + name))[:10]
		keyMap[name] = keyHash
		cell := asMap(rawCell)
		if cell == nil {
			variables[keyHash] = rawCell
			continue
		}
		copied := map[string]any{}
		for key, value := range cell {
			copied[key] = value
		}
		if val := asString(cell["val"]); val != "" {
			copied["val"] = sha256Sum([]byte(salt + val))[10:]
		}
		variables[keyHash] = copied
	}
	inherits := map[string]any{}
	for environmentID, rawList := range asMap(env["inherits"]) {
		list := make([]any, 0, len(asSlice(rawList)))
		for _, rawKey := range asSlice(rawList) {
			list = append(list, keyMap[asString(rawKey)])
		}
		inherits[environmentID] = list
	}
	return map[string]any{"variables": variables, "inherits": inherits}
}

func pickDefinedMap(source map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, key := range keys {
		if value, ok := source[key]; ok && value != nil {
			out[key] = value
		}
	}
	return out
}

func pickList(objects []map[string]any, keys ...string) []any {
	out := make([]any, 0, len(objects))
	for _, obj := range objects {
		out = append(out, pickDefinedMap(obj, keys...))
	}
	return out
}

func (s *stateStore) inviteStatus(accountID, userID string, now int64) string {
	graph := s.graph(accountID)
	user := asMap(graph[userID])
	if user == nil {
		return "failed"
	}
	if truthy(user["isCreator"]) {
		return "creator"
	}
	if createdAt, _ := numberInt(user["inviteAcceptedAt"]); createdAt != 0 {
		return "accepted"
	}
	var invites []map[string]any
	for _, raw := range graph {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "invite" && asString(obj["inviteeId"]) == userID {
			invites = append(invites, obj)
		}
	}
	sort.SliceStable(invites, func(i, j int) bool {
		ai, _ := numberInt(invites[i]["createdAt"])
		aj, _ := numberInt(invites[j]["createdAt"])
		return ai < aj
	})
	if len(invites) == 0 {
		return "failed"
	}
	invite := invites[len(invites)-1]
	if expires, _ := numberInt(invite["expiresAt"]); now > expires {
		return "expired"
	}
	if truthy(invite["v1Invite"]) {
		return "pending-v1-upgrade"
	}
	return "pending"
}

// exportOrg mirrors the EXPORT_ORG handler.
func (s *stateStore) exportOrg(accountID, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return nil, errors.New("Action requires authentication")
	}
	c := s.clientSlice(clientID)
	c["isExportingOrg"] = true
	delete(c, "exportOrgError")
	end := func() { delete(c, "isExportingOrg") }
	fail := func(err error) (any, error) {
		c["exportOrgError"] = clientError(err)
		end()
		return nil, err
	}

	graph := s.graph(accountID)
	now := nowMillis()
	parents := map[string]bool{}
	for _, raw := range graph {
		obj := asMap(raw)
		if obj != nil && (asString(obj["type"]) == "app" || asString(obj["type"]) == "block") {
			parents[asString(obj["id"])] = true
		}
	}
	if err := s.ensureEnvParentsFetched(accountID, parents, nil, false, client, api); err != nil {
		return fail(err)
	}

	debugData := truthy(payload["debugData"])
	encryptionKey := ""
	if debugData {
		encryptionKey = "debug-key"
	} else {
		key, err := crypto.GenerateSymmetricKey()
		if err != nil {
			return fail(err)
		}
		encryptionKey = key
	}

	var org map[string]any
	var apps, blocks, appBlocks, orgRoles, appRoles, envRoles, appRoleEnvRoles, appUserGrants []map[string]any
	var environments, servers, cliUsers, orgUsers []map[string]any
	for _, raw := range graph {
		obj := asMap(raw)
		if obj == nil {
			continue
		}
		switch asString(obj["type"]) {
		case "org":
			org = obj
		case "app":
			apps = append(apps, obj)
		case "block":
			blocks = append(blocks, obj)
		case "appBlock":
			appBlocks = append(appBlocks, obj)
		case "orgRole":
			orgRoles = append(orgRoles, obj)
		case "appRole":
			appRoles = append(appRoles, obj)
		case "environmentRole":
			envRoles = append(envRoles, obj)
		case "appRoleEnvironmentRole":
			envRole := asMap(graph[asString(obj["environmentRoleId"])])
			if envRole != nil && !truthy(envRole["isDefault"]) {
				appRoleEnvRoles = append(appRoleEnvRoles, obj)
			}
		case "environment":
			environments = append(environments, obj)
		case "server":
			servers = append(servers, obj)
		case "cliUser":
			if !jsTruthy(obj["deactivatedAt"]) && !jsTruthy(obj["deletedAt"]) {
				cliUsers = append(cliUsers, obj)
			}
		case "orgUser":
			if jsTruthy(obj["deactivatedAt"]) || jsTruthy(obj["deletedAt"]) {
				continue
			}
			switch s.inviteStatus(accountID, asString(obj["id"]), now) {
			case "creator", "accepted", "pending":
				orgUsers = append(orgUsers, obj)
			}
		case "appUserGrant":
			appUserGrants = append(appUserGrants, obj)
		}
	}
	if org == nil {
		return fail(errors.New("org not found"))
	}

	var baseEnvironments, subEnvironments []map[string]any
	for _, env := range environments {
		if truthy(env["isSub"]) {
			subEnvironments = append(subEnvironments, env)
		} else {
			baseEnvironments = append(baseEnvironments, env)
		}
	}
	var defaultEnvRoles, nonDefaultEnvRoles []map[string]any
	for _, role := range envRoles {
		if truthy(role["isDefault"]) {
			defaultEnvRoles = append(defaultEnvRoles, role)
		} else {
			nonDefaultEnvRoles = append(nonDefaultEnvRoles, role)
		}
	}

	envs := map[string]any{}
	seenEnvs := map[string]bool{}
	for composite := range asMap(acct["envs"]) {
		environmentID, _, _ := parseConfigComposite(composite)
		if environmentID == "" || seenEnvs[environmentID] {
			continue
		}
		seenEnvs[environmentID] = true
		env, err := s.envBase(accountID, environmentID)
		if err != nil {
			return fail(err)
		}
		if debugData {
			env = sanitizeDebugEnv(env)
		}
		envs[environmentID] = env
	}

	archive := map[string]any{
		"schemaVersion":                     "1",
		"org":                               pickDefinedMap(org, "id", "name", "settings", "environmentRoleIpsAllowed"),
		"apps":                              pickList(apps, "id", "name", "settings", "environmentRoleIpsAllowed", "environmentRoleIpsMergeStrategies"),
		"blocks":                            pickList(blocks, "id", "name", "settings"),
		"appBlocks":                         pickList(appBlocks, "appId", "blockId", "orderIndex"),
		"defaultOrgRoles":                   pickList(orgRoles, "id", "defaultName"),
		"defaultAppRoles":                   pickList(appRoles, "id", "defaultName"),
		"defaultEnvironmentRoles":           pickList(defaultEnvRoles, "id", "defaultName", "settings"),
		"nonDefaultEnvironmentRoles":        pickList(nonDefaultEnvRoles, "id", "name", "settings", "description", "hasLocalKeys", "hasServers", "defaultAllApps", "defaultAllBlocks"),
		"nonDefaultAppRoleEnvironmentRoles": pickList(appRoleEnvRoles, "appRoleId", "environmentRoleId", "permissions"),
		"baseEnvironments":                  pickList(baseEnvironments, "id", "envParentId", "environmentRoleId", "settings"),
		"subEnvironments":                   pickList(subEnvironments, "id", "envParentId", "environmentRoleId", "parentEnvironmentId", "subName"),
		"servers":                           pickList(servers, "appId", "environmentId", "name"),
		"cliUsers":                          pickList(cliUsers, "id", "orgRoleId", "name"),
		"orgUsers":                          pickList(orgUsers, "id", "firstName", "lastName", "email", "provider", "orgRoleId", "uid", "externalAuthProviderId", "scim"),
		"appUserGrants":                     pickList(appUserGrants, "appId", "userId", "appRoleId"),
		"envs":                              envs,
	}

	raw, err := jsonNoHTML(archive)
	if err != nil {
		return fail(err)
	}
	// crypto.EncryptSymmetric sha256s the key internally (TS
	// encryptSymmetricWithKey derives secretbox key = sha256(encryptionKey)).
	encrypted := crypto.EncryptSymmetric(raw, []byte(encryptionKey))
	encryptedJSON, err := json.Marshal(encrypted)
	if err != nil {
		return fail(err)
	}
	filePath := asString(payload["filePath"])
	if filePath == "" {
		return fail(errors.New("missing export file path"))
	}
	if err := os.WriteFile(filePath, encryptedJSON, 0o644); err != nil {
		return fail(err)
	}
	end()
	return map[string]any{"encryptionKey": encryptionKey, "filePath": filePath}, nil
}
