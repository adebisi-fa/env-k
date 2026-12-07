package devices

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
)

// RevokeDevice handles REVOKE_DEVICE: another user's device is removed (or
// deactivated while it still holds key material) and its tokens are dropped.
var RevokeDevice = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).CanRevokeDevice(c.UserID(), p.Id) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		device := g[p.Id]
		graph.NewCtx(g).DeleteDeviceGraph(p.Id, now)
		res.Items.SoftDeleteScopes = []db.Scope{
			{Pkey: c.OrgID() + "|tokens", Scope: bodyStr(device, "userId") + "|" + p.Id},
		}
		// hard-delete the revoked device's encrypted keys: the key namespace is
		// encryptedKeys|org|user|device, not a skey prefix
		res.Items.HardDeleteScopes = []db.Scope{
			{Pkey: "encryptedKeys|" + c.OrgID() + "|" + bodyStr(device, "userId") + "|" + p.Id, PkeyPrefix: true},
		}
		return res, nil
	},
}

// ForgetDevice handles FORGET_DEVICE: the caller's own device is removed (or
// deactivated), with its tokens and encrypted-key rows dropped.
var ForgetDevice = graphaction.Handler{
	SkipGraphUpdatedAtCheck: true,
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		deviceID := c.Auth.DeviceID()
		graph.NewCtx(g).DeleteDeviceGraph(deviceID, now)
		userID := c.UserID()
		res.Items.SoftDeleteScopes = []db.Scope{
			{Pkey: c.OrgID() + "|tokens", Scope: userID + "|" + deviceID},
		}
		// hard-delete this device's encrypted keys for the caller
		res.Items.HardDeleteScopes = []db.Scope{
			{Pkey: "encryptedKeys|" + c.OrgID() + "|" + userID + "|" + deviceID, PkeyPrefix: true},
		}
		return res, nil
	},
}

// RevokeDeviceGrant handles REVOKE_DEVICE_GRANT: deletes an unaccepted grant and
// its key material.
var RevokeDeviceGrant = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		ctx := graph.NewCtx(g)
		grant := g[p.Id]
		if grant == nil || bodyStr(grant, "type") != "deviceGrant" || bodyInt(grant, "acceptedAt") != 0 {
			return api.Err("Unauthorized", 403)
		}
		if !ctx.CanCreateDeviceGrant(c.UserID(), bodyStr(grant, "granteeId")) {
			return api.Err("Unauthorized", 403)
		}
		target := g[bodyStr(grant, "granteeId")]
		if target == nil {
			return api.Err("Unauthorized", 403)
		}
		if bodyStr(grant, "grantedByUserId") == c.UserID() {
			return nil
		}
		_, currentRole, ok := ctx.CanManageRoleOf(c.UserID(), bodyStr(target, "orgRoleId"))
		if !ok {
			return api.Err("Unauthorized", 403)
		}
		_ = currentRole
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		grant := g[p.Id]
		graph.DeleteGraphObjects(g, []string{p.Id}, now)
		res.Items.HardDeleteScopes = []db.Scope{
			{Pkey: "encryptedKeys|" + c.OrgID() + "|" + bodyStr(grant, "granteeId") + "|" + p.Id, PkeyPrefix: true},
		}
		return res, nil
	},
}
