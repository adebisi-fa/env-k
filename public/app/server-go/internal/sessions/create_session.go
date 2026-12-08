package sessions

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/emailverify"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
)

// CreateSession handles CREATE_SESSION: email-token or (community) signed
// device sign-in, issuing a fresh auth token and a tokenSession response.
var CreateSession = api.Handler(func(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p struct {
		UserId                 string `json:"userId"`
		OrgId                  string `json:"orgId"`
		DeviceId               string `json:"deviceId"`
		Provider               string `json:"provider"`
		Signature              string `json:"signature"`
		EmailVerificationToken string `json:"emailVerificationToken"`
	}
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}
	if p.Provider == "" {
		p.Provider = "email"
	}
	if p.Provider != "email" {
		return nil, db.ObjectTransactionItems{}, api.Err("External auth session is not verified", 400)
	}

	userKey := graphkey.OrgUser(p.OrgId, p.UserId)
	orgKey := graphkey.Org(p.OrgId)
	user, err := db.GetDB(c.Ctx, c.Tx, userKey, nil, "")
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	org, err := db.GetDB(c.Ctx, c.Tx, orgKey, nil, "")
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	device, err := db.GetDBBySecondaryIndex(c.Ctx, c.Tx, p.DeviceId, nil, "")
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	if user == nil || org == nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid credentials", 401)
	}
	if user.DeletedAt != nil || bodyNonzero(user.Body["deactivatedAt"]) ||
		!(bodyBool(user.Body["isCreator"]) || bodyNonzero(user.Body["inviteAcceptedAt"])) ||
		device == nil || device.DeletedAt != nil ||
		!bodyNonzero(device.Body["approvedAt"]) || device.Body["pubkey"] == nil ||
		bodyNonzero(device.Body["deactivatedAt"]) {
		return nil, db.ObjectTransactionItems{}, api.Err("user not allowed to create session", 401)
	}

	// the client signs JSON.stringify(R.props([...], auth)) — a JSON ARRAY
	signed, _ := json.Marshal([]string{p.UserId, p.OrgId, p.DeviceId, p.Provider})
	signingKey := nestedStr(device.Body["pubkey"], "keys", "signingKey")
	if !crypto.VerifyDetached(string(signed), p.Signature, signingKey) {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid signature", 401)
	}

	var verifyItems *db.ObjectTransactionItems
	if p.Provider == "email" {
		if p.EmailVerificationToken == "" {
			return nil, db.ObjectTransactionItems{}, api.Err("bad request", 400)
		}
		email, _ := user.Body["email"].(string)
		verifyItems, err = emailverify.VerifyToken(c.Ctx, c.Tx, email,
			p.EmailVerificationToken, "sign_in", c.Now)
		if err != nil {
			return nil, db.ObjectTransactionItems{}, err
		}
		if verifyItems == nil {
			return nil, db.ObjectTransactionItems{}, api.Err("invalid credentials", 401)
		}
	}

	token, err := crypto.SecureRandomAlphanumeric(22)
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	tokenKey := auth.GetAuthTokenKey(p.OrgId, p.UserId, p.DeviceId, token)
	provider, _ := user.Body["provider"].(string)
	tokenBody := map[string]any{
		"type": "authToken", "token": token, "orgId": p.OrgId,
		"userId": p.UserId, "deviceId": p.DeviceId, "provider": provider,
		"createdAt": c.Now, "updatedAt": c.Now,
		"expiresAt": c.Now + orgSettingMs(org, "tokenExpirationMs"),
	}
	for _, k := range []string{"uid", "externalAuthProviderId"} {
		if v, ok := user.Body[k]; ok {
			tokenBody[k] = v
		}
	}
	items := db.ObjectTransactionItems{Puts: []db.Put{{
		Pkey: tokenKey.Pkey, Skey: tokenKey.Skey, Body: tokenBody,
		CreatedAt: c.Now, UpdatedAt: c.Now,
	}}}
	if verifyItems != nil {
		items = db.Merge(items, *verifyItems)
	}

	orgGraph, err := graph.GetOrgGraph(c.Ctx, c.Tx, p.OrgId)
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	license := map[string]any{}
	raw, _ := json.Marshal(auth.CommunityLicense(c.Env.NodeEnv))
	json.Unmarshal(raw, &license)
	userGraph := graph.GetApiUserGraph(orgGraph, p.OrgId, p.UserId, p.DeviceId, license)

	resp := map[string]any{
		"type": "tokenSession", "token": token, "provider": provider,
		"userId": p.UserId, "orgId": p.OrgId, "deviceId": p.DeviceId,
		"graph": userGraph, "graphUpdatedAt": graphUpdatedAt(org),
		"timestamp": c.Now, "hostType": "self-hosted",
		"deploymentTag":     c.Env.DeploymentTag,
		"signedTrustedRoot": device.Body["signedTrustedRoot"],
	}
	for _, k := range []string{"uid", "email", "firstName", "lastName"} {
		if v, ok := user.Body[k]; ok {
			resp[k] = v
		}
	}
	return resp, items, nil
})

func bodyBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func bodyNonzero(v any) bool {
	switch n := v.(type) {
	case float64:
		return n != 0
	case int64:
		return n != 0
	case bool:
		return n
	case string:
		return n != ""
	}
	return v != nil
}

func nestedStr(v any, path ...string) string {
	cur := v
	for _, k := range path {
		switch m := cur.(type) {
		case map[string]any:
			cur = m[k]
		case json.RawMessage:
			var mm map[string]any
			if json.Unmarshal(m, &mm) != nil {
				return ""
			}
			cur = mm[k]
		default:
			return ""
		}
		if cur == nil {
			return ""
		}
	}
	s, _ := cur.(string)
	return s
}

func orgSettingMs(org *db.Object, key string) int64 {
	settings, _ := org.Body["settings"].(map[string]any)
	authSettings, _ := settings["auth"].(map[string]any)
	switch v := authSettings[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

func graphUpdatedAt(org *db.Object) int64 {
	switch v := org.Body["graphUpdatedAt"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}
