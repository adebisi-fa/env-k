package devices

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/blob"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
)

// activeDeviceGrantByIdentityHash finds the unaccepted, unexpired grant with the
// given identityHash (R.find over getActiveDeviceGrants in the TS authorizers).
func activeDeviceGrantByIdentityHash(g map[string]*db.Object, identityHash string, now int64) *db.Object {
	for _, dg := range graph.GraphTypes(g)["deviceGrants"] {
		if bodyStr(dg, "identityHash") != identityHash {
			continue
		}
		if bodyInt(dg, "acceptedAt") != 0 || bodyInt(dg, "expiresAt") <= now {
			continue
		}
		return dg
	}
	return nil
}

// LoadDeviceGrant handles LOAD_DEVICE_GRANT: the grantee's first look at a
// device grant, authenticated by the email token + encryption token.
var LoadDeviceGrant = graphaction.Handler{
	ResponseType:            "loadedDeviceGrant",
	SkipGraphUpdatedAtCheck: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		if c.Auth == nil || c.Auth.DeviceGrant == nil {
			return api.Err("Unauthorized", 403)
		}
		if activeDeviceGrantByIdentityHash(g, c.Action.Meta.Auth.IdentityHash, c.Now) == nil {
			return api.Err("Unauthorized", 403)
		}
		// The TS also answers requiresExternalAuthError for non-email-provider
		// grants without a verified external session; community grants always
		// carry the grantee's provider, which is "email".
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		// clients >= 2.2.0 fetch blobs separately, so the grant load answers
		// with keys only for them (devices.ts keysOnly)
		keysOnly := api.VersionGTE(c.Action.Meta.Client.ClientVersion, "2.2.0")
		resp, err := blob.ResolveAll(c, g, keysOnly)
		if err != nil {
			return graphaction.Result{}, err
		}
		return graphaction.Result{HandlerContext: map[string]any{
			"envs":       map[string]any{"keys": resp.EnvKeys, "blobs": resp.EnvBlobs},
			"changesets": map[string]any{"keys": resp.CsKeys, "blobs": resp.CsBlobs},
		}}, nil
	},
	Response: func(c *api.Context, g map[string]*db.Object, hc map[string]any, userGraph map[string]map[string]any, graphUpdatedAt, now int64) any {
		grant := c.Auth.DeviceGrant.Body
		resp := map[string]any{
			"type":              "loadedDeviceGrant",
			"orgId":             c.OrgID(),
			"graph":             userGraph,
			"graphUpdatedAt":    graphUpdatedAt,
			"envs":              hc["envs"],
			"changesets":        hc["changesets"],
			"signedTrustedRoot": grant["signedTrustedRoot"],
			"timestamp":         now,
		}
		resp["deviceGrant"] = pickMap(grant, "id", "encryptedPrivkey", "pubkey", "grantedByDeviceId", "grantedByUserId", "granteeId", "deviceId")
		return resp
	},
}

// AcceptDeviceGrant handles ACCEPT_DEVICE_GRANT: the grantee adds a device using
// the grant, getting a fresh auth token for it.
var AcceptDeviceGrant = graphaction.Handler{
	ResponseType: "tokenSession",
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Device struct {
				Name string `json:"name"`
			} `json:"device"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if c.Auth == nil || c.Auth.DeviceGrant == nil {
			return api.Err("Unauthorized", 403)
		}
		grant := activeDeviceGrantByIdentityHash(g, c.Action.Meta.Auth.IdentityHash, c.Now)
		if grant == nil {
			return api.Err("Unauthorized", 403)
		}
		// device name must be unique among the grantee's active devices
		wanted := strings.ToLower(strings.TrimSpace(p.Device.Name))
		for _, d := range graph.GraphTypes(g)["orgUserDevices"] {
			if bodyStr(d, "userId") != bodyStr(grant, "granteeId") || bodyInt(d, "deactivatedAt") != 0 {
				continue
			}
			if strings.ToLower(strings.TrimSpace(bodyStr(d, "name"))) == wanted {
				return api.Err("Unauthorized", 403)
			}
		}
		return nil
	},

	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Device struct {
				Name              string          `json:"name"`
				Pubkey            json.RawMessage `json:"pubkey"`
				SignedTrustedRoot json.RawMessage `json:"signedTrustedRoot"`
			} `json:"device"`
			Keys *blob.EnvKeys `json:"keys"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		grant := c.Auth.DeviceGrant
		grantID := bodyStr(grant, "id")
		granteeID := bodyStr(grant, "granteeId")
		deviceID := bodyStr(grant, "deviceId")
		orgID := c.OrgID()

		deviceBody := map[string]any{
			"type":                 "orgUserDevice",
			"id":                   deviceID,
			"userId":               granteeID,
			"name":                 p.Device.Name,
			"pubkey":               json.RawMessage(p.Device.Pubkey),
			"pubkeyId":             crypto.GetPubkeyHashRaw(p.Device.Pubkey),
			"pubkeyUpdatedAt":      now,
			"approvedByType":       "deviceGrant",
			"deviceGrantId":        grantID,
			"trustedRootUpdatedAt": now,
			"approvedAt":           now,
			"createdAt":            now,
			"updatedAt":            now,
		}
		if len(p.Device.SignedTrustedRoot) > 0 {
			deviceBody["signedTrustedRoot"] = p.Device.SignedTrustedRoot
		}
		graph.Put(g, graphkey.OrgUserDevice(orgID, granteeID, deviceID), deviceBody, now)

		// the grantee re-encrypts its envs for the new device; encryptedById is
		// the new device itself (handler.ts sets it from handlerContext.orgUserDevice)
		if p.Keys != nil && p.Keys.NewDevice != nil {
			ep := &blob.EnvParams{Keys: p.Keys}
			a := &blob.EnvAuthInfo{OrgID: orgID, UserID: c.UserID(),
				OrgPermissions: c.Auth.OrgPermissions, Action: "ACCEPT_DEVICE_GRANT",
				NewDeviceUser: c.UserID(), EncryptedByID: deviceID}
			if err := blob.AuthorizeEnvsUpdate(graph.NewCtx(g), a, ep); err != nil {
				return res, err
			}
			keyItems, err := blob.EnvParamsItems("ACCEPT_DEVICE_GRANT", orgID, deviceID,
				map[string]map[string]map[string]*blob.DeviceEnvParams{c.UserID(): {deviceID: p.Keys.NewDevice}},
				ep, g, now)
			if err != nil {
				return res, err
			}
			res.Items = db.Merge(res.Items, keyItems)
		}

		token, err := crypto.SecureRandomAlphanumeric(22)
		if err != nil {
			return res, err
		}
		tokenKey := auth.GetAuthTokenKey(orgID, granteeID, deviceID, token)
		authTokenBody := map[string]any{
			"type":      "authToken",
			"token":     token,
			"orgId":     orgID,
			"deviceId":  deviceID,
			"userId":    granteeID,
			"expiresAt": time.Now().UnixMilli() + orgSettingMs(g[orgID], "tokenExpirationMs"),
			"createdAt": now,
			"updatedAt": now,
		}
		// ponytail: the TS also queues hardDeleteEncryptedKeyParams for the
		// grant's key material; the encrypted-key delete branch is unported.
		for _, k := range []string{"provider", "uid", "externalAuthProviderId"} {
			if v, ok := grant.Body[k]; ok {
				authTokenBody[k] = v
			}
		}
		res.Items.Puts = append(res.Items.Puts, db.Put{
			Pkey: tokenKey.Pkey, Skey: tokenKey.Skey, Body: authTokenBody,
			CreatedAt: now, UpdatedAt: now,
		})

		accepted := graph.Replace(g, grantID)
		accepted.Body["deviceId"] = deviceID
		accepted.Body["acceptedAt"] = now
		accepted.Body["updatedAt"] = now
		accepted.UpdatedAt = now
		g[grantID] = accepted

		user := graph.Replace(g, granteeID)
		var deviceIDs []any
		if existing, ok := user.Body["deviceIds"].([]any); ok {
			deviceIDs = existing
		}
		user.Body["deviceIds"] = append(deviceIDs, deviceID)
		user.Body["inviteAcceptedAt"] = now
		user.Body["updatedAt"] = now
		user.UpdatedAt = now
		g[granteeID] = user

		// a pending root-pubkey replacement for this grant is marked processed
		for _, r := range graph.GraphTypes(g)["rootPubkeyReplacements"] {
			pending, _ := mapOf(r.Body["processedAtById"])[grantID]
			if b, isBool := pending.(bool); !isBool || b {
				continue
			}
			next := graph.Replace(g, bodyStr(r, "id"))
			processed := mapOf(next.Body["processedAtById"])
			if processed == nil {
				processed = map[string]any{}
			}
			processed[grantID] = now
			next.Body["processedAtById"] = processed
			next.Body["updatedAt"] = now
			next.UpdatedAt = now
			g[bodyStr(r, "id")] = next
		}

		res.LogTargets = []string{granteeID, deviceID}
		res.HandlerContext = map[string]any{"authToken": authTokenBody, "deviceId": deviceID}
		return res, nil
	},

	Response: func(c *api.Context, g map[string]*db.Object, hc map[string]any, userGraph map[string]map[string]any, graphUpdatedAt, now int64) any {
		authToken, _ := hc["authToken"].(map[string]any)
		resp := map[string]any{
			"type":           "tokenSession",
			"token":          authToken["token"],
			"provider":       authToken["provider"],
			"userId":         c.UserID(),
			"orgId":          c.OrgID(),
			"deviceId":       hc["deviceId"],
			"graph":          userGraph,
			"graphUpdatedAt": graphUpdatedAt,
			"envs":           map[string]any{"keys": map[string]any{}, "blobs": map[string]any{}},
			"timestamp":      now,
			"hostType":       "self-hosted",
			"deploymentTag":  c.Env.DeploymentTag,
		}
		for _, k := range []string{"uid", "email", "firstName", "lastName"} {
			if v, ok := c.Auth.User.Body[k]; ok {
				resp[k] = v
			}
		}
		return resp
	},
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func bodyStr(o *db.Object, k string) string {
	s, _ := o.Body[k].(string)
	return s
}

func bodyInt(o *db.Object, k string) int64 {
	switch v := o.Body[k].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

// orgSettingMs reads org settings.auth.<key>.
func orgSettingMs(org *db.Object, key string) int64 {
	settings, _ := mapOf(org.Body["settings"])["auth"].(map[string]any)
	switch v := settings[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

func pick(src, dst map[string]any, keys ...string) {
	for _, k := range keys {
		if v, ok := src[k]; ok {
			dst[k] = v
		}
	}
}

func pickMap(src map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	pick(src, out, keys...)
	return out
}
