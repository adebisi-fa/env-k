// Package envs ports the env write actions (UPDATE_ENVS and friends).
package envs

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/blob"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
)

// UpdateEnvs is UPDATE_ENVS: the client posts encrypted blobs plus the env
// keys re-encrypted for every permitted device. The graph side stamps the
// updated environments / env parents (setEnvsUpdatedFields); the blob side
// writes the encrypted rows (blob.EnvParamsItems). Authorization runs after
// the graph update, against the updated graph, exactly where handler.ts does
// it — which is why there is no graphaction Authorize hook here.
var UpdateEnvs = graphaction.Handler{
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p blob.EnvParams
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		if p.Keys == nil && p.Blobs == nil {
			return res, nil
		}

		encryptedByID := c.Auth.EncryptedByID()

		if p.Blobs != nil {
			setEnvsUpdatedFields(c, g, p.Blobs, encryptedByID, now)
		}

		a := &blob.EnvAuthInfo{
			OrgID:          c.OrgID(),
			UserID:         c.UserID(),
			OrgPermissions: c.Auth.OrgPermissions,
			Action:         "UPDATE_ENVS",
			EncryptedByID:  encryptedByID,
		}
		if err := blob.AuthorizeEnvsUpdate(graph.NewCtx(g), a, &p); err != nil {
			return res, err
		}

		// handler.ts writes the env-params rows for every payload that carries
		// keys/blobs, independent of whether the graph changed.
		var pubkey json.RawMessage
		if c.Auth.OrgUserDevice != nil {
			pubkey, _ = c.Auth.OrgUserDevice.Body["pubkey"].(json.RawMessage)
		}
		a.EncryptedByID = encryptedByID
		items, err := blob.ActionEnvParamsItems(a, g, p.Keys, p.Blobs,
			p.EncryptedByTrustChain, pubkey, p.UpgradeCrypto, now)
		if err != nil {
			return res, err
		}
		res.Items = items
		res.LogTargets = updateEnvsLogTargets(c, g, &p)
		// keyable-parent rows (app and block paths) are written by
		// blob.ActionEnvParamsItems above, which resolves each generated
		// envkey's envkeyIdPart from the graph, exactly as the TS does.
		return res, nil
	},
}

// usersOf returns keys.users (nil-safe).

func usersOf(p *blob.EnvParams) map[string]map[string]map[string]*blob.DeviceEnvParams {
	if p.Keys == nil {
		return nil
	}
	return p.Keys.Users
}

// setEnvsUpdatedFields mirrors graph.setEnvsUpdatedFields: stamp envUpdatedAt /
// encryptedById on updated environments and the derived envParent timestamps,
// and report whether anything changed (the graph diff gate). Objects are
// replaced, never edited in place, so the prev/next snapshot diff sees it.
func setEnvsUpdatedFields(c *api.Context, g map[string]*db.Object, blobs map[string]*blob.EnvParentBlobs,
	encryptedByID string, now int64) bool {
	touched := false
	for envParentID, pb := range blobs {
		if g[envParentID] == nil {
			continue
		}
		envParent := graph.Replace(g, envParentID)
		parentChanged := false

		for environmentID, update := range pb.Environments {
			if update.Env == nil || g[environmentID] == nil {
				continue
			}
			environment := graph.Replace(g, environmentID)
			environment.Body["envUpdatedAt"] = now
			environment.Body["encryptedById"] = encryptedByID
			environment.Body["updatedAt"] = now
			if b, _ := environment.Body["upgradedCrypto-2.1.0"].(bool); !b {
				environment.Body["upgradedCrypto-2.1.0"] = true
			}
			environment.UpdatedAt = now
			g[environmentID] = environment

			envParent.Body["envsUpdatedAt"] = now
			envParent.Body["envsOrLocalsUpdatedAt"] = now
			envParent.Body["updatedAt"] = now
			parentChanged = true
			touched = true
		}

		for localsUserID := range pb.Locals {
			setNested(envParent, "localsUpdatedAtByUserId", localsUserID, now)
			envParent.Body["localsUpdatedAt"] = now
			envParent.Body["envsOrLocalsUpdatedAt"] = now
			setNested(envParent, "localsEncryptedBy", localsUserID, encryptedByID)
			envParent.Body["updatedAt"] = now
			envParent.Body["localsRequireReinit"] = false
			parentChanged = true
			touched = true
		}

		if parentChanged {
			envParent.UpdatedAt = now
			g[envParentID] = envParent
		}
	}

	// the org carries the crypto-upgrade flag once every environment has it
	allUpgraded := true
	for _, o := range graph.GraphTypes(g)["environments"] {
		if b, _ := o.Body["upgradedCrypto-2.1.0"].(bool); !b {
			allUpgraded = false
			break
		}
	}
	if allUpgraded {
		orgID, _ := g[c.OrgID()].Body["id"].(string)
		org := graph.Replace(g, orgID)
		org.Body["upgradedCrypto-2.1.0"] = true
		g[orgID] = org
	}

	return touched
}

// setNested writes into a body map field, copying it first so the prev snapshot
// keeps its own view.
func setNested(o *db.Object, field, key string, val any) {
	nested, _ := o.Body[field].(map[string]any)
	cp := make(map[string]any, len(nested)+1)
	for k, v := range nested {
		cp[k] = v
	}
	cp[key] = val
	o.Body[field] = cp
}

// updateEnvsLogTargets mirrors the logTargetIds envs.ts builds while walking
// payload.blobs: env parents, environment roles, sub-env composites, locals
// markers/users and the keyable parents behind locals; keys.users adds the
// target user/device so user-scoped log queries find the action.
func updateEnvsLogTargets(c *api.Context, g map[string]*db.Object, p *blob.EnvParams) []string {
	ids := map[string]bool{}
	add := func(v string) {
		if v != "" {
			ids[v] = true
		}
	}
	if p.Blobs != nil {
		for envParentID, pb := range p.Blobs {
			add(envParentID)
			for envID, update := range pb.Environments {
				env := g[envID]
				if update.Env != nil && env != nil {
					add(bodyStrOf(env, "environmentRoleId"))
					if bodyBoolOf(env, "isSub") {
						add(graph.EnvironmentCompositeID(env))
					}
				}
			}
			for localsUserID := range pb.Locals {
				add("locals")
				add(localsUserID)
			}
		}
	}
	if p.Keys != nil {
		for kpID := range p.Keys.KeyableParents {
			add(kpID)
		}
		for _, kps := range p.Keys.BlockKeyableParents {
			for kpID := range kps {
				add(kpID)
			}
		}
		for userID, devices := range p.Keys.Users {
			add(userID)
			for deviceID := range devices {
				add(deviceID)
			}
		}
	}
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	return out
}
