package devices

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/db"
)

func grantTestCtx(org *db.Object, user *db.Object) *api.Context {
	return &api.Context{
		Ctx:    context.Background(),
		Now:    2000,
		Host:   "api.test",
		Auth:   &auth.Context{Type: "tokenAuthContext", Org: org, User: user},
		Action: &api.Action{Type: "envkey/api/CREATE_DEVICE_GRANT"},
	}
}

func hasPrefixScope(scopes []db.Scope, pkey string) bool {
	for _, s := range scopes {
		if s.Pkey == pkey && s.PkeyPrefix && s.Scope == "" {
			return true
		}
	}
	return false
}

func TestCreateDeviceGrantDeletesReplacedGrantKeys(t *testing.T) {
	org := &db.Object{Body: map[string]any{
		"id": "org-1", "type": "org",
		"settings": map[string]any{"auth": map[string]any{"deviceGrantExpirationMs": float64(1000)}},
	}}
	user := &db.Object{Body: map[string]any{
		"id": "user-1", "type": "orgUser", "email": "user@example.com",
	}}
	expired := &db.Object{Body: map[string]any{
		"id": "expired-grant", "type": "deviceGrant", "granteeId": "user-1",
		"expiresAt": float64(1000), "acceptedAt": float64(0),
	}}
	g := map[string]*db.Object{"org-1": org, "user-1": user, "expired-grant": expired}
	c := grantTestCtx(org, user)
	res, err := CreateDeviceGrant.Update(c, json.RawMessage(
		`{"granteeId":"user-1","identityHash":"hash-1","pubkey":{"keys":{"signingKey":"x"}}}`),
		g, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	if !hasPrefixScope(res.Items.HardDeleteScopes, "encryptedKeys|org-1|user-1|expired-grant") {
		t.Fatalf("replaced grant encrypted keys not deleted: %+v", res.Items.HardDeleteScopes)
	}
}

func TestAcceptDeviceGrantDeletesGrantKeys(t *testing.T) {
	org := &db.Object{Body: map[string]any{
		"id": "org-1", "type": "org",
		"settings": map[string]any{"auth": map[string]any{"tokenExpirationMs": float64(1000)}},
	}}
	user := &db.Object{Body: map[string]any{
		"id": "user-1", "type": "orgUser", "email": "user@example.com",
	}}
	grant := &db.Object{Body: map[string]any{
		"id": "grant-1", "type": "deviceGrant", "granteeId": "user-1",
		"deviceId": "device-1", "expiresAt": float64(9999), "acceptedAt": float64(0),
	}}
	g := map[string]*db.Object{"org-1": org, "user-1": user, "grant-1": grant}
	c := grantTestCtx(org, user)
	c.Auth.DeviceGrant = grant
	res, err := AcceptDeviceGrant.Update(c, json.RawMessage(
		`{"device":{"name":"new-device","pubkey":{"keys":{"signingKey":"x"}}}}`),
		g, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	if !hasPrefixScope(res.Items.HardDeleteScopes, "encryptedKeys|org-1|user-1|grant-1") {
		t.Fatalf("accepted grant encrypted keys not deleted: %+v", res.Items.HardDeleteScopes)
	}
}
