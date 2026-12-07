package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
)

// Integration: seed an org + creator orgUser + approved device + auth token +
// default org role in a rolled-back txn, then drive Authenticate through the
// token-auth path (valid, expired token, bad signature, blocked IP). Run with
// DB_INTEGRATION=1 + DATABASE_* env.
func TestAuthenticateIntegration(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") == "" {
		t.Skip("set DB_INTEGRATION=1 + DATABASE_* env to run against a live MySQL")
	}
	pool, err := db.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx := context.Background()

	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	const (
		orgID, userID, deviceID, roleID = "go-auth-org", "go-auth-user", "go-auth-dev", "go-auth-role"
		token                           = "tok-abc"
	)

	// signing keypair for the device
	pub, priv, _ := ed25519.GenerateKey(nil)
	signingKeyB64 := base64.StdEncoding.EncodeToString(pub)

	pubkey := map[string]any{"keys": map[string]any{"signingKey": signingKeyB64, "encryptionKey": ""}}
	dev := deviceID

	puts := []db.Put{
		{Pkey: graphkey.Org(orgID).Pkey, Skey: graphkey.Org(orgID).Skey,
			Body: map[string]any{"id": orgID, "type": "org", "replicatedAt": 0}, CreatedAt: 1, UpdatedAt: 1},
		{Pkey: graphkey.OrgUser(orgID, userID).Pkey, Skey: graphkey.OrgUser(orgID, userID).Skey,
			Body:      map[string]any{"id": userID, "type": "orgUser", "isCreator": true, "orgRoleId": roleID, "deviceIds": []string{deviceID}},
			CreatedAt: 1, UpdatedAt: 1},
		{Pkey: graphkey.OrgUserDevice(orgID, userID, deviceID).Pkey, Skey: graphkey.OrgUserDevice(orgID, userID, deviceID).Skey,
			SecondaryIndex: &dev,
			Body:           map[string]any{"id": deviceID, "type": "orgUserDevice", "approvedAt": 100, "pubkey": pubkey},
			CreatedAt:      1, UpdatedAt: 1},
		{Pkey: GetAuthTokenKey(orgID, userID, deviceID, token).Pkey, Skey: GetAuthTokenKey(orgID, userID, deviceID, token).Skey,
			Body: map[string]any{"type": "authToken", "token": token, "expiresAt": 99999999999999}, CreatedAt: 1, UpdatedAt: 1},
		{Pkey: graphkey.OrgRole(orgID, roleID).Pkey, Skey: graphkey.OrgRole(orgID, roleID).Skey,
			Body: map[string]any{"id": roleID, "type": "orgRole", "isDefault": true, "defaultName": "Org Owner"}, CreatedAt: 1, UpdatedAt: 1},
	}
	stmts, err := db.ObjectTransactionStatements(db.ObjectTransactionItems{Puts: puts}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	sign := func(data []string) string {
		b, _ := json.Marshal(data)
		return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b))
	}

	base := Params{Type: "tokenAuthParams", OrgID: orgID, UserID: userID, DeviceID: deviceID, Token: token}

	t.Run("valid token auth", func(t *testing.T) {
		p := base
		p.Signature = sign([]string{token, userID, orgID, deviceID})
		c, err := Authenticate(ctx, tx, p, "1.2.3.4", 5000, "test")
		if err != nil {
			t.Fatalf("valid auth failed: %v", err)
		}
		if c.Type != "tokenAuthContext" || c.Org == nil || c.User == nil || c.OrgUserDevice == nil || c.AuthToken == nil {
			t.Fatalf("context = %+v", c)
		}
		if !c.OrgPermissions["org_delete"] { // Org Owner has all
			t.Errorf("expected owner perms, got %v", c.OrgPermissions)
		}
	})

	t.Run("expired token", func(t *testing.T) {
		p := base
		p.Signature = sign([]string{token, userID, orgID, deviceID})
		_, err := Authenticate(ctx, tx, p, "1.2.3.4", 100_000_000_000_000, "test")
		assertApiErr(t, err, 401, "token expired")
	})

	t.Run("bad signature", func(t *testing.T) {
		p := base
		p.Signature = sign([]string{"wrong"})
		_, err := Authenticate(ctx, tx, p, "1.2.3.4", 5000, "test")
		assertApiErr(t, err, 401, "invalid signature")
	})

	t.Run("ip not permitted", func(t *testing.T) {
		// add an IP allowlist to the org
		upStmts, _ := db.ObjectTransactionStatements(db.ObjectTransactionItems{
			Updates: []db.KeyUpdate{{Key: graphkey.Org(orgID), Obj: db.Put{
				Body: map[string]any{"id": orgID, "type": "org", "replicatedAt": 0, "localIpsAllowed": []string{"10.0.0.0/8"}},
			}}},
		}, 1)
		if err := db.ExecuteTransactionStatements(ctx, tx, upStmts); err != nil {
			t.Fatal(err)
		}
		defer func() { // restore org without allowlist for later subtests
			rs, _ := db.ObjectTransactionStatements(db.ObjectTransactionItems{
				Updates: []db.KeyUpdate{{Key: graphkey.Org(orgID), Obj: db.Put{
					Body: map[string]any{"id": orgID, "type": "org", "replicatedAt": 0}}}},
			}, 1)
			db.ExecuteTransactionStatements(ctx, tx, rs)
		}()
		p := base
		p.Signature = sign([]string{token, userID, orgID, deviceID})
		_, err := Authenticate(ctx, tx, p, "1.2.3.4", 5000, "test")
		assertApiErr(t, err, 401, "ip not permitted")
	})
}

func assertApiErr(t *testing.T, err error, code int, msg string) {
	t.Helper()
	ae, ok := err.(*ApiError)
	if !ok {
		t.Fatalf("expected *ApiError, got %v", err)
	}
	if ae.Code != code || ae.Message != msg {
		t.Fatalf("got %d %q, want %d %q", ae.Code, ae.Message, code, msg)
	}
}
