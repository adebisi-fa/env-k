package envs

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/blob"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// GenerateKey handles GENERATE_KEY: the generated envkey object for a server or
// local key, replacing any existing one for the same keyable parent, plus the
// env material encrypted for the envkey (keys.keyableParents).
var GenerateKey = graphaction.Handler{
	ClearOrphanedLocals: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			KeyableParentId string `json:"keyableParentId"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).CanGenerateKey(c.UserID(), p.KeyableParentId) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			AppId                 string                          `json:"appId"`
			EnvkeyIdPart          string                          `json:"envkeyIdPart"`
			EncryptedPrivkey      json.RawMessage                 `json:"encryptedPrivkey"`
			KeyableParentId       string                          `json:"keyableParentId"`
			KeyableParentType     string                          `json:"keyableParentType"`
			Pubkey                json.RawMessage                 `json:"pubkey"`
			SignedTrustedRoot     json.RawMessage                 `json:"signedTrustedRoot"`
			V1Payload             json.RawMessage                 `json:"v1Payload"`
			Keys                  *blob.EnvKeys                   `json:"keys"`
			Blobs                 map[string]*blob.EnvParentBlobs `json:"blobs"`
			EncryptedByTrustChain json.RawMessage                 `json:"encryptedByTrustChain"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		kp := g[p.KeyableParentId]
		if kp == nil {
			return res, api.Err("Unauthorized", 403)
		}
		env := g[bodyStrOf(kp, "environmentId")]
		orgID := c.OrgID()

		// one active generated envkey per keyable parent: delete the old one
		var existing *db.Object
		for _, o := range graph.GraphTypes(g)["generatedEnvkeys"] {
			if bodyStrOf(o, "keyableParentId") == p.KeyableParentId && o.DeletedAt == nil {
				existing = o
				break
			}
		}
		if existing != nil {
			graph.DeleteGraphObjects(g, []string{bodyStrOf(existing, "id")}, now)
		}

		id := uid.New()
		envkeyIDPart := p.EnvkeyIdPart
		short := envkeyIDPart
		if len(short) > 6 {
			short = short[:6]
		}
		body := map[string]any{
			"type": "generatedEnvkey", "id": id,
			"appId":                p.AppId,
			"envkeyIdPart":         envkeyIDPart,
			"keyableParentId":      p.KeyableParentId,
			"keyableParentType":    p.KeyableParentType,
			"environmentId":        bodyStrOf(kp, "environmentId"),
			"trustedRootUpdatedAt": now,
			"envkeyShort":          short,
			"envkeyIdPartHash":     crypto.Sha256(envkeyIDPart),
			"creatorId":            c.UserID(),
			"signedById":           c.UserID(),
			"pubkeyId":             crypto.GetPubkeyHashRaw(p.Pubkey),
			"pubkeyUpdatedAt":      now,
			"blobsUpdatedAt":       now,
			"createdAt":            now,
			"updatedAt":            now,
		}
		if len(p.EncryptedPrivkey) > 0 {
			body["encryptedPrivkey"] = p.EncryptedPrivkey
		}
		if len(p.Pubkey) > 0 {
			body["pubkey"] = p.Pubkey
		}
		if len(p.SignedTrustedRoot) > 0 {
			body["signedTrustedRoot"] = p.SignedTrustedRoot
		}
		if org := g[orgID]; org != nil && bodyBoolOf(org, "importedFromV1") &&
			bodyNum(org, "startedOrgImportAt") > 0 && bodyNum(org, "finishedOrgImportAt") == 0 &&
			len(p.V1Payload) > 0 {
			body["v1Payload"] = p.V1Payload
		}
		if devID := c.Auth.DeviceID(); devID != "" {
			body["creatorDeviceId"] = devID
			body["signedById"] = devID
		}
		if bodyStrOf(kp, "type") == "localKey" {
			body["userId"] = bodyStrOf(kp, "userId")
			body["deviceId"] = bodyStrOf(kp, "deviceId")
		}
		allowed := graph.NewCtx(g).AppAllowedIPs(p.AppId, bodyStrOf(env, "environmentRoleId"))
		if allowed != nil {
			body["allowedIps"] = allowed
		}
		graph.Put(g, graphkey.GeneratedEnvkey(orgID, p.AppId, envkeyIDPart), body, now)

		// org counters: a server envkey bumps serverEnvkeyCount, any key marks
		// generatedAnyEnvkey (generateKey)
		org := graph.Replace(g, orgID)
		if p.KeyableParentType == "server" {
			n, _ := org.Body["serverEnvkeyCount"].(float64)
			org.Body["serverEnvkeyCount"] = int64(n) + 1
			org.Body["generatedAnyEnvkey"] = true
			org.Body["updatedAt"] = now
		}
		g[orgID] = org

		res.LogTargets = envLogTargets(g, bodyStrOf(kp, "environmentId"), id, p.KeyableParentId)
		if bodyStrOf(kp, "type") == "localKey" {
			res.LogTargets = append(res.LogTargets, "locals")
		}
		res.HandlerContext = map[string]any{"type": "GENERATE_KEY", "createdId": id}
		if existing != nil {
			res.Items.HardDeleteScopes = []db.Scope{{Pkey: "envkey|" + bodyStrOf(existing, "envkeyIdPart")}}
		}

		// env material encrypted for the envkey, then the same authorizeEnvsUpdate
		// the TS runs against the updated graph. Blobs are authorized too: writing
		// them is a separate permission surface (the TS authorizes the whole
		// payload, keys and blobs).
		if p.Keys != nil || p.Blobs != nil {
			ep := &blob.EnvParams{Keys: p.Keys, Blobs: p.Blobs,
				EncryptedByTrustChain: p.EncryptedByTrustChain}
			encByID := c.Auth.EncryptedByID()
			a := &blob.EnvAuthInfo{OrgID: orgID, UserID: c.UserID(),
				OrgPermissions: c.Auth.OrgPermissions, Action: "GENERATE_KEY", EncryptedByID: encByID}
			if err := blob.AuthorizeEnvsUpdate(graph.NewCtx(g), a, ep); err != nil {
				return res, err
			}
			// the action also carries the encrypted env blobs for the keyable
			// parent; process them once (the keys half is per-envkey below)
			epBlobs := &blob.EnvParams{Blobs: p.Blobs, Keys: &blob.EnvKeys{}}
			blobItems, err := blob.EnvParamsItems("GENERATE_KEY", orgID, encByID, nil, epBlobs, g, now)
			if err != nil {
				return res, err
			}
			res.Items = db.Merge(res.Items, blobItems)
		}
		if p.Keys != nil {
			encByID := c.Auth.EncryptedByID()
			var pubkey json.RawMessage
			if c.Auth.OrgUserDevice != nil {
				pubkey, _ = c.Auth.OrgUserDevice.Body["pubkey"].(json.RawMessage)
			}
			for kpID, updates := range p.Keys.KeyableParents {
				for _, update := range updates {
					items := blob.KeyableParentItems(orgID, envkeyIDPart, kpID, id, update, g,
						encByID, pubkey, p.EncryptedByTrustChain, now, "")
					res.Items = db.Merge(res.Items, items)
				}
			}
			for blockID, kps := range p.Keys.BlockKeyableParents {
				for kpID, updates := range kps {
					for _, update := range updates {
						items := blob.KeyableParentItems(orgID, envkeyIDPart, kpID, id, update, g,
							encByID, pubkey, p.EncryptedByTrustChain, now, blockID)
						res.Items = db.Merge(res.Items, items)
					}
				}
			}
		}
		return res, nil
	},
}
