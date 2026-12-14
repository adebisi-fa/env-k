// Package invites ports the invite graph actions: CREATE_INVITE, LOAD_INVITE
// and ACCEPT_INVITE for the email flow (the one the client and tests use).
package invites

import (
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/blob"
	"github.com/envkey/envkey/public/app/server/internal/crypto"
	"github.com/envkey/envkey/public/app/server/internal/db"
	srvmail "github.com/envkey/envkey/public/app/server/internal/email"
	"github.com/envkey/envkey/public/app/server/internal/graph"
	"github.com/envkey/envkey/public/app/server/internal/graphaction"
	"github.com/envkey/envkey/public/app/server/internal/graphkey"
	"github.com/envkey/envkey/public/app/server/internal/uid"
)

// activeInviteByIdentityHash finds the unaccepted, unexpired invite with the
// given identityHash (R.find over getActiveInvites in the TS authorizers).
func activeInviteByIdentityHash(g map[string]*db.Object, identityHash string, now int64) *db.Object {
	for _, inv := range graph.GraphTypes(g)["invites"] {
		if bodyStr(inv, "identityHash") != identityHash {
			continue
		}
		if bodyInt(inv, "acceptedAt") != 0 || bodyInt(inv, "expiresAt") <= now || inv.DeletedAt != nil {
			continue
		}
		return inv
	}
	return nil
}

func has(m map[string]bool, k string) bool { return m[k] }

func stringsOf(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// canInvite mirrors authz.canInvite for the email flow (no group ids).
func canInvite(gc *graph.Ctx, g map[string]*db.Object, userID, targetOrgRoleID string,
	grants []appUserGrantParam) bool {
	user := g[userID]
	if user == nil {
		return false
	}
	currentOrgRole := g[bodyStr(user, "orgRoleId")]
	if currentOrgRole == nil {
		return false
	}
	perms := gc.OrgPermissions(bodyStr(currentOrgRole, "id"))
	targetOrgRole := g[targetOrgRoleID]
	if targetOrgRole == nil || bodyStr(targetOrgRole, "type") != "orgRole" {
		return false
	}
	if !(has(perms, "org_manage_users") || has(perms, "org_invite_users_to_permitted_apps")) {
		return false
	}
	allRoles, _ := currentOrgRole.Body["canInviteAllOrgRoles"].(bool)
	if !allRoles {
		found := false
		for _, id := range stringsOf(currentOrgRole.Body["canInviteOrgRoleIds"]) {
			if id == targetOrgRoleID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if len(grants) > 0 {
		if auto := bodyStr(targetOrgRole, "autoAppRoleId"); auto != "" {
			return false
		}
		for _, grant := range grants {
			currentAppRole := gc.AppRoleForUser(grant.AppId, userID)
			if currentAppRole == nil ||
				!gc.EnvParentPermissions(grant.AppId, userID)["app_manage_users"] {
				return false
			}
			canInvite := false
			for _, id := range stringsOf(currentAppRole.Body["canInviteAppRoleIds"]) {
				if id == grant.AppRoleId {
					canInvite = true
					break
				}
			}
			if !canInvite {
				return false
			}
		}
	}
	return true
}

type appUserGrantParam struct {
	AppId     string `json:"appId"`
	AppRoleId string `json:"appRoleId"`
}

type inviteUserParam struct {
	Email                  string `json:"email"`
	FirstName              string `json:"firstName"`
	LastName               string `json:"lastName"`
	Provider               string `json:"provider"`
	Uid                    string `json:"uid"`
	OrgRoleId              string `json:"orgRoleId"`
	ExternalAuthProviderId string `json:"externalAuthProviderId"`
	ImportId               string `json:"importId"`
}

type invitePayload struct {
	User                  inviteUserParam     `json:"user"`
	AppUserGrants         []appUserGrantParam `json:"appUserGrants"`
	UserGroupIds          []string            `json:"userGroupIds"`
	IdentityHash          string              `json:"identityHash"`
	Pubkey                json.RawMessage     `json:"pubkey"`
	EncryptedPrivkey      json.RawMessage     `json:"encryptedPrivkey"`
	SignedTrustedRoot     json.RawMessage     `json:"signedTrustedRoot"`
	Keys                  *blob.EnvKeys       `json:"keys"`
	EncryptedByTrustChain json.RawMessage     `json:"encryptedByTrustChain"`
}

// CreateInvite handles CREATE_INVITE: the invitee orgUser, the invite object
// with its key material, the invite pointer row, org counters and the env
// material encrypted for the invitee's future device.
var CreateInvite = graphaction.Handler{
	ClearOrphanedLocals: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p invitePayload
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		email := strings.ToLower(strings.TrimSpace(p.User.Email))
		for _, u := range graph.GraphTypes(g)["orgUsers"] {
			if strings.ToLower(strings.TrimSpace(bodyStr(u, "email"))) != email {
				continue
			}
			if bodyInt(u, "inviteAcceptedAt") != 0 || bodyBool(u, "isCreator") {
				return api.Err("User with email "+email+" already exists", 403)
			}
		}
		ctx := graph.NewCtx(g)
		for _, u := range graph.GraphTypes(g)["orgUsers"] {
			if strings.ToLower(strings.TrimSpace(bodyStr(u, "email"))) != email ||
				bodyInt(u, "inviteAcceptedAt") != 0 || bodyBool(u, "isCreator") {
				continue
			}
			if !ctx.CanManageOrgUser(c.UserID(), bodyStr(u, "id")) {
				return api.Err("Unauthorized", 403)
			}
		}
		if !canInvite(ctx, g, c.UserID(), p.User.OrgRoleId, p.AppUserGrants) {
			return api.Err("Unauthorized", 403)
		}
		if p.User.ExternalAuthProviderId != "" && g[p.User.ExternalAuthProviderId] == nil {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p invitePayload
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		orgID := c.OrgID()
		email := strings.ToLower(strings.TrimSpace(p.User.Email))
		// re-inviting an outstanding invite replaces it (and its user) rather
		// than creating a duplicate pending user
		var existing []string
		for _, u := range graph.GraphTypes(g)["orgUsers"] {
			if strings.ToLower(strings.TrimSpace(bodyStr(u, "email"))) == email &&
				bodyInt(u, "inviteAcceptedAt") == 0 && !bodyBool(u, "isCreator") {
				existing = append(existing, bodyStr(u, "id"))
			}
		}
		if len(existing) > 0 {
			ids := graph.ExpandDeleteUserIDs(g, existing)
			ctx := graph.NewCtx(g)
			for _, id := range ids {
				ctx.DeleteUserGraph(id, now)
			}
			res.Items = db.Merge(res.Items, graph.DeleteUsersItems(orgID, ids))
		}
		userID := uid.New()
		inviteID := uid.New()
		deviceID := uid.New()

		userBody := map[string]any{
			"type": "orgUser", "id": userID,
			"email": email, "firstName": strings.TrimSpace(p.User.FirstName),
			"lastName": strings.TrimSpace(p.User.LastName),
			"provider": p.User.Provider, "uid": p.User.Uid,
			"orgRoleId": p.User.OrgRoleId, "isCreator": false,
			"deviceIds": []any{}, "invitedById": c.UserID(),
			"orgRoleUpdatedAt": now, "createdAt": now, "updatedAt": now,
		}
		for k, v := range map[string]string{"externalAuthProviderId": p.User.ExternalAuthProviderId, "importId": p.User.ImportId} {
			if v != "" {
				userBody[k] = v
			}
		}
		graph.Put(g, graphkey.OrgUser(orgID, userID), userBody, now)

		inviteBody := map[string]any{
			"type": "invite", "id": inviteID,
			"provider": p.User.Provider, "uid": p.User.Uid,
			"identityHash": p.IdentityHash, "pubkey": p.Pubkey,
			"encryptedPrivkey":  p.EncryptedPrivkey,
			"invitedByUserId":   c.UserID(),
			"signedById":        c.UserID(),
			"pubkeyId":          crypto.GetPubkeyHashRaw(p.Pubkey),
			"pubkeyUpdatedAt":   now,
			"inviteeId":         userID,
			"deviceId":          deviceID,
			"signedTrustedRoot": p.SignedTrustedRoot,
			"expiresAt":         now + orgSettingMs(g[orgID], "inviteExpirationMs"),
			"createdAt":         now, "updatedAt": now,
		}
		if devID := c.Auth.DeviceID(); devID != "" {
			inviteBody["invitedByDeviceId"] = devID
			inviteBody["signedById"] = devID
		}
		if p.User.ExternalAuthProviderId != "" {
			inviteBody["externalAuthProviderId"] = p.User.ExternalAuthProviderId
		}
		graph.Put(g, graphkey.Invite(orgID, c.UserID(), inviteID), inviteBody, now)

		// the email token embeds the host so the client can find the API
		rand, err := crypto.SecureRandomAlphanumeric(22)
		if err != nil {
			return res, err
		}
		emailToken := "i_" + rand + "_" + crypto.Base58Encode([]byte(c.Host))
		res.Items.Puts = append(res.Items.Puts, db.Put{
			Pkey: "invite|" + p.IdentityHash, Skey: emailToken,
			CreatedAt: now, UpdatedAt: now,
			Body: map[string]any{"type": "invitePointer", "inviteId": inviteID,
				"orgId": orgID, "createdAt": now, "updatedAt": now},
		})

		// Email the invite token after the invite transaction commits. The
		// accept link is the deployment's own UI (UI_BASE_URL, else this
		// server's /ui/ mount) — never upstream. The encryption token stays
		// with the inviter (split trust). SCIM/import rows skip the mail.
		if c.Env != nil && c.Env.Email != nil && email != "" && p.User.ImportId == "" {
			expirationHours := (orgSettingMs(g[orgID], "inviteExpirationMs") + 3599999) / 3600000
			subject, body := srvmail.InviteEmail(
				inviterDisplayName(g[c.UserID()]), bodyStr(g[orgID], "name"),
				emailToken, inviteUIBase(c.Env, c.Host), expirationHours)
			mailer, to := c.Env.Email, email
			c.PostCommit = append(c.PostCommit, func() {
				if err := mailer.Send(to, subject, body); err != nil {
					log.Printf("invite email to %s failed: %v", to, err)
				}
			})
		}

		// user lookups by email / provider uid (register's rows)
		res.Items.Puts = append(res.Items.Puts, db.Put{
			Pkey: "email|" + email, Skey: orgID + "|" + userID,
			CreatedAt: now, UpdatedAt: now,
			Body: map[string]any{"type": "userIdByEmail", "email": email,
				"userId": userID, "orgId": orgID},
		})
		providerUID := strings.Join([]string{p.User.Provider, p.User.Uid}, "|")
		res.Items.Puts = append(res.Items.Puts, db.Put{
			Pkey: "provider|" + providerUID, Skey: orgID,
			CreatedAt: now, UpdatedAt: now,
			Body: map[string]any{"type": "userIdByProviderUid", "providerUid": providerUID,
				"userId": userID, "orgId": orgID},
		})

		org := graph.Replace(g, orgID)
		org.Body["deviceLikeCount"] = numOf(org.Body["deviceLikeCount"]) + 1
		org.Body["activeUserOrInviteCount"] = numOf(org.Body["activeUserOrInviteCount"]) + 1
		org.Body["updatedAt"] = now
		org.UpdatedAt = now
		g[orgID] = org

		for _, grant := range p.AppUserGrants {
			grantID := uid.New()
			graph.Put(g, graphkey.AppUserGrant(orgID, grant.AppId, userID, grantID), map[string]any{
				"type": "appUserGrant", "id": grantID,
				"userId": userID, "appId": grant.AppId, "appRoleId": grant.AppRoleId,
				"createdAt": now, "updatedAt": now,
			}, now)
		}
		for _, groupID := range p.UserGroupIds {
			membershipID := uid.New()
			graph.Put(g, graphkey.GroupMembership(orgID, userID, membershipID), map[string]any{
				"type": "groupMembership", "id": membershipID,
				"objectId": userID, "groupId": groupID,
				"createdAt": now, "updatedAt": now,
			}, now)
		}

		res.LogTargets = []string{userID}
		res.HandlerContext = map[string]any{"type": "CREATE_INVITE", "inviteId": inviteID, "inviteeId": userID}

		// env material for the invitee's future device, keyed (invitee, invite)
		if p.Keys != nil && p.Keys.NewDevice != nil {
			encByID := c.Auth.DeviceID()
			if encByID == "" {
				encByID = c.UserID()
			}
			ep := &blob.EnvParams{Keys: p.Keys, EncryptedByTrustChain: p.EncryptedByTrustChain}
			a := &blob.EnvAuthInfo{OrgID: orgID, UserID: c.UserID(),
				OrgPermissions: c.Auth.OrgPermissions, Action: "CREATE_INVITE",
				NewDeviceUser: userID, EncryptedByID: encByID}
			if err := blob.AuthorizeEnvsUpdate(graph.NewCtx(g), a, ep); err != nil {
				return res, err
			}
			items, err := blob.EnvParamsItems("CREATE_INVITE", orgID, encByID,
				map[string]map[string]map[string]*blob.DeviceEnvParams{userID: {inviteID: p.Keys.NewDevice}},
				ep, g, now)
			if err != nil {
				return res, err
			}
			res.Items = db.Merge(res.Items, items)
		}
		return res, nil
	},
}

// LoadInvite handles LOAD_INVITE: the invitee's first look, authenticated by the
// email token + encryption token.
var LoadInvite = graphaction.Handler{
	ResponseType:            "loadedInvite",
	SkipGraphUpdatedAtCheck: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		if c.Auth == nil || c.Auth.Invite == nil {
			return api.Err("Unauthorized", 403)
		}
		if activeInviteByIdentityHash(g, c.Action.Meta.Auth.IdentityHash, c.Now) == nil {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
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
		invite := c.Auth.Invite.Body
		resp := map[string]any{
			"type":              "loadedInvite",
			"orgId":             c.OrgID(),
			"graph":             userGraph,
			"graphUpdatedAt":    graphUpdatedAt,
			"envs":              hc["envs"],
			"changesets":        hc["changesets"],
			"signedTrustedRoot": invite["signedTrustedRoot"],
			"timestamp":         now,
		}
		resp["invite"] = pickMap(invite, "id", "encryptedPrivkey", "pubkey",
			"invitedByDeviceId", "invitedByUserId", "inviteeId", "deviceId")
		return resp
	},
}

// AcceptInvite handles ACCEPT_INVITE: the invitee adds its first device, gets an
// auth token, accepts the invite, and stores env material for the new device.
var AcceptInvite = graphaction.Handler{
	ClearOrphanedLocals: true,
	ResponseType:        "tokenSession",
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		if c.Auth == nil || c.Auth.Invite == nil {
			return api.Err("Unauthorized", 403)
		}
		if activeInviteByIdentityHash(g, c.Action.Meta.Auth.IdentityHash, c.Now) == nil {
			return api.Err("Unauthorized", 403)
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
		invite := c.Auth.Invite
		inviteID := bodyStr(invite, "id")
		inviteeID := bodyStr(invite, "inviteeId")
		deviceID := bodyStr(invite, "deviceId")
		orgID := c.OrgID()

		deviceBody := map[string]any{
			"type": "orgUserDevice", "id": deviceID,
			"userId": inviteeID, "name": p.Device.Name,
			"pubkey": p.Device.Pubkey, "pubkeyId": crypto.GetPubkeyHashRaw(p.Device.Pubkey),
			"pubkeyUpdatedAt": now, "approvedByType": "invite", "inviteId": inviteID,
			"trustedRootUpdatedAt": now, "approvedAt": now,
			"createdAt": now, "updatedAt": now,
		}
		if len(p.Device.SignedTrustedRoot) > 0 {
			deviceBody["signedTrustedRoot"] = p.Device.SignedTrustedRoot
		}
		graph.Put(g, graphkey.OrgUserDevice(orgID, inviteeID, deviceID), deviceBody, now)

		token, err := crypto.SecureRandomAlphanumeric(22)
		if err != nil {
			return res, err
		}
		tokenKey := auth.GetAuthTokenKey(orgID, inviteeID, deviceID, token)
		authTokenBody := map[string]any{
			"type": "authToken", "token": token, "orgId": orgID,
			"deviceId": deviceID, "userId": inviteeID,
			"expiresAt": time.Now().UnixMilli() + orgSettingMs(g[orgID], "tokenExpirationMs"),
			"createdAt": now, "updatedAt": now,
		}
		for _, k := range []string{"provider", "uid", "externalAuthProviderId"} {
			if v, ok := invite.Body[k]; ok {
				authTokenBody[k] = v
			}
		}
		res.Items.Puts = append(res.Items.Puts, db.Put{
			Pkey: tokenKey.Pkey, Skey: tokenKey.Skey, Body: authTokenBody,
			CreatedAt: now, UpdatedAt: now,
		})

		accepted := graph.Replace(g, inviteID)
		accepted.Body["acceptedAt"] = now
		accepted.Body["updatedAt"] = now
		accepted.UpdatedAt = now
		g[inviteID] = accepted

		user := graph.Replace(g, inviteeID)
		user.Body["deviceIds"] = []any{deviceID}
		user.Body["inviteAcceptedAt"] = now
		user.Body["updatedAt"] = now
		user.UpdatedAt = now
		g[inviteeID] = user

		// the new device re-encrypts the invitee's envs; encryptedById is the new
		// device itself (handler.ts handlerContext.orgUserDevice)
		if p.Keys != nil && p.Keys.NewDevice != nil {
			ep := &blob.EnvParams{Keys: p.Keys}
			a := &blob.EnvAuthInfo{OrgID: orgID, UserID: inviteeID,
				OrgPermissions: c.Auth.OrgPermissions, Action: "ACCEPT_INVITE",
				NewDeviceUser: inviteeID, EncryptedByID: deviceID}
			if err := blob.AuthorizeEnvsUpdate(graph.NewCtx(g), a, ep); err != nil {
				return res, err
			}
			keyItems, err := blob.EnvParamsItems("ACCEPT_INVITE", orgID, deviceID,
				map[string]map[string]map[string]*blob.DeviceEnvParams{inviteeID: {deviceID: p.Keys.NewDevice}},
				ep, g, now)
			if err != nil {
				return res, err
			}
			res.Items = db.Merge(res.Items, keyItems)
		}

		// the invite-scoped pre-encrypted keys (deviceId = inviteId) are orphaned
		// once the device has its own rows
		res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
			db.Scope{Pkey: blob.UserEncryptedKeyPkey(orgID, inviteeID, inviteID), PkeyPrefix: true})
		res.LogTargets = []string{inviteeID, deviceID}
		res.HandlerContext = map[string]any{"authToken": authTokenBody, "deviceId": deviceID}
		return res, nil
	},
	Response: func(c *api.Context, g map[string]*db.Object, hc map[string]any, userGraph map[string]map[string]any, graphUpdatedAt, now int64) any {
		authToken, _ := hc["authToken"].(map[string]any)
		resp := map[string]any{
			"type":           "tokenSession",
			"token":          authToken["token"],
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
		for _, k := range []string{"provider", "uid", "externalAuthProviderId"} {
			if v, ok := authToken[k]; ok {
				resp[k] = v
			}
		}
		if user := g[c.UserID()]; user != nil {
			for _, k := range []string{"email", "firstName", "lastName"} {
				if v, ok := user.Body[k]; ok {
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

func bodyBool(o *db.Object, k string) bool {
	if o == nil {
		return false
	}
	b, _ := o.Body[k].(bool)
	return b
}

func bodyInt(o *db.Object, k string) int64 {
	if o == nil {
		return 0
	}
	return numOf(o.Body[k])
}

func numOf(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	}
	return 0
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

// orgSettingMs reads org settings.auth.<key> (inviteExpirationMs etc.).
func orgSettingMs(org *db.Object, key string) int64 {
	if org == nil {
		return 0
	}
	settings, _ := org.Body["settings"].(map[string]any)
	authSettings, _ := settings["auth"].(map[string]any)
	return numOf(authSettings[key])
}

// inviteUIBase is the canonical web UI base for emailed invite links:
// UI_BASE_URL when set, else the server's own /ui/ mount on the request host.
func inviteUIBase(env *api.Env, host string) string {
	if env != nil {
		if base := strings.TrimSpace(env.UIBaseURL); base != "" {
			return strings.TrimRight(base, "/")
		}
	}
	return "https://" + host + "/ui"
}

// inviterDisplayName renders the inviting org user for the email copy:
// "First Last", else the email on file.
func inviterDisplayName(u *db.Object) string {
	if u == nil {
		return ""
	}
	name := strings.TrimSpace(strings.TrimSpace(bodyStr(u, "firstName")) + " " + strings.TrimSpace(bodyStr(u, "lastName")))
	if name != "" {
		return name
	}
	return bodyStr(u, "email")
}

// RevokeInvite handles REVOKE_INVITE: removes the pending invitee and its
// association rows, with the usual token/key cleanup.
var RevokeInvite = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		ctx := graph.NewCtx(g)
		_, currentRole, ok := ctx.AuthorizeActiveUser(c.UserID())
		if !ok {
			return api.Err("Unauthorized", 403)
		}
		invite := g[p.Id]
		if invite == nil || bodyStr(invite, "type") != "invite" ||
			bodyInt(invite, "acceptedAt") != 0 || bodyInt(invite, "expiresAt") <= c.Now {
			return api.Err("Unauthorized", 403)
		}
		target := g[bodyStr(invite, "inviteeId")]
		if target == nil {
			return api.Err("Unauthorized", 403)
		}
		allManage, _ := currentRole.Body["canManageAllOrgRoles"].(bool)
		allInvite, _ := currentRole.Body["canInviteAllOrgRoles"].(bool)
		targetRole := bodyStr(target, "orgRoleId")
		if !(allManage || listHasRole(currentRole.Body["canManageOrgRoleIds"], targetRole) ||
			(bodyStr(invite, "invitedByUserId") == c.UserID() &&
				(allInvite || listHasRole(currentRole.Body["canInviteOrgRoleIds"], targetRole)))) {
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
		inviteeID := bodyStr(g[p.Id], "inviteeId")
		graph.NewCtx(g).DeleteUserGraph(inviteeID, now)
		res.Items = db.Merge(res.Items, graph.DeleteUsersItems(c.OrgID(), []string{inviteeID}))
		return res, nil
	},
}

func listHasRole(v any, want string) bool {
	list, _ := v.([]any)
	for _, x := range list {
		if s, ok := x.(string); ok && s == want {
			return true
		}
	}
	return false
}
