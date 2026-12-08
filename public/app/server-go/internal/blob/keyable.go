package blob

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
)

// authorizeKeyableParentUpdate mirrors the module-private TS authorizer for
// keys.keyableParents: 2.1.0 crypto on the env (and its parent when a sub),
// write for env updates, read/write for inheritance overrides, and locals rules
// for localKeys. The block variant (connected block environments) is deferred.
func authorizeKeyableParentUpdate(gc *graph.Ctx, a *EnvAuthInfo, kp *db.Object, update *GeneratedEnvkeyUpdate) error {
	appEnv := gc.G[bodyStrOf(kp, "environmentId")]
	var parentEnv *db.Object
	if appEnv != nil && bodyBoolOf(appEnv, "isSub") {
		parentEnv = gc.G[bodyStrOf(appEnv, "parentEnvironmentId")]
	}
	for _, e := range []*db.Object{appEnv, parentEnv} {
		if e != nil && !bodyBoolOf(e, "upgradedCrypto-2.1.0") {
			return api.Err("2.1.0 crypto upgrade required", 426)
		}
	}

	if update == nil {
		return nil
	}
	cur := gc.EnvironmentPermissions(bodyStrOf(kp, "environmentId"), a.UserID)
	if update.Env != nil && !cur["write"] {
		return api.Err("Unauthorized", 403)
	}
	for envID := range update.InheritanceOverrides {
		p := gc.EnvironmentPermissions(envID, a.UserID)
		if (a.Action == "GENERATE_KEY" || a.Action == "CONNECT_BLOCK") && !p["read"] {
			return api.Err("Unauthorized", 403)
		} else if !p["write"] {
			return api.Err("Unauthorized", 403)
		}
	}
	if update.LocalOverrides != nil {
		if bodyStrOf(kp, "type") != "localKey" {
			return api.Err("Unauthorized", 403)
		}
		if bodyStrOf(kp, "userId") != a.UserID {
			appRole := gc.AppRoleForUser(bodyStrOf(kp, "appId"), a.UserID)
			if appRole == nil || !gc.AppPermissions(bodyStrOf(appRole, "id"))["app_write_user_locals"] {
				return api.Err("Unauthorized", 403)
			}
		}
	}
	return nil
}

// keyableParentEnvTypes is generatedEnvkeyEnvTypes in TS order.
var keyableParentEnvTypes = []string{"env", "inheritanceOverrides", "localOverrides", "subEnv"}

// KeyableParentItems mirrors getGeneratedEnvkeyEncryptedKeyTransactionItems for
// the app (non-block) path: one generatedEnvkeyEncryptedKey row per env type,
// pkey envkey|<envkeyIdPart>, skey <envType>, with the composite environmentId
// rules (sub env maps env to its parent; localKey maps localOverrides to
// app|userId). blockId/orderIndex are the deferred block path.
func KeyableParentItems(orgID, envkeyIDPart, keyableParentID, generatedEnvkeyID string,
	update *GeneratedEnvkeyUpdate, g map[string]*db.Object, encryptedByID string,
	encryptedByPubkey, trustChain json.RawMessage, now int64, blockID string) db.ObjectTransactionItems {
	var items db.ObjectTransactionItems
	kp := g[keyableParentID]
	if kp == nil {
		return items
	}
	appEnv := g[bodyStrOf(kp, "environmentId")]
	if appEnv == nil {
		return items
	}

	var orderIndex *int64
	if blockID != "" {
		v := blockSortVal(g, bodyStrOf(kp, "appId"), blockID)
		orderIndex = &v
	}
	add := func(envType string, data json.RawMessage, envParentID, environmentID string, inheritsEnvironmentID string) {
		skey := envType
		if blockID != "" {
			skey = blockID + "|" + skey
		}
		var secondaryIndex, tertiaryIndex *string
		if inheritsEnvironmentID != "" {
			skey += "|" + inheritsEnvironmentID
			si := "inheritanceOverrides|" + envParentID + "|" + inheritsEnvironmentID
			secondaryIndex = &si
			if blockID != "" {
				ti := "inheritanceOverrides|" + blockID + "|" + inheritsEnvironmentID
				tertiaryIndex = &ti
			}
		} else if envType == "localOverrides" && bodyStrOf(kp, "type") == "localKey" {
			si := "localOverrides|" + bodyStrOf(kp, "userId") + "|" + bodyStrOf(kp, "appId")
			secondaryIndex = &si
			if blockID != "" {
				ti := "localOverrides|" + bodyStrOf(kp, "userId") + "|" + blockID
				tertiaryIndex = &ti
			}
		}
		body := map[string]any{
			"type":                  "generatedEnvkeyEncryptedKey",
			"data":                  data,
			"encryptedById":         encryptedByID,
			"encryptedByPubkey":     encryptedByPubkey,
			"envParentId":           envParentID,
			"environmentId":         environmentID,
			"keyableParentId":       keyableParentID,
			"generatedEnvkeyId":     generatedEnvkeyID,
			"envType":               envType,
			"encryptedByTrustChain": trustChain,
			"createdAt":             now,
			"updatedAt":             now,
		}
		if inheritsEnvironmentID != "" {
			body["inheritsEnvironmentId"] = inheritsEnvironmentID
		}
		if bodyStrOf(kp, "type") == "localKey" {
			body["userId"] = bodyStrOf(kp, "userId")
		}
		if blockID != "" {
			body["blockId"] = blockID
			if orderIndex != nil {
				body["orderIndex"] = *orderIndex
			}
		}
		items.Puts = append(items.Puts, db.Put{
			Pkey: "envkey|" + envkeyIDPart, Skey: skey, SecondaryIndex: secondaryIndex,
			TertiaryIndex: tertiaryIndex, OrderIndex: orderIndex,
			Body: body, Data: data, CreatedAt: now, UpdatedAt: now,
		})
	}

	for _, envType := range keyableParentEnvTypes {
		var data json.RawMessage
		switch envType {
		case "env":
			if update.Env != nil {
				data = update.Env.Data
			}
		case "subEnv":
			if update.SubEnv != nil {
				data = update.SubEnv.Data
			}
		case "localOverrides":
			if update.LocalOverrides != nil {
				data = update.LocalOverrides.Data
			}
		}
		if envType == "inheritanceOverrides" {
			// environmentId is the keyable parent's environment: the app env
			// for the app path, the connected block env for the block path
			// (TS getGeneratedEnvkeyEncryptedKeyTransactionItems).
			envID := bodyStrOf(appEnv, "id")
			if blockID != "" {
				blockEnv := blockEnvironmentFor(g, bodyStrOf(kp, "appId"), blockID,
					bodyStrOf(kp, "environmentId"))
				if blockEnv == nil {
					continue
				}
				envID = bodyStrOf(blockEnv, "id")
			}
			for inheritsID, d := range update.InheritanceOverrides {
				inheritsEnv := g[inheritsID]
				if inheritsEnv == nil || d == nil {
					continue
				}
				add(envType, d.Data, bodyStrOf(inheritsEnv, "envParentId"), envID, inheritsID)
			}
			continue
		}
		if data == nil {
			continue
		}
		var environmentID string
		if envType == "localOverrides" && bodyStrOf(kp, "type") == "localKey" {
			if blockID != "" {
				environmentID = blockID + "|" + bodyStrOf(kp, "userId")
			} else {
				environmentID = bodyStrOf(kp, "appId") + "|" + bodyStrOf(kp, "userId")
			}
		} else if blockID != "" {
			blockEnv := blockEnvironmentFor(g, bodyStrOf(kp, "appId"), blockID, bodyStrOf(kp, "environmentId"))
			if blockEnv == nil {
				continue
			}
			if bodyBoolOf(blockEnv, "isSub") && envType == "env" {
				environmentID = bodyStrOf(blockEnv, "parentEnvironmentId")
			} else {
				environmentID = bodyStrOf(blockEnv, "id")
			}
		} else if bodyBoolOf(appEnv, "isSub") && envType == "env" {
			environmentID = bodyStrOf(appEnv, "parentEnvironmentId")
		} else {
			environmentID = bodyStrOf(appEnv, "id")
		}
		add(envType, data, bodyStrOf(appEnv, "envParentId"), environmentID, "")
	}
	return items
}

// blockEnvironmentFor returns the connected block environment matching the keyable
// parent's environment (by role/sub-name composite).
func blockEnvironmentFor(g map[string]*db.Object, appID, blockID, environmentID string) *db.Object {
	envs := graph.NewCtx(g).ConnectedBlockEnvironmentsForApp(appID, blockID, environmentID, "")
	if len(envs) == 0 {
		return nil
	}
	return envs[0]
}

// blockSortVal mirrors getBlockSortVal's app-to-block case (the appBlock order).
func blockSortVal(g map[string]*db.Object, appID, blockID string) int64 {
	for _, ab := range graph.GraphTypes(g)["appBlocks"] {
		if bodyStrOf(ab, "appId") == appID && bodyStrOf(ab, "blockId") == blockID {
			switch v := ab.Body["orderIndex"].(type) {
			case float64:
				return int64(v)
			case int64:
				return v
			}
		}
	}
	return 0
}

// authorizeKeyableParentBlockUpdate mirrors authorizeKeyableParentUpdate's block
// branch: crypto on the app env (and parent) plus the overlapping block env, write
// for env updates, read/write for overrides, and block locals rules.
func authorizeKeyableParentBlockUpdate(gc *graph.Ctx, a *EnvAuthInfo, kp *db.Object,
	update *GeneratedEnvkeyUpdate, blockID string) error {
	appEnv := gc.G[bodyStrOf(kp, "environmentId")]
	var parentEnv *db.Object
	if appEnv != nil && bodyBoolOf(appEnv, "isSub") {
		parentEnv = gc.G[bodyStrOf(appEnv, "parentEnvironmentId")]
	}
	envs := gc.ConnectedBlockEnvironmentsForApp(bodyStrOf(kp, "appId"), blockID,
		bodyStrOf(kp, "environmentId"), "")
	var blockEnv, blockParentEnv *db.Object
	if len(envs) > 0 {
		blockEnv = envs[0]
		if bodyBoolOf(blockEnv, "isSub") {
			blockParentEnv = gc.G[bodyStrOf(blockEnv, "parentEnvironmentId")]
		}
	}
	for _, e := range []*db.Object{appEnv, parentEnv, blockEnv, blockParentEnv} {
		if e != nil && !bodyBoolOf(e, "upgradedCrypto-2.1.0") {
			return api.Err("2.1.0 crypto upgrade required", 426)
		}
	}
	if update == nil {
		return nil
	}
	cur := gc.EnvironmentPermissions(bodyStrOf(kp, "environmentId"), a.UserID)
	if update.Env != nil && !cur["write"] {
		return api.Err("Unauthorized", 403)
	}
	for envID := range update.InheritanceOverrides {
		p := gc.EnvironmentPermissions(envID, a.UserID)
		if (a.Action == "GENERATE_KEY" || a.Action == "CONNECT_BLOCK") && !p["read"] {
			return api.Err("Unauthorized", 403)
		} else if !p["write"] {
			return api.Err("Unauthorized", 403)
		}
	}
	if update.LocalOverrides != nil {
		if bodyStrOf(kp, "type") != "localKey" {
			return api.Err("Unauthorized", 403)
		}
		if bodyStrOf(kp, "userId") != a.UserID {
			perms := gc.ConnectedAppPermissionsIntersectionForBlock(blockID, a.UserID)
			if !perms["app_write_user_locals"] {
				return api.Err("Unauthorized", 403)
			}
		}
	}
	return nil
}
