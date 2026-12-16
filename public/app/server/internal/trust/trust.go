// Package trust ports the trusted-root and trusted-pubkey revocation actions
// from api/shared/models/crypto.ts and api_handlers/crypto.ts.
package trust

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/crypto"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graph"
	"github.com/envkey/envkey/public/app/server/internal/graphaction"
	"github.com/envkey/envkey/public/app/server/internal/graphkey"
)

func truthy(v any) bool {
	switch n := v.(type) {
	case bool:
		return n
	case float64:
		return n != 0
	case int64:
		return n != 0
	case int:
		return n != 0
	case string:
		return n != ""
	}
	return false
}

func rawPresent(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && string(trimmed) != "null"
}

func copyBody(body map[string]any) map[string]any {
	out := make(map[string]any, len(body)+2)
	for k, v := range body {
		out[k] = v
	}
	return out
}

func putFromObject(o *db.Object, body map[string]any, updatedAt int64, deletedAt *int64) db.Put {
	return db.Put{
		Pkey: o.Pkey, Skey: o.Skey, Body: body, Data: o.Data,
		CreatedAt: o.CreatedAt, UpdatedAt: updatedAt, DeletedAt: deletedAt,
		OrderIndex: o.OrderIndex, SecondaryIndex: o.SecondaryIndex,
		TertiaryIndex: o.TertiaryIndex,
	}
}

// trustedRootItems is the pure core of updateTrustedRoot: validate the loaded
// replacement rows, write the target's signedTrustedRoot, and mark each
// replacement processed for target.id.
func trustedRootItems(target *db.Object, replacements []*db.Object, signedTrustedRoot json.RawMessage, now int64) (db.ObjectTransactionItems, error) {
	items := db.ObjectTransactionItems{}
	if len(replacements) == 0 {
		return items, api.Err("Root pubkey replacement missing", 404)
	}
	targetID, _ := target.Body["id"].(string)
	updates := make([]db.KeyUpdate, 0, len(replacements))
	for _, replacement := range replacements {
		if replacement == nil || (replacement.DeletedAt != nil && *replacement.DeletedAt > 0) ||
			truthy(replacement.Body["deletedAt"]) {
			return db.ObjectTransactionItems{}, api.Err(
				"Root pubkey already processed or not valid for this user / device", 400)
		}
		processed, _ := replacement.Body["processedAtById"].(map[string]any)
		v, ok := processed[targetID]
		if b, isBool := v.(bool); !ok || !isBool || b {
			return db.ObjectTransactionItems{}, api.Err(
				"Root pubkey already processed or not valid for this user / device", 400)
		}
		nextProcessed := make(map[string]any, len(processed)+1)
		for k, val := range processed {
			nextProcessed[k] = val
		}
		nextProcessed[targetID] = now
		allProcessed := true
		for _, val := range nextProcessed {
			if !truthy(val) {
				allProcessed = false
				break
			}
		}
		body := copyBody(replacement.Body)
		body["processedAtById"] = nextProcessed
		body["updatedAt"] = now
		delete(body, "deletedAt")
		var deletedAt *int64
		if allProcessed {
			t := now
			deletedAt = &t
		}
		updates = append(updates, db.KeyUpdate{
			Key: db.DbKey{Pkey: replacement.Pkey, Skey: replacement.Skey},
			Obj: putFromObject(replacement, body, now, deletedAt),
		})
	}

	targetBody := copyBody(target.Body)
	if len(signedTrustedRoot) > 0 {
		targetBody["signedTrustedRoot"] = signedTrustedRoot
	}
	targetBody["trustedRootUpdatedAt"] = now
	items.Puts = append(items.Puts, putFromObject(target, targetBody, target.UpdatedAt, nil))
	items.Updates = append(items.Updates, updates...)
	return items, nil
}

// UpdateTrustedRoot mirrors api/shared/src/models/crypto.ts::updateTrustedRoot.
func UpdateTrustedRoot(c *api.Context, orgID string, target *db.Object, replacementIDs []string,
	signedTrustedRoot json.RawMessage, now int64) (db.ObjectTransactionItems, error) {
	if target == nil {
		return db.ObjectTransactionItems{}, api.Err("Unauthorized", 401)
	}
	seen := map[string]bool{}
	var replacements []*db.Object
	for _, id := range replacementIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		row, err := db.GetDB(c.Ctx, c.Tx, graphkey.RootPubkeyReplacement(orgID, id), nil, "")
		if err != nil {
			return db.ObjectTransactionItems{}, err
		}
		if row != nil {
			replacements = append(replacements, row)
		}
	}
	return trustedRootItems(target, replacements, signedTrustedRoot, now)
}

// UpdateTrustedRootPubkey handles UPDATE_TRUSTED_ROOT_PUBKEY.
var UpdateTrustedRootPubkey = api.Handler(func(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p struct {
		SignedTrustedRoot json.RawMessage `json:"signedTrustedRoot"`
		ReplacementIds    []string        `json:"replacementIds"`
	}
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}
	var target *db.Object
	if c.Auth.Type == "tokenAuthContext" {
		target = c.Auth.OrgUserDevice
	} else {
		target = c.Auth.User
	}
	items, err := UpdateTrustedRoot(c, c.OrgID(), target, p.ReplacementIds, p.SignedTrustedRoot, c.Now)
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	return map[string]any{"type": "success"}, items, nil
})

func activeObject(g map[string]*db.Object, id, typ string) *db.Object {
	o := g[id]
	if o == nil || (o.DeletedAt != nil && *o.DeletedAt > 0) || truthy(o.Body["deletedAt"]) {
		return nil
	}
	if typ != "" {
		t, _ := o.Body["type"].(string)
		if t != typ {
			return nil
		}
	}
	return o
}

// RevokeTrustedPubkeys handles REVOKE_TRUSTED_PUBKEYS.
var RevokeTrustedPubkeys = graphaction.Handler{
	ClearOrphanedLocals: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			ByRequestId             map[string]string `json:"byRequestId"`
			ReplacingRootTrustChain json.RawMessage   `json:"replacingRootTrustChain"`
			SignedTrustedRoot       json.RawMessage   `json:"signedTrustedRoot"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if len(p.ByRequestId) == 0 {
			return api.Err("Unauthorized", 403)
		}
		ctx := graph.NewCtx(g)
		permitted := map[string]bool{}
		for _, o := range ctx.PermittedObjects(c.UserID(), c.Auth.DeviceID()) {
			permitted[bodyStr(o, "id")] = true
		}
		requestIDs := make([]string, 0, len(p.ByRequestId))
		for requestID := range p.ByRequestId {
			requestIDs = append(requestIDs, requestID)
		}
		sort.Strings(requestIDs)
		replacingRoot := false
		for _, requestID := range requestIDs {
			targetID := p.ByRequestId[requestID]
			if !permitted[requestID] || !permitted[targetID] {
				return api.Err("Unauthorized", 403)
			}
			target := activeObject(g, targetID, "orgUserDevice")
			if target == nil {
				target = activeObject(g, targetID, "cliUser")
			}
			if target == nil {
				return api.Err("Unauthorized", 403)
			}
			if truthy(target.Body["isRoot"]) {
				replacingRoot = true
			}
			if !ctx.CanRevokeTrustedUserPubkey(c.UserID(), targetID) {
				return api.Err("Unauthorized", 403)
			}
		}
		if replacingRoot && (!rawPresent(p.ReplacingRootTrustChain) || !rawPresent(p.SignedTrustedRoot)) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			ByRequestId   map[string]string          `json:"byRequestId"`
			SignedPubkeys map[string]json.RawMessage `json:"signedPubkeys"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		currentAuthID := c.UserID()
		if c.Auth.Type == "tokenAuthContext" && c.Auth.OrgUserDevice != nil {
			if id, ok := c.Auth.OrgUserDevice.Body["id"].(string); ok {
				currentAuthID = id
			}
		}
		signedIDs := make([]string, 0, len(p.SignedPubkeys))
		for id := range p.SignedPubkeys {
			signedIDs = append(signedIDs, id)
		}
		sort.Strings(signedIDs)
		for _, id := range signedIDs {
			obj := g[id]
			if obj == nil {
				continue
			}
			if _, ok := obj.Body["pubkey"]; !ok {
				continue
			}
			if _, ok := obj.Body["signedById"]; !ok {
				continue
			}
			next := graph.Replace(g, id)
			reSigned := p.SignedPubkeys[id]
			next.Body["pubkey"] = reSigned
			next.Body["pubkeyId"] = crypto.GetPubkeyHashRaw(reSigned)
			next.Body["pubkeyUpdatedAt"] = now
			next.Body["signedById"] = currentAuthID
			next.Body["updatedAt"] = now
			next.UpdatedAt = now
			g[id] = next
		}

		toDelete := map[string]bool{}
		requestIDs := make([]string, 0, len(p.ByRequestId))
		for requestID := range p.ByRequestId {
			requestIDs = append(requestIDs, requestID)
		}
		sort.Strings(requestIDs)
		for _, requestID := range requestIDs {
			targetID := p.ByRequestId[requestID]
			ctx := graph.NewCtx(g)
			if !ctx.DeviceIsImmediatelyDeletable(targetID) {
				return res, errors.New("All of device's envs / signed pubkeys weren't successfully cleared out")
			}
			toDelete[targetID] = true
			target := g[targetID]
			if target == nil {
				return res, errors.New("device target missing")
			}
			userID, _ := target.Body["id"].(string)
			if t, _ := target.Body["type"].(string); t == "orgUserDevice" {
				userID, _ = target.Body["userId"].(string)
			}
			user := g[userID]
			if user != nil && truthy(user.Body["deactivatedAt"]) {
				if !ctx.UserIsImmediatelyDeletable(userID) {
					return res, errors.New("All of user's envs / signed pubkeys weren't successfully cleared out")
				}
				toDelete[userID] = true
				for _, inv := range graph.GraphTypes(g)["invites"] {
					if bodyStr(inv, "inviteeId") == userID && !truthy(inv.Body["acceptedAt"]) {
						toDelete[bodyStr(inv, "id")] = true
					}
				}
				for _, dg := range graph.GraphTypes(g)["deviceGrants"] {
					if bodyStr(dg, "granteeId") == userID && !truthy(dg.Body["acceptedAt"]) {
						toDelete[bodyStr(dg, "id")] = true
					}
				}
			}
		}
		for requestID := range p.ByRequestId {
			toDelete[requestID] = true
		}
		ids := make([]string, 0, len(toDelete))
		for id := range toDelete {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		graph.DeleteGraphObjects(g, ids, now)
		res.LogTargets = []string{}
		return res, nil
	},
}

func bodyStr(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}
