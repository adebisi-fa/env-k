// Package recovery ports the account-recovery-key actions: create, load (with an
// emailed confirmation token) and redeem into a fresh device session.
package recovery

import (
	"encoding/json"
	"log"
	"time"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/blob"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	srvmail "github.com/envkey/envkey/public/app/server-go/internal/email"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// activeRecoveryKeyForUser returns the user's live recovery key.
func activeRecoveryKeyForUser(g map[string]*db.Object, userID string) *db.Object {
	for _, rk := range graph.GraphTypes(g)["recoveryKeys"] {
		if bodyStr(rk, "userId") == userID && rk.DeletedAt == nil {
			return rk
		}
	}
	return nil
}

// CreateRecoveryKey handles CREATE_RECOVERY_KEY: replaces the caller's recovery
// key and points the identity hash at the new one.
var CreateRecoveryKey = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !c.Auth.OrgPermissions["org_generate_recovery_key"] {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			RecoveryKey struct {
				IdentityHash     string          `json:"identityHash"`
				EncryptedPrivkey json.RawMessage `json:"encryptedPrivkey"`
				Pubkey           json.RawMessage `json:"pubkey"`
			} `json:"recoveryKey"`
			SignedTrustedRoot     json.RawMessage `json:"signedTrustedRoot"`
			Keys                  *blob.EnvKeys   `json:"keys"`
			EncryptedByTrustChain json.RawMessage `json:"encryptedByTrustChain"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		orgID, userID := c.OrgID(), c.UserID()
		if active := activeRecoveryKeyForUser(g, userID); active != nil {
			graph.DeleteGraphObjects(g, []string{bodyStr(active, "id")}, now)
			res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
				db.Scope{Pkey: "encryptedKeys|" + orgID + "|" + userID + "|" + bodyStr(active, "id"), PkeyPrefix: true})
		}
		id := uid.New()
		body := map[string]any{
			"type": "recoveryKey", "id": id,
			"userId": userID, "deviceId": uid.New(),
			"identityHash":    p.RecoveryKey.IdentityHash,
			"pubkey":          p.RecoveryKey.Pubkey,
			"pubkeyId":        crypto.GetPubkeyHashRaw(p.RecoveryKey.Pubkey),
			"pubkeyUpdatedAt": now,
			"creatorDeviceId": c.Auth.DeviceID(),
			"signedById":      c.Auth.DeviceID(),
			"createdAt":       now, "updatedAt": now,
		}
		if len(p.RecoveryKey.EncryptedPrivkey) > 0 {
			body["encryptedPrivkey"] = p.RecoveryKey.EncryptedPrivkey
		}
		if len(p.SignedTrustedRoot) > 0 {
			body["signedTrustedRoot"] = p.SignedTrustedRoot
		}
		graph.Put(g, graphkey.RecoveryKey(orgID, userID, id), body, now)

		res.Items.Puts = append(res.Items.Puts, db.Put{
			Pkey: "recoveryKey|" + p.RecoveryKey.IdentityHash, Skey: "recoveryKeyPointer",
			CreatedAt: now, UpdatedAt: now,
			Body: map[string]any{"type": "recoveryKeyPointer", "orgId": orgID,
				"recoveryKeyId": id, "createdAt": now, "updatedAt": now},
		})
		res.HandlerContext = map[string]any{"type": "CREATE_RECOVERY_KEY", "createdId": id}

		// the client pre-encrypts envs for the recovery key as keys.newDevice;
		// they belong to (user, recoveryKey id) per the CREATE_RECOVERY_KEY branch
		if p.Keys != nil && p.Keys.NewDevice != nil {
			encByID := c.Auth.DeviceID()
			ep := &blob.EnvParams{Keys: p.Keys, EncryptedByTrustChain: p.EncryptedByTrustChain}
			a := &blob.EnvAuthInfo{OrgID: orgID, UserID: userID,
				OrgPermissions: c.Auth.OrgPermissions, Action: "CREATE_RECOVERY_KEY",
				NewDeviceUser: userID, EncryptedByID: encByID}
			if err := blob.AuthorizeEnvsUpdate(graph.NewCtx(g), a, ep); err != nil {
				return res, err
			}
			items, err := blob.EnvParamsItems("CREATE_RECOVERY_KEY", orgID, encByID,
				map[string]map[string]map[string]*blob.DeviceEnvParams{userID: {id: p.Keys.NewDevice}},
				ep, g, now)
			if err != nil {
				return res, err
			}
			res.Items = db.Merge(res.Items, items)
		}
		return res, nil
	},
}

// LoadRecoveryKey handles LOAD_RECOVERY_KEY: the first call emails a confirmation
// token (requiresEmailAuthError); with the token it returns the org's envs.
var LoadRecoveryKey = graphaction.Handler{
	ResponseType:            "loadedRecoveryKey",
	SkipGraphUpdatedAtCheck: true,
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !c.Auth.OrgPermissions["org_generate_recovery_key"] ||
			activeRecoveryKeyForUser(g, c.UserID()) == nil {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var p struct {
			EmailToken string `json:"emailToken"`
		}
		json.Unmarshal(payload, &p)
		active := activeRecoveryKeyForUser(g, c.UserID())
		key := graph.Replace(g, bodyStr(active, "id"))

		if p.EmailToken == "" {
			token, err := crypto.SecureRandomAlphanumeric(22)
			if err != nil {
				return graphaction.Result{}, err
			}
			key.Body["emailToken"] = token
			key.Body["updatedAt"] = now
			key.UpdatedAt = now
			g[bodyStr(active, "id")] = key
			// TS sends the confirmation mail as a postUpdateAction; same here,
			// after commit (nil sender is a no-op).
			mailer, to := c.Env.Email, bodyStr(c.Auth.User, "email")
			subject, body := srvmail.RecoveryEmail(
				bodyStr(c.Auth.User, "firstName"), bodyStr(c.Auth.Org, "name"), token)
			c.PostCommit = append(c.PostCommit, func() {
				if err := mailer.Send(to, subject, body); err != nil {
					log.Printf("recovery email to %s failed: %v", to, err)
				}
			})
			return graphaction.Result{HandlerContext: map[string]any{
				"type": "requiresEmailAuth", "email": c.Auth.User.Body["email"],
			}}, nil
		}
		if bodyStr(key, "emailToken") == "" ||
			crypto.Sha256(p.EmailToken) != crypto.Sha256(bodyStr(key, "emailToken")) {
			return graphaction.Result{}, api.Err("not found", 404)
		}
		keysOnly := api.VersionGTE(c.Action.Meta.Client.ClientVersion, "2.2.0")
		resp, err := blob.ResolveAll(c, g, keysOnly)
		if err != nil {
			return graphaction.Result{}, err
		}
		return graphaction.Result{HandlerContext: map[string]any{
			"type":        "loadedRecoveryKey",
			"recoveryKey": key,
			"envs":        map[string]any{"keys": resp.EnvKeys, "blobs": resp.EnvBlobs},
			"changesets":  map[string]any{"keys": resp.CsKeys, "blobs": resp.CsBlobs},
		}}, nil
	},
	Response: func(c *api.Context, g map[string]*db.Object, hc map[string]any, userGraph map[string]map[string]any, graphUpdatedAt, now int64) any {
		if hc["type"] == "requiresEmailAuth" {
			return map[string]any{
				"type": "requiresEmailAuthError", "email": hc["email"],
				"error": true, "errorStatus": 422, "errorReason": "Email auth required",
			}
		}
		key, _ := hc["recoveryKey"].(*db.Object)
		resp := map[string]any{
			"type": "loadedRecoveryKey", "orgId": c.OrgID(),
			"graph": userGraph, "graphUpdatedAt": graphUpdatedAt,
			"envs": hc["envs"], "changesets": hc["changesets"],
			"signedTrustedRoot": key.Body["signedTrustedRoot"],
			"timestamp":         now,
		}
		resp["recoveryKey"] = pickMap(key.Body, "pubkey", "encryptedPrivkey", "userId",
			"deviceId", "creatorDeviceId")
		return resp
	},
}

// RedeemRecoveryKey handles REDEEM_RECOVERY_KEY: confirms the emailed token,
// creates the replacement device (deactivating the old ones) and its session.
var RedeemRecoveryKey = graphaction.Handler{
	ResponseType: "tokenSession",
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !c.Auth.OrgPermissions["org_generate_recovery_key"] ||
			activeRecoveryKeyForUser(g, c.UserID()) == nil {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			EmailToken string `json:"emailToken"`
			Device     struct {
				Name              string          `json:"name"`
				Pubkey            json.RawMessage `json:"pubkey"`
				SignedTrustedRoot json.RawMessage `json:"signedTrustedRoot"`
			} `json:"device"`
			Keys *blob.EnvKeys `json:"keys"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		orgID, userID := c.OrgID(), c.UserID()
		active := activeRecoveryKeyForUser(g, userID)
		if p.EmailToken == "" || bodyStr(active, "emailToken") == "" ||
			crypto.Sha256(p.EmailToken) != crypto.Sha256(bodyStr(active, "emailToken")) {
			return res, api.Err("not found", 404)
		}
		deviceID := bodyStr(active, "deviceId")
		deviceBody := map[string]any{
			"type": "orgUserDevice", "id": deviceID,
			"userId": userID, "name": p.Device.Name,
			"pubkey": p.Device.Pubkey, "pubkeyId": crypto.GetPubkeyHashRaw(p.Device.Pubkey),
			"pubkeyUpdatedAt": now, "trustedRootUpdatedAt": now,
			"approvedByType": "recoveryKey", "recoveryKeyId": bodyStr(active, "id"),
			"approvedAt": now, "createdAt": now, "updatedAt": now,
		}
		if len(p.Device.SignedTrustedRoot) > 0 {
			deviceBody["signedTrustedRoot"] = p.Device.SignedTrustedRoot
		}
		graph.Put(g, graphkey.OrgUserDevice(orgID, userID, deviceID), deviceBody, now)

		token, err := crypto.SecureRandomAlphanumeric(22)
		if err != nil {
			return res, err
		}
		tokenKey := auth.GetAuthTokenKey(orgID, userID, deviceID, token)
		user := c.Auth.User
		authToken := map[string]any{
			"type": "authToken", "token": token, "orgId": orgID,
			"deviceId": deviceID, "userId": userID,
			"expiresAt": time.Now().UnixMilli() + orgSettingMs(g[orgID], "tokenExpirationMs"),
			"createdAt": now, "updatedAt": now,
		}
		for _, k := range []string{"provider", "uid", "externalAuthProviderId"} {
			if v, ok := user.Body[k]; ok {
				authToken[k] = v
			}
		}
		res.Items.Puts = append(res.Items.Puts, db.Put{
			Pkey: tokenKey.Pkey, Skey: tokenKey.Skey, Body: authToken, CreatedAt: now, UpdatedAt: now,
		})

		// deactivate the user's old devices and drop their tokens/key material
		res.Items.SoftDeleteScopes = append(res.Items.SoftDeleteScopes,
			db.Scope{Pkey: orgID + "|tokens", Scope: userID})
		for _, d := range graph.GraphTypes(g)["orgUserDevices"] {
			if bodyStr(d, "userId") != userID || d.DeletedAt != nil ||
				bodyStr(d, "id") == deviceID {
				continue
			}
			next := graph.Replace(g, bodyStr(d, "id"))
			next.Body["deactivatedAt"] = now
			next.Body["updatedAt"] = now
			next.UpdatedAt = now
			g[bodyStr(d, "id")] = next
			res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
				db.Scope{Pkey: "encryptedKeys|" + orgID + "|" + userID + "|" + bodyStr(d, "id"), PkeyPrefix: true})
		}

		redeemed := graph.Replace(g, bodyStr(active, "id"))
		redeemed.Body["redeemedAt"] = now
		redeemed.Body["updatedAt"] = now
		redeemed.UpdatedAt = now
		g[bodyStr(active, "id")] = redeemed

		u := graph.Replace(g, userID)
		u.Body["deviceIds"] = []any{deviceID}
		u.Body["updatedAt"] = now
		u.UpdatedAt = now
		g[userID] = u

		for _, r := range graph.GraphTypes(g)["rootPubkeyReplacements"] {
			processed, _ := r.Body["processedAtById"].(map[string]any)
			if b, ok := processed[bodyStr(active, "id")].(bool); !ok || b {
				continue
			}
			next := graph.Replace(g, bodyStr(r, "id"))
			next.Body["processedAtById"].(map[string]any)[bodyStr(active, "id")] = now
			next.Body["updatedAt"] = now
			next.UpdatedAt = now
			g[bodyStr(r, "id")] = next
		}

		// the client re-encrypts the envs for the replacement device; per the
		// REDEEM_RECOVERY_KEY branch these rows belong to (user, new device id)
		if p.Keys != nil && p.Keys.NewDevice != nil {
			ep := &blob.EnvParams{Keys: p.Keys}
			a := &blob.EnvAuthInfo{OrgID: orgID, UserID: userID,
				OrgPermissions: c.Auth.OrgPermissions, Action: "REDEEM_RECOVERY_KEY",
				NewDeviceUser: userID, EncryptedByID: deviceID}
			if err := blob.AuthorizeEnvsUpdate(graph.NewCtx(g), a, ep); err != nil {
				return res, err
			}
			items, err := blob.EnvParamsItems("REDEEM_RECOVERY_KEY", orgID, deviceID,
				map[string]map[string]map[string]*blob.DeviceEnvParams{userID: {deviceID: p.Keys.NewDevice}},
				ep, g, now)
			if err != nil {
				return res, err
			}
			res.Items = db.Merge(res.Items, items)
		}

		res.HandlerContext = map[string]any{"type": "REDEEM_RECOVERY_KEY", "authToken": authToken,
			"deviceId": deviceID, "user": u}
		return res, nil
	},
	Response: func(c *api.Context, g map[string]*db.Object, hc map[string]any, userGraph map[string]map[string]any, graphUpdatedAt, now int64) any {
		authToken, _ := hc["authToken"].(map[string]any)
		resp := map[string]any{
			"type": "tokenSession", "token": authToken["token"],
			"userId": c.UserID(), "orgId": c.OrgID(), "deviceId": hc["deviceId"],
			"graph": userGraph, "graphUpdatedAt": graphUpdatedAt,
			"envs":      map[string]any{"keys": map[string]any{}, "blobs": map[string]any{}},
			"timestamp": now, "hostType": "self-hosted",
			"deploymentTag": c.Env.DeploymentTag,
		}
		for _, k := range []string{"provider", "uid", "externalAuthProviderId"} {
			if v, ok := authToken[k]; ok {
				resp[k] = v
			}
		}
		if u := g[c.UserID()]; u != nil {
			for _, k := range []string{"email", "firstName", "lastName"} {
				if v, ok := u.Body[k]; ok {
					resp[k] = v
				}
			}
		}
		return resp
	},
}

func bodyStr(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

func pickMap(m map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return out
}

func orgSettingMs(org *db.Object, key string) int64 {
	if org == nil {
		return 0
	}
	settings, _ := org.Body["settings"].(map[string]any)
	authSettings, _ := settings["auth"].(map[string]any)
	switch n := authSettings[key].(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	}
	return 0
}
