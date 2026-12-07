// Package sessions ports the non-graph session actions.
package sessions

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
)

// GetSession handles GET_SESSION: re-authenticate an existing token and get the
// current user graph, or a bare 304 when the client's graph is already current.
func GetSession(c *api.Context) (any, db.ObjectTransactionItems, error) {
	if !tokenSessionAuth(c) {
		return nil, db.ObjectTransactionItems{}, api.Err("Unauthorized", 403)
	}
	var p struct {
		GraphUpdatedAt int64 `json:"graphUpdatedAt"`
	}
	json.Unmarshal(c.Action.Payload, &p)

	// Clients new enough to handle a 304 skip the graph transfer when nothing
	// changed (semver.gte on the client version in the TS handler).
	client := c.Action.Meta.Client
	current := p.GraphUpdatedAt != 0 && p.GraphUpdatedAt == orgGraphUpdatedAt(c)
	if current && ((client.ClientName == "core" || client.ClientName == "cli") &&
		api.VersionGTE(client.ClientVersion, "2.0.24") ||
		client.ClientName == "app" && api.VersionGTE(client.ClientVersion, "2.0.46")) {
		c.Status = 304
		return map[string]any{"type": "notModified"}, db.ObjectTransactionItems{}, nil
	}

	g, err := graph.GetOrgGraph(c.Ctx, c.Tx, c.OrgID())
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	license := map[string]any{}
	raw, _ := json.Marshal(auth.CommunityLicense(c.Env.NodeEnv))
	json.Unmarshal(raw, &license)
	userGraph := graph.GetApiUserGraph(g, c.OrgID(), c.UserID(),
		bodyStr(c.Auth.OrgUserDevice.Body, "id"), license)

	resp := map[string]any{
		"type":              "tokenSession",
		"token":             c.Auth.AuthToken.Body["token"],
		"provider":          c.Auth.AuthToken.Body["provider"],
		"userId":            c.UserID(),
		"orgId":             c.OrgID(),
		"deviceId":          bodyStr(c.Auth.OrgUserDevice.Body, "id"),
		"graph":             userGraph,
		"graphUpdatedAt":    orgGraphUpdatedAt(c),
		"timestamp":         c.Now,
		"signedTrustedRoot": c.Auth.OrgUserDevice.Body["signedTrustedRoot"],
		"hostType":          "self-hosted",
		"deploymentTag":     c.Env.DeploymentTag,
	}
	for _, k := range []string{"uid", "email", "firstName", "lastName"} {
		if v, ok := c.Auth.User.Body[k]; ok {
			resp[k] = v
		}
	}
	return resp, db.ObjectTransactionItems{}, nil
}

// ClearToken handles CLEAR_TOKEN: soft-delete the caller's auth token.
func ClearToken(c *api.Context) (any, db.ObjectTransactionItems, error) {
	if !tokenSessionAuth(c) {
		return nil, db.ObjectTransactionItems{}, api.Err("Unauthorized", 403)
	}
	c.SocketClear = &api.SocketClear{
		OrgID: c.OrgID(), UserID: c.UserID(), DeviceID: c.Auth.DeviceID(),
	}
	return map[string]any{"type": "success"}, db.ObjectTransactionItems{
		SoftDeleteKeys: []db.DbKey{{Pkey: c.Auth.AuthToken.Pkey, Skey: c.Auth.AuthToken.Skey}},
	}, nil
}

// tokenSessionAuth is the auth context the session actions require.
func tokenSessionAuth(c *api.Context) bool {
	return c.Auth != nil && c.Auth.AuthToken != nil && c.Auth.OrgUserDevice != nil
}

func orgGraphUpdatedAt(c *api.Context) int64 {
	switch v := c.Auth.Org.Body["graphUpdatedAt"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

func bodyStr(body map[string]any, k string) string {
	s, _ := body[k].(string)
	return s
}

// clearTokensSoftDeletes marks the org's token rows (optionally one user's) deleted.
func clearTokensSoftDeletes(c *api.Context, userID string) (any, db.ObjectTransactionItems, error) {
	if !c.Auth.OrgPermissions["org_clear_tokens"] {
		return nil, db.ObjectTransactionItems{}, api.Err("Unauthorized", 403)
	}
	items := db.ObjectTransactionItems{SoftDeleteScopes: []db.Scope{
		{Pkey: c.OrgID() + "|tokens", Scope: userID},
	}}
	return map[string]any{"type": "success"}, items, nil
}

// ClearUserTokens handles CLEAR_USER_TOKENS: soft-delete one user's tokens.
func ClearUserTokens(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p struct {
		UserId string `json:"userId"`
	}
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}
	resp, items, err := clearTokensSoftDeletes(c, p.UserId)
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	c.SocketActionTypes = append(c.SocketActionTypes, "envkey/api/CLEAR_USER_TOKENS")
	c.SocketUserIDs = []string{p.UserId}
	c.SocketClear = &api.SocketClear{OrgID: c.OrgID(), UserID: p.UserId}
	return resp, items, nil
}

// ClearOrgTokens handles CLEAR_ORG_TOKENS: soft-delete every token of the org.
func ClearOrgTokens(c *api.Context) (any, db.ObjectTransactionItems, error) {
	resp, items, err := clearTokensSoftDeletes(c, "")
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	c.SocketActionTypes = append(c.SocketActionTypes, "envkey/api/CLEAR_ORG_TOKENS")
	c.SocketClear = &api.SocketClear{OrgID: c.OrgID()}
	return resp, items, nil
}
