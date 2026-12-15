// Package devices ports the device-grant graph actions.
package devices

import (
	"encoding/json"
	"log"
	"strings"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/blob"
	"github.com/envkey/envkey/public/app/server/internal/crypto"
	"github.com/envkey/envkey/public/app/server/internal/db"
	srvmail "github.com/envkey/envkey/public/app/server/internal/email"
	"github.com/envkey/envkey/public/app/server/internal/graph"
	"github.com/envkey/envkey/public/app/server/internal/graphaction"
	"github.com/envkey/envkey/public/app/server/internal/graphkey"
	"github.com/envkey/envkey/public/app/server/internal/uid"
)

// CreateDeviceGrant handles CREATE_DEVICE_GRANT: the grant a signed-in user
// issues so a colleague can add a device, plus the pointer row the grantee's
// email token resolves to.
var CreateDeviceGrant = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			GranteeId string `json:"granteeId"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		// The community license reports maxDevices -1, so the device cap the TS
		// authorizer checks never binds here; the license is static.
		if !graph.NewCtx(g).CanCreateDeviceGrant(c.UserID(), p.GranteeId) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},

	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			GranteeId    string        `json:"granteeId"`
			IdentityHash string        `json:"identityHash"`
			Keys         *blob.EnvKeys `json:"keys"`
		}
		// raw per key so crypto material is stored byte-for-byte as the client sent
		// it (and hashed that way), not re-serialised
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		if err := json.Unmarshal(payload, &raw); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		granteeID := p.GranteeId
		target := g[granteeID]
		if target == nil {
			return res, api.Err("Unauthorized", 403)
		}
		orgID := c.OrgID()

		// an expired grant for the same user is replaced, not kept alongside
		var expiredIDs []string
		for _, dg := range graph.ExpiredDeviceGrantsByGrantee(g, now)[granteeID] {
			expiredIDs = append(expiredIDs, dg.Body["id"].(string))
		}
		// ponytail: the TS also queues hardDeleteEncryptedKeyParams for the
		// replaced grants; the encrypted-key delete branch is unported, so those
		// rows linger until it lands. Port with the encrypted-key cluster.
		graph.DeleteGraphObjects(g, expiredIDs, now)

		token, err := crypto.SecureRandomAlphanumeric(22)
		if err != nil {
			return res, err
		}
		emailToken := "dg_" + token + "_" + crypto.Base58Encode([]byte(c.Host))

		grantID, deviceID := uid.New(), uid.New()
		deviceIDForGrant := ""
		if c.Auth.OrgUserDevice != nil {
			deviceIDForGrant, _ = c.Auth.OrgUserDevice.Body["id"].(string)
		}
		signedByID := deviceIDForGrant
		if signedByID == "" {
			signedByID = c.UserID()
		}
		body := map[string]any{
			"type": "deviceGrant", "id": grantID,
			"orgId":           orgID,
			"deviceId":        deviceID,
			"grantedByUserId": c.UserID(),
			"signedById":      signedByID,
			"pubkeyId":        crypto.GetPubkeyHashRaw(raw["pubkey"]),
			"pubkeyUpdatedAt": now,
			"expiresAt":       now + orgSettingMs(g[orgID], "deviceGrantExpirationMs"),
			"createdAt":       now,
			"updatedAt":       now,
		}
		if deviceIDForGrant != "" {
			body["grantedByDeviceId"] = deviceIDForGrant
		}
		for _, k := range []string{"pubkey", "encryptedPrivkey", "signedTrustedRoot"} {
			if v, ok := raw[k]; ok {
				body[k] = v
			}
		}
		body["granteeId"] = p.GranteeId
		body["identityHash"] = p.IdentityHash
		for _, k := range []string{"provider", "uid", "externalAuthProviderId"} {
			if v, ok := target.Body[k]; ok {
				body[k] = v
			}
		}
		graph.Put(g, graphkey.DeviceGrant(orgID, granteeID, grantID), body, now)

		res.Items.Puts = append(res.Items.Puts, db.Put{
			Pkey: "deviceGrant|" + p.IdentityHash, Skey: emailToken,
			CreatedAt: now, UpdatedAt: now,
			Body: map[string]any{"type": "deviceGrantPointer", "deviceGrantId": grantID,
				"orgId": orgID, "createdAt": now, "updatedAt": now},
		})

		// the grantor re-encrypts envs for the grantee's future device; the
		// rows belong to (granteeId, grantId) until the device exists
		if p.Keys != nil && p.Keys.NewDevice != nil {
			encByID := c.Auth.EncryptedByID()
			ep := &blob.EnvParams{Keys: p.Keys}
			a := &blob.EnvAuthInfo{OrgID: orgID, UserID: c.UserID(),
				OrgPermissions: c.Auth.OrgPermissions, Action: "CREATE_DEVICE_GRANT",
				NewDeviceUser: granteeID, EncryptedByID: encByID}
			if err := blob.AuthorizeEnvsUpdate(graph.NewCtx(g), a, ep); err != nil {
				return res, err
			}
			items, err := blob.EnvParamsItems("CREATE_DEVICE_GRANT", orgID, encByID,
				map[string]map[string]map[string]*blob.DeviceEnvParams{granteeID: {grantID: p.Keys.NewDevice}},
				ep, g, now)
			if err != nil {
				return res, err
			}
			res.Items = db.Merge(res.Items, items)
		}

		// Email the grant token after the grant transaction commits. The accept
		// link is the deployment's own UI and the download link is the envk
		// download page, never upstream.
		if c.Env != nil && c.Env.Email != nil {
			to := bodyStr(target, "email")
			if to != "" {
				org := g[orgID]
				expirationHours := (orgSettingMs(org, "deviceGrantExpirationMs") + 3599999) / 3600000
				subject, body := srvmail.DeviceGrantEmail(
					bodyStr(target, "firstName"),
					deviceInviterDisplayName(g[c.UserID()]),
					bodyStr(org, "name"),
					emailToken,
					deviceGrantUIBase(c.Env, c.Host),
					expirationHours,
				)
				mailer := c.Env.Email
				c.PostCommit = append(c.PostCommit, func() {
					if err := mailer.Send(to, subject, body); err != nil {
						log.Printf("device grant email to %s failed: %v", to, err)
					}
				})
			}
		}
		return res, nil
	},
}

// deviceGrantUIBase mirrors invites.inviteUIBase: UI_BASE_URL when set, else
// the server's own /ui/ mount on the request host.
func deviceGrantUIBase(env *api.Env, host string) string {
	if env != nil {
		if base := strings.TrimSpace(env.UIBaseURL); base != "" {
			return strings.TrimRight(base, "/")
		}
	}
	return "https://" + host + "/ui"
}

// deviceInviterDisplayName renders the inviting org user for the email copy:
// "First Last", else the email on file.
func deviceInviterDisplayName(u *db.Object) string {
	if u == nil {
		return ""
	}
	name := strings.TrimSpace(strings.TrimSpace(bodyStr(u, "firstName")) + " " + strings.TrimSpace(bodyStr(u, "lastName")))
	if name != "" {
		return name
	}
	return bodyStr(u, "email")
}
