package blob

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// EnvAuthInfo is the caller identity authorizeEnvsUpdate / getEnvParamsTransactionItems
// need. EncryptedByID is the updating device (token auth) or user (cli auth);
// for ACCEPT_* the caller overrides it with the new device id, as the TS does.
type EnvAuthInfo struct {
	OrgID          string
	UserID         string
	OrgPermissions map[string]bool
	Action         string
	// NewDeviceUser is the userId keys.newDevice rows belong to (grantee for
	// CREATE_DEVICE_GRANT, the caller for ACCEPT_*); the TS authorize path
	// carries no deviceId there, so the deviceLike checks are skipped.
	NewDeviceUser string
	EncryptedByID string
	// SkipTargetChecks is set for GRANT_APP_ACCESS, whose target permissions are
	// computed from accessParams upstream (the caller's checks already ran).
	SkipTargetChecks bool
}

// actions where the acting device may write envs it merely has read access to
// (the TS currentUserCanWriteEnv shortcut list).
var envWriteShortcut = map[string]bool{
	"ACCEPT_INVITE": true, "ACCEPT_DEVICE_GRANT": true, "REDEEM_RECOVERY_KEY": true,
	"CREATE_RECOVERY_KEY": true, "CREATE_INVITE": true, "CREATE_DEVICE_GRANT": true,
	"CREATE_CLI_USER": true,
}

var deviceLikeTypes = map[string]bool{
	"orgUserDevice": true, "invite": true, "deviceGrant": true, "recoveryKey": true,
}

func has(m map[string]bool, k string) bool { return m[k] }

// permittedIDs is the caller's user-graph id set. The TS authorizes keyable
// parents against userGraph, so an id that merely exists in the org graph (in
// another app, say) must not authorize a key write.
func permittedIDs(gc *graph.Ctx, a *EnvAuthInfo) map[string]bool {
	out := map[string]bool{}
	for _, o := range gc.PermittedObjects(a.UserID, "") {
		if id, ok := o.Body["id"].(string); ok {
			out[id] = true
		}
	}
	return out
}

// AuthorizeEnvsUpdate mirrors auth.authorizeEnvsUpdate against the updated org
// graph. Keyable-parent ids are checked against the caller's permitted user
// graph, as the TS does; env updates are permission-checked per environment.
func AuthorizeEnvsUpdate(gc *graph.Ctx, a *EnvAuthInfo, p *EnvParams) error {
	if p.Keys != nil {
		for userID, devices := range p.Keys.Users {
			for deviceID, envParents := range devices {
				for envParentID, dp := range envParents {
					for environmentID, update := range dp.Environments {
						if err := authorizeEnvUpdate(gc, a, update, environmentID, userID, deviceID); err != nil {
							return err
						}
					}
					for localsUserID, update := range dp.Locals {
						if err := authorizeLocalsUpdate(gc, a, update, envParentID, localsUserID, userID, deviceID); err != nil {
							return err
						}
					}
				}
			}
		}

		if len(p.Keys.KeyableParents) > 0 {
			if len(p.EncryptedByTrustChain) == 0 {
				return api.Err("Unauthorized", 403)
			}
			permitted := permittedIDs(gc, a)
			for kpID := range p.Keys.KeyableParents {
				kp := gc.G[kpID]
				if kp == nil || !permitted[kpID] {
					return api.Err("Unauthorized", 403)
				}
				// TS passes the {generatedEnvkeyId: update} map into
				// authorizeKeyableParentUpdate, so update.env /
				// update.inheritanceOverrides are always undefined there and the
				// per-update checks never run. Pass nil to mirror it.
				if err := authorizeKeyableParentUpdate(gc, a, kp, nil); err != nil {
					return err
				}
			}
		}

		if len(p.Keys.BlockKeyableParents) > 0 {
			if len(p.EncryptedByTrustChain) == 0 {
				return api.Err("Unauthorized", 403)
			}
			permitted := permittedIDs(gc, a)
			for blockID, kps := range p.Keys.BlockKeyableParents {
				if gc.G[blockID] == nil || !permitted[blockID] {
					return api.Err("Unauthorized", 403)
				}
				for kpID := range kps {
					kp := gc.G[kpID]
					if kp == nil || !permitted[kpID] {
						return api.Err("Unauthorized", 403)
					}
					// same TS shape mismatch as the app path above
					if err := authorizeKeyableParentBlockUpdate(gc, a, kp, nil, blockID); err != nil {
						return err
					}
				}
			}
		}

		if p.Keys.NewDevice != nil {
			for envParentID, dp := range p.Keys.NewDevice {
				for environmentID, update := range dp.Environments {
					if err := authorizeEnvUpdate(gc, a, update, environmentID, a.NewDeviceUser, ""); err != nil {
						return err
					}
				}
				for localsUserID, update := range dp.Locals {
					if err := authorizeLocalsUpdate(gc, a, update, envParentID, localsUserID, a.NewDeviceUser, ""); err != nil {
						return err
					}
				}
			}
		}
	}

	if p.Blobs != nil {
		for envParentID, pb := range p.Blobs {
			envParent := gc.G[envParentID]
			if envParent == nil {
				return api.Err("Unauthorized", 403)
			}
			for environmentID, update := range pb.Environments {
				if !blobsAttrsPresent(update, a.Action, p.UpgradeCrypto) {
					return api.Err("Unauthorized", 403)
				}
				if update.Env != nil || update.Meta != nil || update.Inherits != nil ||
					update.Changesets != nil || update.ChangesetsById != nil {
					if !has(gc.EnvironmentPermissions(environmentID, a.UserID), "write") {
						return api.Err("Unauthorized", 403)
					}
				}
				for inheritsID := range update.InheritanceOverrides {
					if !has(gc.EnvironmentPermissions(inheritsID, a.UserID), "write") {
						return api.Err("Unauthorized", 403)
					}
				}
			}
			envParentPerms := gc.EnvParentPermissions(envParentID, a.UserID)
			blockWriteAll := bodyStrOf(envParent, "type") == "block" && has(a.OrgPermissions, "blocks_write_envs_all")
			for localsUserID, update := range pb.Locals {
				own := localsUserID == a.UserID && has(envParentPerms, "app_read_own_locals")
				if !own && !blockWriteAll && !has(envParentPerms, "app_write_user_locals") {
					return api.Err("Unauthorized", 403)
				}
				if (update.Env == nil && update.Meta == nil) ||
					(update.Changesets == nil && update.ChangesetsById == nil) {
					return api.Err("Unauthorized", 403)
				}
			}
		}
	}

	return nil
}

func blobsAttrsPresent(u *EnvUpdate, action string, upgradeCrypto bool) bool {
	changesets := u.Changesets != nil || u.ChangesetsById != nil
	full := u.Env != nil && u.Meta != nil && u.Inherits != nil &&
		(changesets || (action == "UPDATE_ENVS" && upgradeCrypto))
	return full || len(u.InheritanceOverrides) > 0
}

// authorizeEnvUpdate mirrors the module-private authorizeEnvUpdate.
// targetUser/targetDevice are the keys' intended recipients (keys.users) or the
// remapped newDevice pair; accessParams targets (cli users, invites) are not
// ported, so an empty targetUser denies like the TS `!(userId || accessParams)`.
func authorizeEnvUpdate(gc *graph.Ctx, a *EnvAuthInfo, update *EnvUpdate,
	environmentID, targetUser, targetDevice string) error {
	if targetUser == "" {
		return api.Err("Unauthorized", 403)
	}

	if targetDevice != "" {
		deviceLike := gc.G[targetDevice]
		user := gc.G[targetUser]
		if deviceLike == nil && (user == nil || bodyStrOf(user, "type") != "cliUser") {
			return api.Err("Unauthorized", 403)
		}
		if user != nil && bodyStrOf(user, "type") == "cliUser" && targetDevice != "cli" {
			return api.Err("Unauthorized", 403)
		}
		if deviceLike != nil && bodyStrOf(deviceLike, "type") == "recoveryKey" {
			orgUser := gc.G[targetUser]
			if orgUser == nil {
				return api.Err("Unauthorized", 403)
			}
			role := gc.G[bodyStrOf(orgUser, "orgRoleId")]
			if role == nil || !has(gc.OrgPermissions(bodyStrOf(role, "id")), "org_generate_recovery_key") {
				return api.Err("Unauthorized", 403)
			}
		}
	}

	environment := gc.G[environmentID]
	if environment == nil {
		return api.Err("Unauthorized", 403)
	}

	if update.Env == nil && update.Meta == nil && update.Inherits == nil &&
		len(update.InheritanceOverrides) == 0 && update.Changesets == nil &&
		update.ChangesetsById == nil {
		return api.Err("Unauthorized", 403)
	}

	cur := gc.EnvironmentPermissions(environmentID, a.UserID)
	tgt := gc.EnvironmentPermissions(environmentID, targetUser)
	canWrite := envWriteShortcut[a.Action] || has(cur, "write")

	if (update.Env != nil || update.Meta != nil || update.Inherits != nil) && !canWrite {
		return api.Err("Unauthorized", 403)
	}
	check := func(perm string) error {
		if !has(cur, perm) || (!a.SkipTargetChecks && !has(tgt, perm)) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	}
	if update.Env != nil {
		if err := check("read"); err != nil {
			return err
		}
	}
	if update.Meta != nil {
		if err := check("read_meta"); err != nil {
			return err
		}
	}
	if update.Inherits != nil {
		if err := check("read_inherits"); err != nil {
			return err
		}
	}
	if update.Changesets != nil || update.ChangesetsById != nil {
		if err := check("read_history"); err != nil {
			return err
		}
	}

	for inheritsID := range update.InheritanceOverrides {
		override := gc.EnvironmentPermissions(inheritsID, a.UserID)
		if a.Action == "CONNECT_BLOCK" {
			if !has(override, "read") {
				return api.Err("Unauthorized", 403)
			}
		} else if !envWriteShortcut[a.Action] && !has(override, "read") {
			return api.Err("Unauthorized", 403)
		}
	}

	if a.Action != "UPDATE_ENVS" && a.Action != "REDEEM_RECOVERY_KEY" &&
		a.Action != "CREATE_RECOVERY_KEY" && !bodyBoolOf(environment, "upgradedCrypto-2.1.0") {
		return api.Err("2.1.0 crypto upgrade required", 426)
	}

	return nil
}

// authorizeLocalsUpdate mirrors authorizeLocalsEncryptedKeyUpdate.
func authorizeLocalsUpdate(gc *graph.Ctx, a *EnvAuthInfo, update *EnvUpdate,
	envParentID, localsUserID, targetUser, targetDevice string) error {
	if targetUser == "" {
		return api.Err("Unauthorized", 403)
	}
	envParent := gc.G[envParentID]
	if envParent == nil {
		return api.Err("Unauthorized", 403)
	}

	targetRole := gc.G[bodyStrOf(gc.G[targetUser], "orgRoleId")]
	targetOrgPerms := map[string]bool{}
	if targetRole != nil {
		targetOrgPerms = gc.OrgPermissions(bodyStrOf(targetRole, "id"))
	}
	isBlock := bodyStrOf(envParent, "type") == "block"
	curWriteOrgBlock := isBlock && has(a.OrgPermissions, "blocks_write_envs_all")
	tgtReadOrgBlock := isBlock && has(targetOrgPerms, "blocks_read_all")

	if targetDevice != "" {
		deviceLike := gc.G[targetDevice]
		user := gc.G[targetUser]
		if deviceLike == nil && (user == nil || bodyStrOf(user, "type") != "cliUser") {
			return api.Err("Unauthorized", 403)
		}
		if user != nil && bodyStrOf(user, "type") == "cliUser" && targetDevice != "cli" {
			return api.Err("Unauthorized", 403)
		}
		if deviceLike != nil && bodyStrOf(deviceLike, "type") == "recoveryKey" {
			role := gc.G[bodyStrOf(gc.G[targetUser], "orgRoleId")]
			if role == nil || !has(gc.OrgPermissions(bodyStrOf(role, "id")), "org_generate_recovery_key") {
				return api.Err("Unauthorized", 403)
			}
		}
	}

	cur := gc.EnvParentPermissions(envParentID, a.UserID)
	tgt := gc.EnvParentPermissions(envParentID, targetUser)

	ownTargetLocals := targetUser == localsUserID && has(tgt, "app_read_own_locals")
	ownCurLocals := a.UserID == localsUserID && has(cur, "app_read_own_locals")
	if !ownTargetLocals && !ownCurLocals &&
		!((has(cur, "app_write_user_locals") || curWriteOrgBlock) &&
			(has(tgt, "app_read_user_locals") || tgtReadOrgBlock)) {
		return api.Err("Unauthorized", 403)
	}

	if update.Changesets != nil || update.ChangesetsById != nil {
		if !ownTargetLocals && !ownCurLocals &&
			!(has(tgt, "app_read_user_locals_history") || tgtReadOrgBlock) {
			return api.Err("Unauthorized", 403)
		}
	}

	return nil
}

// EnvParamsItems mirrors getEnvParamsTransactionItems for the user key and blob
// halves (generated-envkey branches arrive with the keyable-parents cluster).
// userEncryptedKeys is keys.users, or the newDevice remap the caller resolved.
func EnvParamsItems(action, orgID, encryptedByID string, userEncryptedKeys map[string]map[string]map[string]*DeviceEnvParams,
	p *EnvParams, updatedGraph map[string]*db.Object, now int64) (db.ObjectTransactionItems, error) {
	var items db.ObjectTransactionItems

	for userID, devices := range userEncryptedKeys {
		for deviceID, envParents := range devices {
			for envParentID, dp := range envParents {
				for environmentID, update := range dp.Environments {
					base := KeyParams{UserId: userID, DeviceId: deviceID,
						EnvParentId: envParentID, EnvironmentId: environmentID}
					env := base
					env.BlobType, env.EnvType = "env", "env"
					if update.Env != nil {
						env.EnvPart = "env"
						items.Puts = append(items.Puts, UserEncryptedKeyRow(orgID, encryptedByID, env, update.Env, now))
					}
					if update.Meta != nil {
						env.EnvPart = "meta"
						items.Puts = append(items.Puts, UserEncryptedKeyRow(orgID, encryptedByID, env, update.Meta, now))
					}
					if update.Inherits != nil {
						env.EnvPart = "inherits"
						items.Puts = append(items.Puts, UserEncryptedKeyRow(orgID, encryptedByID, env, update.Inherits, now))
					}
					if update.Changesets != nil {
						cs := base
						cs.BlobType = "changeset"
						items.Puts = append(items.Puts, UserEncryptedKeyRow(orgID, encryptedByID, cs, update.Changesets, now))
					}
					for inheritsID, data := range update.InheritanceOverrides {
						io := base
						io.BlobType, io.EnvType, io.EnvPart, io.InheritsEnvironmentId = "env", "inheritanceOverrides", "env", inheritsID
						items.Puts = append(items.Puts, UserEncryptedKeyRow(orgID, encryptedByID, io, data, now))
					}
				}
				for localsUserID, update := range dp.Locals {
					environmentID := envParentID + "|" + localsUserID
					base := KeyParams{UserId: userID, DeviceId: deviceID,
						EnvParentId: envParentID, EnvironmentId: environmentID,
						BlobType: "env", EnvType: "localOverrides"}
					if update.Env != nil {
						base.EnvPart = "env"
						items.Puts = append(items.Puts, UserEncryptedKeyRow(orgID, encryptedByID, base, update.Env, now))
					}
					if update.Meta != nil {
						base.EnvPart = "meta"
						items.Puts = append(items.Puts, UserEncryptedKeyRow(orgID, encryptedByID, base, update.Meta, now))
					}
					if update.Changesets != nil {
						cs := KeyParams{UserId: userID, DeviceId: deviceID,
							EnvParentId: envParentID, EnvironmentId: environmentID, BlobType: "changeset"}
						items.Puts = append(items.Puts, UserEncryptedKeyRow(orgID, encryptedByID, cs, update.Changesets, now))
					}
				}
			}
		}
	}

	if p.Blobs == nil {
		return items, nil
	}

	newChangesetID := map[string]string{}
	changesetID := func(environmentID string) string {
		if id, ok := newChangesetID[environmentID]; ok {
			return id
		}
		id := uid.New()
		newChangesetID[environmentID] = id
		return id
	}

	for envParentID, pb := range p.Blobs {
		envParent := updatedGraph[envParentID]
		isBlock := envParent != nil && bodyStrOf(envParent, "type") == "block"
		addBlob := func(p KeyParams, data json.RawMessage, createdByID string, createdAt int64, changesetID string) {
			row := EncryptedBlobRow(orgID, encryptedByID, p, data, now, createdByID, createdAt, changesetID)
			if isBlock {
				row.Body["blockId"] = envParentID
			}
			items.Puts = append(items.Puts, row)
		}

		for environmentID, update := range pb.Environments {
			if !blobsAttrsPresent(update, action, p.UpgradeCrypto) {
				return items, api.Err("Missing required blobs", 500)
			}
			environment := updatedGraph[environmentID]
			envType := "env"
			if environment != nil && bodyBoolOf(environment, "isSub") {
				envType = "subEnv"
			}
			if update.Env != nil && update.Meta != nil && update.Inherits != nil {
				for _, pm := range []struct {
					part string
					data json.RawMessage
				}{{"env", update.Env}, {"meta", update.Meta}, {"inherits", update.Inherits}} {
					addBlob(KeyParams{EnvParentId: envParentID, EnvironmentId: environmentID,
						BlobType: "env", EnvType: envType, EnvPart: pm.part}, pm.data, "", 0, "")
				}
			}
			for inheritsID, data := range update.InheritanceOverrides {
				addBlob(KeyParams{EnvParentId: envParentID, EnvironmentId: environmentID,
					BlobType: "env", EnvType: "inheritanceOverrides",
					EnvPart: "env", InheritsEnvironmentId: inheritsID}, data, "", 0, "")
			}
			if update.Changesets != nil {
				csID := changesetID(environmentID)
				addBlob(KeyParams{EnvParentId: envParentID, EnvironmentId: environmentID,
					BlobType: "changeset", Id: csID}, update.Changesets, "", 0, csID)
			} else if update.ChangesetsById != nil {
				for csID, entry := range update.ChangesetsById {
					var createdAt int64
					if entry.CreatedAt != nil {
						createdAt = *entry.CreatedAt
					}
					addBlob(KeyParams{EnvParentId: envParentID, EnvironmentId: environmentID,
						BlobType: "changeset", Id: csID}, entry.Data, entry.CreatedById, createdAt, csID)
				}
			}
		}

		for localsUserID, update := range pb.Locals {
			if update.Env == nil || update.Meta == nil ||
				(update.Changesets == nil && update.ChangesetsById == nil) {
				return items, api.Err("Missing required blobs", 500)
			}
			environmentID := envParentID + "|" + localsUserID
			for _, pm := range []struct {
				part string
				data json.RawMessage
			}{{"env", update.Env}, {"meta", update.Meta}} {
				addBlob(KeyParams{EnvParentId: envParentID, EnvironmentId: environmentID,
					BlobType: "env", EnvType: "localOverrides", EnvPart: pm.part}, pm.data, "", 0, "")
			}
			if update.Changesets != nil {
				csID := changesetID(environmentID)
				addBlob(KeyParams{EnvParentId: envParentID, EnvironmentId: environmentID,
					BlobType: "changeset", Id: csID}, update.Changesets, "", 0, csID)
			} else if update.ChangesetsById != nil {
				for csID, entry := range update.ChangesetsById {
					var createdAt int64
					if entry.CreatedAt != nil {
						createdAt = *entry.CreatedAt
					}
					addBlob(KeyParams{EnvParentId: envParentID, EnvironmentId: environmentID,
						BlobType: "changeset", Id: csID}, entry.Data, entry.CreatedById, createdAt, csID)
				}
			}
		}
	}

	return items, nil
}

// ActionEnvParamsItems writes the keys/blobs half of any graph action that
// carries env params (handler.ts getEnvParamsTransactionItems): authorize, write
// user-device and blob rows, write keyable-parent rows (app and block paths),
// and mark the touched generated envkeys' blobsUpdatedAt.
func ActionEnvParamsItems(a *EnvAuthInfo, g map[string]*db.Object, keys *EnvKeys,
	blobs map[string]*EnvParentBlobs, trustChain, pubkey json.RawMessage,
	upgradeCrypto bool, now int64) (db.ObjectTransactionItems, error) {
	var items db.ObjectTransactionItems
	ep := &EnvParams{Keys: keys, Blobs: blobs, EncryptedByTrustChain: trustChain,
		UpgradeCrypto: upgradeCrypto}
	if err := AuthorizeEnvsUpdate(graph.NewCtx(g), a, ep); err != nil {
		return items, err
	}

	var users map[string]map[string]map[string]*DeviceEnvParams
	if keys != nil {
		users = keys.Users
	}
	userItems, err := EnvParamsItems(a.Action, a.OrgID, a.EncryptedByID, users,
		&EnvParams{Keys: keys, Blobs: blobs, UpgradeCrypto: upgradeCrypto}, g, now)
	if err != nil {
		return items, err
	}
	items = db.Merge(items, userItems)

	if keys == nil {
		return items, nil
	}
	writeKeyable := func(blockID, kpID, genID string, update *GeneratedEnvkeyUpdate) {
		gen := g[genID]
		if gen == nil {
			return
		}
		envkeyIDPart, _ := gen.Body["envkeyIdPart"].(string)
		items = db.Merge(items, KeyableParentItems(a.OrgID, envkeyIDPart, kpID,
			genID, update, g, a.EncryptedByID, pubkey, trustChain, now, blockID))
		next := graph.Replace(g, genID)
		next.Body["blobsUpdatedAt"] = now
		next.Body["updatedAt"] = now
		next.UpdatedAt = now
		g[genID] = next
	}
	for kpID, updates := range keys.KeyableParents {
		for genID, update := range updates {
			writeKeyable("", kpID, genID, update)
		}
	}
	for blockID, kps := range keys.BlockKeyableParents {
		for kpID, updates := range kps {
			for genID, update := range updates {
				writeKeyable(blockID, kpID, genID, update)
			}
		}
	}
	return items, nil
}

func bodyStrOf(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

func bodyBoolOf(o *db.Object, k string) bool {
	if o == nil {
		return false
	}
	b, _ := o.Body[k].(bool)
	return b
}

// envParamsSelfHandled are the actions whose handlers translate keys/blobs
// themselves (they remap newDevice recipients or write per-envkey rows).
var envParamsSelfHandled = map[string]bool{
	"CREATE_INVITE": true, "ACCEPT_INVITE": true,
	"CREATE_DEVICE_GRANT": true, "ACCEPT_DEVICE_GRANT": true,
	"CREATE_CLI_USER": true, "CREATE_RECOVERY_KEY": true,
	"REDEEM_RECOVERY_KEY": true, "CONNECT_BLOCK": true,
	"DISCONNECT_BLOCK": true, "UPDATE_ENVS": true,
	"GENERATE_KEY": true, "GRANT_APP_ACCESS": true,
}

// ApplyEnvParamsAction is the central handler.ts env-params block for graph
// actions that do not handle keys/blobs themselves.
func ApplyEnvParamsAction(c *api.Context, actionType string, payload json.RawMessage,
	g map[string]*db.Object, now int64) (db.ObjectTransactionItems, error) {
	var items db.ObjectTransactionItems
	if envParamsSelfHandled[actionType] {
		return items, nil
	}
	var p struct {
		Keys                  *EnvKeys                   `json:"keys"`
		Blobs                 map[string]*EnvParentBlobs `json:"blobs"`
		EncryptedByTrustChain json.RawMessage            `json:"encryptedByTrustChain"`
		UpgradeCrypto         bool                       `json:"upgradeCrypto"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return items, api.Err("invalid payload", 400)
	}
	if p.Keys == nil && p.Blobs == nil {
		return items, nil
	}
	var pubkey json.RawMessage
	if c.Auth.OrgUserDevice != nil {
		pubkey, _ = c.Auth.OrgUserDevice.Body["pubkey"].(json.RawMessage)
	}
	a := &EnvAuthInfo{
		OrgID:          c.OrgID(),
		UserID:         c.UserID(),
		OrgPermissions: c.Auth.OrgPermissions,
		Action:         actionType,
		EncryptedByID:  c.Auth.EncryptedByID(),
	}
	return ActionEnvParamsItems(a, g, p.Keys, p.Blobs,
		p.EncryptedByTrustChain, pubkey, p.UpgradeCrypto, now)
}

func init() { graphaction.EnvParamsApplier = ApplyEnvParamsAction }
