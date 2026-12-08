package auth

import (
	"context"
	"encoding/json"
	"time"

	xcrypto "github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/rbac"
)

// ApiError mirrors Api.ApiError: an HTTP status + message the handler maps to the
// error envelope.
type ApiError struct {
	Message string
	Code    int
}

func (e *ApiError) Error() string { return e.Message }

func apiErr(code int, msg string) *ApiError { return &ApiError{Message: msg, Code: code} }

// Params is the union of Api.Auth.ApiAuthParams fields (parsed from the payload).
type Params struct {
	Type         string `json:"type"`
	Token        string `json:"token"`
	UserID       string `json:"userId"`
	OrgID        string `json:"orgId"`
	DeviceID     string `json:"deviceId"`
	Signature    string `json:"signature"`
	IdentityHash string `json:"identityHash"`
	EmailToken   string `json:"emailToken"`
	ProviderID   string `json:"providerId"`
	Secret       string `json:"secret"`
}

// License is the community license (static; community never enforces limits).
type License struct {
	Type             string `json:"type"`
	ID               string `json:"id"`
	Env              string `json:"env"`
	OrgBillingID     string `json:"orgBillingId"`
	Plan             string `json:"plan"`
	HostType         string `json:"hostType"`
	ExpiresAt        int64  `json:"expiresAt"`
	MaxUsers         int64  `json:"maxUsers"`
	MaxDevices       int64  `json:"maxDevices"`
	MaxServerEnvkeys int64  `json:"maxServerEnvkeys"`
	CreatedAt        int64  `json:"createdAt"`
}

// CommunityLicense mirrors community_license.getCommunityLicense (all limits -1).
func CommunityLicense(envName string) License {
	return License{
		Type: "license", ID: "community-license", Env: envName,
		OrgBillingID: "community-billing-id", Plan: "free", HostType: "community",
		ExpiresAt: -1, MaxUsers: -1, MaxDevices: -1, MaxServerEnvkeys: -1, CreatedAt: 0,
	}
}

// Context is the authenticated request context. It holds the loaded graph objects
// (as decoded db rows) plus the computed org role/permissions and license that
// downstream handlers authorize against.
type Context struct {
	Type           string
	Org            *db.Object
	User           *db.Object
	OrgRole        rbac.OrgRole
	OrgRoleID      string
	OrgPermissions map[string]bool
	License        License
	OrgUserDevice  *db.Object
	AuthToken      *db.Object
	Invite         *db.Object
	DeviceGrant    *db.Object
	RecoveryKey    *db.Object
}

// DeviceID is the auth context's "device" (handler.ts deviceId / userGraphDeviceId):
// the real device for token auth, the invite/grant/recovery-key id otherwise.
func (a *Context) DeviceID() string {
	id := func(o *db.Object) string { s, _ := o.Body["id"].(string); return s }
	if a.Type == "cliUserAuthContext" {
		return "cli"
	}
	switch {
	case a.OrgUserDevice != nil:
		return id(a.OrgUserDevice)
	case a.Invite != nil:
		return id(a.Invite)
	case a.DeviceGrant != nil:
		return id(a.DeviceGrant)
	case a.RecoveryKey != nil:
		return id(a.RecoveryKey)
	}
	return ""
}

// EncryptedByID is the "encryptedById" stamp on key rows: the device for token
// auth, the user for CLI auth (getEnvParamsTransactionItems' encryptedById).
func (a *Context) EncryptedByID() string {
	if a.OrgUserDevice != nil {
		if id, ok := a.OrgUserDevice.Body["id"].(string); ok {
			return id
		}
	}
	if a.User != nil {
		if id, ok := a.User.Body["id"].(string); ok {
			return id
		}
	}
	return a.DeviceID()
}

// Authenticate mirrors api/shared/src/auth.authenticate for the community
// (non-cloud) server: load the caller's objects by auth-param type, apply the
// guards in the TS order, verify the request signature, then resolve the org
// role + permissions + license. IS_CLOUD org-stats guards are omitted (community
// never sets them).
func Authenticate(ctx context.Context, tx db.DBTX, p Params, ip string, now int64, envName string) (*Context, error) {
	var (
		shouldHaveAuthToken                                                   bool
		shouldHaveOrgUserDevice                                               bool
		authToken, user, org, orgUserDevice, invite, deviceGrant, recoveryKey *db.Object
	)

	switch p.Type {
	case "tokenAuthParams":
		shouldHaveAuthToken = true
		shouldHaveOrgUserDevice = true
		var err error
		if authToken, err = getAuthToken(ctx, tx, p.OrgID, p.UserID, p.DeviceID, p.Token); err != nil {
			return nil, err
		}
		if user, err = db.GetDB(ctx, tx, graphkey.OrgUser(p.OrgID, p.UserID), nil, ""); err != nil {
			return nil, err
		}
		if org, err = db.GetDB(ctx, tx, graphkey.Org(p.OrgID), nil, ""); err != nil {
			return nil, err
		}
		if orgUserDevice, err = db.GetDBBySecondaryIndex(ctx, tx, p.DeviceID, nil, ""); err != nil {
			return nil, err
		}

	case "cliAuthParams":
		var err error
		if user, err = db.GetDB(ctx, tx, graphkey.CliUser(p.OrgID, p.UserID), nil, ""); err != nil {
			return nil, err
		}
		if org, err = db.GetDB(ctx, tx, graphkey.Org(p.OrgID), nil, ""); err != nil {
			return nil, err
		}

	case "loadInviteAuthParams", "acceptInviteAuthParams":
		if p.EmailToken == "" {
			return nil, apiErr(404, "not found")
		}
		pointer, err := db.GetDB(ctx, tx, db.DbKey{Pkey: "invite|" + p.IdentityHash, Skey: p.EmailToken}, nil, "")
		if err != nil {
			return nil, err
		}
		if pointer == nil || xcrypto.Sha256(p.EmailToken) != xcrypto.Sha256(pointer.Skey) {
			return nil, apiErr(404, "not found")
		}
		orgID := bodyStr(pointer, "orgId")
		if org, err = db.GetDB(ctx, tx, graphkey.Org(orgID), nil, ""); err != nil {
			return nil, err
		}
		if invite, err = db.GetDBBySecondaryIndex(ctx, tx, bodyStr(pointer, "inviteId"), nil, ""); err != nil {
			return nil, err
		}
		if invite == nil || invite.DeletedAt != nil && *invite.DeletedAt > 0 || bodyNum(invite, "acceptedAt") > 0 {
			return nil, apiErr(404, "not found")
		}
		if now >= int64(bodyNum(invite, "expiresAt")) {
			return nil, apiErr(401, "invite expired")
		}
		if user, err = db.GetDB(ctx, tx, graphkey.OrgUser(orgID, bodyStr(invite, "inviteeId")), nil, ""); err != nil {
			return nil, err
		}

	case "loadDeviceGrantAuthParams", "acceptDeviceGrantAuthParams":
		if p.EmailToken == "" {
			return nil, apiErr(404, "not found")
		}
		pointer, err := db.GetDB(ctx, tx, db.DbKey{Pkey: "deviceGrant|" + p.IdentityHash, Skey: p.EmailToken}, nil, "")
		if err != nil {
			return nil, err
		}
		if pointer == nil || xcrypto.Sha256(p.EmailToken) != xcrypto.Sha256(pointer.Skey) {
			return nil, apiErr(404, "not found")
		}
		orgID := bodyStr(pointer, "orgId")
		if org, err = db.GetDB(ctx, tx, graphkey.Org(orgID), nil, ""); err != nil {
			return nil, err
		}
		if deviceGrant, err = db.GetDBBySecondaryIndex(ctx, tx, bodyStr(pointer, "deviceGrantId"), nil, ""); err != nil {
			return nil, err
		}
		if deviceGrant == nil || deviceGrant.DeletedAt != nil && *deviceGrant.DeletedAt > 0 || bodyNum(deviceGrant, "acceptedAt") > 0 {
			return nil, apiErr(404, "not found")
		}
		if now >= int64(bodyNum(deviceGrant, "expiresAt")) {
			return nil, apiErr(401, "deviceGrant expired")
		}
		if user, err = db.GetDB(ctx, tx, graphkey.OrgUser(orgID, bodyStr(deviceGrant, "granteeId")), nil, ""); err != nil {
			return nil, err
		}

	case "loadRecoveryKeyAuthParams", "redeemRecoveryKeyAuthParams":
		pointer, err := db.GetDB(ctx, tx, db.DbKey{Pkey: "recoveryKey|" + p.IdentityHash, Skey: "recoveryKeyPointer"}, nil, "")
		if err != nil {
			return nil, err
		}
		if pointer == nil {
			return nil, apiErr(404, "not found")
		}
		orgID := bodyStr(pointer, "orgId")
		if org, err = db.GetDB(ctx, tx, graphkey.Org(orgID), nil, ""); err != nil {
			return nil, err
		}
		if recoveryKey, err = db.GetDBBySecondaryIndex(ctx, tx, bodyStr(pointer, "recoveryKeyId"), nil, ""); err != nil {
			return nil, err
		}
		if recoveryKey == nil || recoveryKey.DeletedAt != nil && *recoveryKey.DeletedAt > 0 || bodyNum(recoveryKey, "redeemedAt") > 0 {
			return nil, apiErr(404, "not found")
		}
		if user, err = db.GetDB(ctx, tx, graphkey.OrgUser(orgID, bodyStr(recoveryKey, "userId")), nil, ""); err != nil {
			return nil, err
		}

	case "bearerTokenAuthParams":
		if p.Secret == "" {
			return nil, apiErr(401, "This request requires a Bearer token in the Authorization header")
		}
		provider, orgObj, err := getScimProvider(ctx, tx, p.ProviderID)
		if err != nil {
			return nil, err
		}
		if provider == nil {
			// dangling pointer row (provider hard-deleted): TS mustGetScimProvider
			// turns this into a 500, never a nil dereference
			return nil, apiErr(500, "The provisioning provider lookup failed")
		}
		if provider.DeletedAt != nil && *provider.DeletedAt > 0 {
			return nil, apiErr(410, "Provider deleted")
		}
		if orgObj == nil || orgObj.DeletedAt != nil && *orgObj.DeletedAt > 0 {
			return nil, apiErr(404, "Provider org not found")
		}
		if bodyStr(provider, "authSecretHash") != xcrypto.Sha256(p.Secret) {
			// TS delays 500ms to throttle online brute force
			time.Sleep(500 * time.Millisecond)
			return nil, apiErr(401, "invalid bearer token credentials")
		}
		return &Context{
			Type: "provisioningBearerAuthContext", Org: orgObj,
			License: CommunityLicense(envName),
		}, nil
	}

	// Common guards, in the TS order.
	if org == nil || isDeleted(org) {
		return nil, apiErr(404, "org not found")
	}
	if ips := bodyStrSlice(org, "localIpsAllowed"); len(ips) > 0 {
		if !IPMatchesAny(ip, ips) {
			return nil, apiErr(401, "ip not permitted")
		}
	}
	if user == nil || isDeleted(user) || bodyNum(user, "deactivatedAt") > 0 {
		return nil, apiErr(404, "user not found")
	}
	if shouldHaveOrgUserDevice && (orgUserDevice == nil || isDeleted(orgUserDevice) || bodyNum(orgUserDevice, "deactivatedAt") > 0) {
		return nil, apiErr(404, "device not found")
	}
	if shouldHaveAuthToken {
		if authToken == nil || isDeleted(authToken) {
			return nil, apiErr(401, "token invalid")
		}
		if now >= int64(bodyNum(authToken, "expiresAt")) {
			return nil, apiErr(401, "token expired")
		}
	}

	// Org-user/device validity (invite/device-grant loads are exempt).
	loadOrAcceptInviteOrGrant := p.Type == "loadInviteAuthParams" || p.Type == "acceptInviteAuthParams" ||
		p.Type == "loadDeviceGrantAuthParams" || p.Type == "acceptDeviceGrantAuthParams"
	deviceIDs := bodyStrSlice(user, "deviceIds")
	orgUserInvalid := bodyStr(user, "type") == "orgUser" &&
		(!(bodyBool(user, "isCreator") || bodyNum(user, "inviteAcceptedAt") > 0 || loadOrAcceptInviteOrGrant) ||
			(orgUserDevice != nil && !contains(deviceIDs, bodyStr(orgUserDevice, "id"))))
	deviceInvalid := shouldHaveOrgUserDevice &&
		(orgUserDevice == nil || isDeleted(orgUserDevice) || bodyNum(orgUserDevice, "deactivatedAt") > 0 ||
			bodyNum(orgUserDevice, "approvedAt") == 0 || signingKeyOf(orgUserDevice) == "")
	if orgUserInvalid || deviceInvalid {
		return nil, apiErr(401, "invalid credentials")
	}

	// Signature check over JSON.stringify(signedData array).
	if err := checkRequestSignature(p, user, orgUserDevice, invite, deviceGrant, recoveryKey); err != nil {
		return nil, err
	}

	// Resolve org role + permissions + license.
	orgRoleID := bodyStr(user, "orgRoleId")
	graph, err := loadOrgRoleGraph(ctx, tx, bodyStr(org, "id"))
	if err != nil {
		return nil, err
	}

	authType := contextTypeForParams(p.Type)
	return &Context{
		Type:           authType,
		Org:            org,
		User:           user,
		OrgRole:        graph[orgRoleID],
		OrgRoleID:      orgRoleID,
		OrgPermissions: rbac.GetOrgPermissions(graph, orgRoleID),
		License:        CommunityLicense(envName),
		OrgUserDevice:  orgUserDevice,
		AuthToken:      authToken,
		Invite:         invite,
		DeviceGrant:    deviceGrant,
		RecoveryKey:    recoveryKey,
	}, nil
}

func checkRequestSignature(p Params, user, orgUserDevice, invite, deviceGrant, recoveryKey *db.Object) error {
	// TS guards the whole check on `if (signature && ...)`: no signature → skip.
	if p.Signature == "" {
		return nil
	}
	var signedData []string
	var pubkeyObj *db.Object
	switch {
	case p.Type == "tokenAuthParams" && orgUserDevice != nil:
		signedData = []string{p.Token, p.UserID, p.OrgID, p.DeviceID}
		pubkeyObj = orgUserDevice
	case p.Type == "cliAuthParams" && bodyStr(user, "type") == "cliUser":
		signedData = []string{p.UserID, p.OrgID}
		pubkeyObj = user
	case p.Type == "acceptInviteAuthParams" && invite != nil:
		signedData = []string{p.IdentityHash, p.EmailToken}
		pubkeyObj = invite
	case p.Type == "acceptDeviceGrantAuthParams" && deviceGrant != nil:
		signedData = []string{p.IdentityHash, p.EmailToken}
		pubkeyObj = deviceGrant
	case p.Type == "redeemRecoveryKeyAuthParams" && recoveryKey != nil:
		signedData = []string{p.IdentityHash}
		pubkeyObj = recoveryKey
	default:
		// TS only verifies signatures for the auth contexts it knows; a signature
		// on load* params is ignored, not rejected
		return nil
	}
	if pubkeyObj == nil {
		return apiErr(401, "invalid signature")
	}
	payload, _ := json.Marshal(signedData)
	if !xcrypto.VerifyDetached(string(payload), p.Signature, signingKeyOf(pubkeyObj)) {
		return apiErr(401, "invalid signature")
	}
	return nil
}

func contextTypeForParams(t string) string {
	switch t {
	case "tokenAuthParams":
		return "tokenAuthContext"
	case "cliAuthParams":
		return "cliUserAuthContext"
	case "loadInviteAuthParams", "acceptInviteAuthParams":
		return "inviteAuthContext"
	case "loadDeviceGrantAuthParams", "acceptDeviceGrantAuthParams":
		return "deviceGrantAuthContext"
	case "loadRecoveryKeyAuthParams", "redeemRecoveryKeyAuthParams":
		return "recoveryKeyAuthContext"
	}
	return ""
}

func getAuthToken(ctx context.Context, tx db.DBTX, orgID, userID, deviceID, token string) (*db.Object, error) {
	o, err := db.GetDB(ctx, tx, GetAuthTokenKey(orgID, userID, deviceID, token), nil, "")
	if err != nil || o == nil {
		return nil, err
	}
	if !TokenMatches(token, bodyStr(o, "token")) {
		return nil, nil
	}
	return o, nil
}

func getScimProvider(ctx context.Context, tx db.DBTX, providerID string) (*db.Object, *db.Object, error) {
	pointer, err := db.GetDB(ctx, tx, db.DbKey{Pkey: providerID, Skey: "scimProvisioningProviderPointer"}, nil, "")
	if err != nil {
		return nil, nil, err
	}
	if pointer == nil {
		return nil, nil, apiErr(404, "A SCIM provider was not found with the id "+providerID)
	}
	orgID := bodyStr(pointer, "orgId")
	provider, err := db.GetDB(ctx, tx, graphkey.ScimProvisioningProvider(orgID, providerID), nil, "")
	if err != nil {
		return nil, nil, err
	}
	org, err := db.GetDB(ctx, tx, graphkey.Org(orgID), nil, "")
	return provider, org, err
}

func loadOrgRoleGraph(ctx context.Context, tx db.DBTX, orgID string) (map[string]rbac.OrgRole, error) {
	rows, err := db.Query(ctx, tx, db.QueryParams{Pkey: []string{orgID}, Scope: []string{"g|orgRole|"}})
	if err != nil {
		return nil, err
	}
	graph := make(map[string]rbac.OrgRole, len(rows))
	for i := range rows {
		o := &rows[i]
		role := rbac.OrgRole{
			Type:              bodyStr(o, "type"),
			IsDefault:         bodyBool(o, "isDefault"),
			DefaultName:       bodyStr(o, "defaultName"),
			Permissions:       bodyStrSlice(o, "permissions"),
			AddPermissions:    bodyStrSlice(o, "addPermissions"),
			RemovePermissions: bodyStrSlice(o, "removePermissions"),
		}
		if e := bodyStr(o, "extendsRoleId"); e != "" {
			role.ExtendsRoleId = &e
		}
		graph[bodyStr(o, "id")] = role
	}
	return graph, nil
}

// --- body-map readers (values come from json.Unmarshal: numbers are float64) ---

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

func bodyNum(o *db.Object, k string) float64 {
	if o == nil {
		return 0
	}
	n, _ := o.Body[k].(float64)
	return n
}

func bodyStrSlice(o *db.Object, k string) []string {
	if o == nil {
		return nil
	}
	raw, ok := o.Body[k].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func signingKeyOf(o *db.Object) string {
	if o == nil {
		return ""
	}
	// pubkey may arrive as raw bytes (db.decodeBody keeps crypto material
	// verbatim); decode it rather than assuming a decoded map.
	var pk map[string]any
	switch v := o.Body["pubkey"].(type) {
	case map[string]any:
		pk = v
	case json.RawMessage:
		json.Unmarshal(v, &pk)
	}
	keys, _ := pk["keys"].(map[string]any)
	s, _ := keys["signingKey"].(string)
	return s
}

func isDeleted(o *db.Object) bool { return o != nil && o.DeletedAt != nil && *o.DeletedAt > 0 }

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
