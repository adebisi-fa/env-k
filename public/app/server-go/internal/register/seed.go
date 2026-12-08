// Package register builds the default org graph a new org is seeded with,
// mirroring api/shared/src/api_handlers/registrations.ts.
package register

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/rbac"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// Payload is the community REGISTER payload, limited to what the handler reads.
// Pubkey and SignedTrustedRoot stay raw so they are stored byte-for-byte as the
// client sent them (the TS stores the parsed object, which keeps the client's
// key order).
type Payload struct {
	HostType               string `json:"hostType"`
	Provider               string `json:"provider"`
	CommunityAuth          string `json:"communityAuth"`
	EmailVerificationToken string `json:"emailVerificationToken"`
	Test                   bool   `json:"test"`
	User                   struct {
		Email     string `json:"email"`
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
	} `json:"user"`
	Org struct {
		Name     string         `json:"name"`
		Settings map[string]any `json:"settings"`
	} `json:"org"`
	Device struct {
		Name              string          `json:"name"`
		Pubkey            json.RawMessage `json:"pubkey"`
		SignedTrustedRoot json.RawMessage `json:"signedTrustedRoot"`
	} `json:"device"`
}

// Session is what a registration produced: the rows to write and the values the
// tokenSession response is built from.
type Session struct {
	OrgID, UserID, DeviceID, Token  string
	Email, FirstName, LastName, UID string
	Provider                        string
	Items                           db.ObjectTransactionItems
	Graph                           map[string]*db.Object
}

// Seed builds the default org graph: 3 environment roles, 5 app roles, 3 org
// roles, the app-role/environment-role join rows for the app roles without full
// environment permissions, plus the org, creator, root device, auth token and the
// two lookup rows. now is the action timestamp.
func Seed(p *Payload, now int64) (*Session, error) {
	token, err := crypto.SecureRandomAlphanumeric(22)
	if err != nil {
		return nil, err
	}
	ids := uid.N(3)
	userID, orgID, deviceID := ids[0], ids[1], ids[2]
	email := strings.ToLower(strings.TrimSpace(p.User.Email))

	envIDs := uid.N(3)
	envRoles := []struct {
		id, name, description string
		hasLocalKeys          bool
		orderIndex            int64
	}{
		{envIDs[0], "Development", "Default development environment", true, 0},
		{envIDs[1], "Staging", "Default staging environment", false, 1},
		{envIDs[2], "Production", "Default production environment", false, 2},
	}
	envPuts := make([]db.Put, 0, len(envRoles))
	for _, e := range envRoles {
		envPuts = append(envPuts, put(graphkey.EnvironmentRole(orgID, e.id), map[string]any{
			"type": "environmentRole", "id": e.id,
			"defaultName": e.name, "name": e.name,
			"defaultDescription": e.description, "description": e.description,
			"isDefault": true, "hasLocalKeys": e.hasLocalKeys, "hasServers": true,
			"defaultAllApps": true, "defaultAllBlocks": true,
			"settings": map[string]any{"autoCommit": false},
		}, now, &e.orderIndex))
	}

	appIDs := uid.N(5)
	appDevID, appProdID, appAdminID, appOrgAdminID, appOrgOwnerID :=
		appIDs[0], appIDs[1], appIDs[2], appIDs[3], appIDs[4]
	appRoles := []struct {
		id, name, description string
		orderIndex            int64
		hasFull               bool
		canManage, canInvite  []string
	}{
		{appDevID, "Developer", "Can view or update development and staging environments. Can see whether production variables are set, but can't read their values.", 4, false, []string{}, []string{}},
		{appProdID, "DevOps", "Can view or update development, staging, and production environments. Can manage servers. Can connect and disconnect blocks.", 3, false, []string{}, []string{}},
		{appAdminID, "Admin", "Can view and update all environments. Can manage servers, manage users, manage CLI keys, and update app settings. Can connect and disconnect blocks. Can read app logs.", 2, true, []string{appDevID, appProdID}, []string{appDevID, appProdID, appAdminID}},
		{appOrgAdminID, "Org Admin", "Can view and update all environments. Can manage servers, manage users, manage CLI keys, and update app settings. Can read app logs.", 1, true, []string{appDevID, appProdID, appAdminID}, []string{appDevID, appProdID, appAdminID}},
		{appOrgOwnerID, "Org Owner", "Can view and update all environments. Can manage servers, manage users, manage CLI keys, and update app settings. Can read app logs.", 0, true, []string{appDevID, appProdID, appAdminID}, []string{appDevID, appProdID, appAdminID}},
	}
	appPuts := make([]db.Put, 0, len(appRoles))
	for _, a := range appRoles {
		appPuts = append(appPuts, put(graphkey.AppRole(orgID, a.id), map[string]any{
			"type": "appRole", "id": a.id,
			"defaultName": a.name, "name": a.name,
			"defaultDescription": a.description, "description": a.description,
			"isDefault": true, "hasFullEnvironmentPermissions": a.hasFull,
			"canHaveCliUsers":     true,
			"canManageAppRoleIds": a.canManage, "canInviteAppRoleIds": a.canInvite,
			"defaultAllApps": true,
		}, now, &a.orderIndex))
	}

	roleIDs := uid.N(3)
	basicRoleID, orgAdminRoleID, orgOwnerRoleID := roleIDs[0], roleIDs[1], roleIDs[2]
	orgPuts := []db.Put{
		put(graphkey.OrgRole(orgID, basicRoleID), map[string]any{
			"type": "orgRole", "id": basicRoleID,
			"defaultName": "Basic User", "name": "Basic User",
			"defaultDescription": "Permissions are granted on a per-app basis",
			"description":        "Permissions are granted on a per-app basis.",
			"isDefault":          true, "canHaveCliUsers": true,
			"canManageOrgRoleIds": []string{}, "canInviteOrgRoleIds": []string{basicRoleID},
		}, now, ptr(int64(2))),
		put(graphkey.OrgRole(orgID, orgAdminRoleID), map[string]any{
			"type": "orgRole", "id": orgAdminRoleID,
			"defaultName": "Org Admin", "name": "Org Admin",
			"defaultDescription": "Admin access to all apps and blocks. Can manage users and groups at org level. Can manage app and environment roles. Can manage org settings. Can read org logs.",
			"description":        "Admin access to all apps and blocks. Can manage users and groups at org level. Can manage app and environment roles. Can manage org settings. Can read org logs.",
			"isDefault":          true, "canManageOrgRoleIds": []string{basicRoleID},
			"canInviteOrgRoleIds": []string{basicRoleID, orgAdminRoleID},
			"canHaveCliUsers":     true, "autoAppRoleId": appOrgAdminID,
		}, now, ptr(int64(1))),
		put(graphkey.OrgRole(orgID, orgOwnerRoleID), map[string]any{
			"type": "orgRole", "id": orgOwnerRoleID,
			"defaultName": "Org Owner", "name": "Org Owner",
			"defaultDescription": "Total access. Can manage org settings, authentication settings, and billing, along with everything else.",
			"description":        "Total access. Can manage org settings, authentication settings, and billing, along with everything else.",
			"isDefault":          true, "canManageAllOrgRoles": true, "canInviteAllOrgRoles": true,
			"canHaveCliUsers": false, "autoAppRoleId": appOrgOwnerID,
		}, now, ptr(int64(0))),
	}

	// join rows only for app roles without full environment permissions
	arerPuts := []db.Put{}
	for _, a := range appRoles {
		if a.hasFull {
			continue
		}
		for _, e := range envRoles {
			id := uid.New()
			arerPuts = append(arerPuts, put(graphkey.AppRoleEnvironmentRole(orgID, id), map[string]any{
				"type": "appRoleEnvironmentRole", "id": id,
				"appRoleId": a.id, "environmentRoleId": e.id,
				"permissions": rbac.EnvPermissionsByDefaultRole[a.name][e.name],
			}, now, nil))
		}
	}

	orgPut := put(graphkey.Org(orgID), map[string]any{
		"type": "org", "id": orgID,
		"name":           strings.TrimSpace(p.Org.Name),
		"settings":       p.Org.Settings,
		"graphUpdatedAt": now, "replicatedAt": -1,
		"serverEnvkeyCount":       0,
		"deviceLikeCount":         1,
		"activeUserOrInviteCount": 1,
		"creatorId":               userID,
		// community is never a v1 upgrade and never sends lifecycle emails
		"envUpdateRequiresClientVersion": "2.4.0",
		"upgradedCrypto-2.1.0":           true,
		"optimizeEmptyEnvs":              true,
		"importedFromV1":                 false,
	}, now, nil)

	userPut := put(graphkey.OrgUser(orgID, userID), map[string]any{
		"provider": p.Provider,
		"type":     "orgUser", "id": userID,
		"uid": email, "email": email,
		"firstName": strings.TrimSpace(p.User.FirstName),
		"lastName":  strings.TrimSpace(p.User.LastName),
		"deviceIds": []string{deviceID},
		"isCreator": true, "orgRoleId": orgOwnerRoleID, "orgRoleUpdatedAt": now,
	}, now, nil)

	devicePut := put(graphkey.OrgUserDevice(orgID, userID, deviceID), map[string]any{
		"type": "orgUserDevice", "id": deviceID, "userId": userID,
		"isRoot": true, "name": p.Device.Name,
		"pubkey":               p.Device.Pubkey,
		"pubkeyId":             crypto.GetPubkeyHashRaw(p.Device.Pubkey),
		"signedTrustedRoot":    p.Device.SignedTrustedRoot,
		"trustedRootUpdatedAt": now, "pubkeyUpdatedAt": now,
		"approvedByType": "creator", "approvedAt": now,
	}, now, nil)

	// The TS computes expiresAt from Date.now() rather than the action timestamp;
	// kept for parity of the stored row.
	tokenKey := auth.GetAuthTokenKey(orgID, userID, deviceID, token)
	tokenPut := put(tokenKey, map[string]any{
		"type": "authToken", "token": token,
		"orgId": orgID, "deviceId": deviceID, "userId": userID,
		"provider": p.Provider, "uid": email,
		"expiresAt": time.Now().UnixMilli() + tokenExpirationMs(p),
	}, now, nil)

	emailLookup := db.Put{
		Pkey: "email|" + email, Skey: orgID + "|" + userID, CreatedAt: now, UpdatedAt: now,
		Body: map[string]any{"type": "userIdByEmail", "email": email, "userId": userID, "orgId": orgID},
	}
	providerUID := strings.Join([]string{p.Provider, email}, "|")
	providerLookup := db.Put{
		Pkey: "provider|" + providerUID, Skey: orgID, CreatedAt: now, UpdatedAt: now,
		Body: map[string]any{"type": "userIdByProviderUid", "providerUid": providerUID,
			"userId": userID, "orgId": orgID},
	}

	puts := append([]db.Put{orgPut, userPut, devicePut, tokenPut, emailLookup, providerLookup},
		orgPuts...)
	puts = append(puts, envPuts...)
	puts = append(puts, appPuts...)
	puts = append(puts, arerPuts...)

	// the in-memory graph the response is computed from excludes the token and the
	// two lookup rows, exactly as the TS orgGraph does
	graphPuts := append([]db.Put{orgPut, userPut, devicePut}, orgPuts...)
	graphPuts = append(graphPuts, envPuts...)
	graphPuts = append(graphPuts, appPuts...)
	graphPuts = append(graphPuts, arerPuts...)

	return &Session{
		OrgID: orgID, UserID: userID, DeviceID: deviceID, Token: token,
		Email: email, FirstName: userPut.Body["firstName"].(string),
		LastName: userPut.Body["lastName"].(string), UID: email,
		Provider: p.Provider,
		Items:    db.ObjectTransactionItems{Puts: puts},
		Graph:    graphOf(graphPuts),
	}, nil
}

// Response is the tokenSession result: the api user graph plus the session fields.
func (s *Session) Response(now int64, deploymentTag, envName string) (map[string]any, error) {
	license := map[string]any{}
	raw, err := json.Marshal(auth.CommunityLicense(envName))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &license); err != nil {
		return nil, err
	}
	return map[string]any{
		"type":  "tokenSession",
		"orgId": s.OrgID, "token": s.Token, "provider": s.Provider,
		"uid": s.UID, "email": s.Email, "firstName": s.FirstName, "lastName": s.LastName,
		"userId": s.UserID, "deviceId": s.DeviceID, "orgUserDeviceId": s.DeviceID,
		"graph":          graph.GetApiUserGraph(s.Graph, s.OrgID, s.UserID, s.DeviceID, license),
		"graphUpdatedAt": now, "timestamp": now,
		"hostType": "self-hosted", "deploymentTag": deploymentTag,
	}, nil
}

func put(key db.DbKey, body map[string]any, now int64, orderIndex *int64) db.Put {
	p := db.Put{Pkey: key.Pkey, Skey: key.Skey, Body: body,
		CreatedAt: now, UpdatedAt: now, OrderIndex: orderIndex}
	if key.SecondaryIndex != "" {
		p.SecondaryIndex = &key.SecondaryIndex
	}
	return p
}

// graphOf indexes puts by body id, as R.indexBy(R.prop("id"), ...) does.
func graphOf(puts []db.Put) map[string]*db.Object {
	g := make(map[string]*db.Object, len(puts))
	for _, p := range puts {
		id, _ := p.Body["id"].(string)
		if id == "" {
			continue
		}
		g[id] = &db.Object{Pkey: p.Pkey, Skey: p.Skey, Body: p.Body,
			CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, OrderIndex: p.OrderIndex,
			SecondaryIndex: p.SecondaryIndex}
	}
	return g
}

func tokenExpirationMs(p *Payload) int64 {
	// getDefaultOrgSettings(): 4 weeks. Registration payloads are not schema
	// validated here, so never mint an already-expired token.
	const defaultTokenExpirationMs int64 = 1000 * 60 * 60 * 24 * 7 * 4
	auth, _ := p.Org.Settings["auth"].(map[string]any)
	switch v := auth["tokenExpirationMs"].(type) {
	case float64:
		if int64(v) > 0 {
			return int64(v)
		}
	case json.Number:
		if n, _ := v.Int64(); n > 0 {
			return n
		}
	}
	return defaultTokenExpirationMs
}

func ptr[T any](v T) *T { return &v }
