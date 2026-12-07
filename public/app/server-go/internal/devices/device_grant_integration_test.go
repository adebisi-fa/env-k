package devices_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/devices"
	"github.com/envkey/envkey/public/app/server-go/internal/emailverify"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/register"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

var routes = map[string]graphaction.Handler{"CREATE_DEVICE_GRANT": devices.CreateDeviceGrant}

// TestCreateDeviceGrantIntegration registers an org and issues a device grant for
// its creator against live MySQL, in a transaction that is rolled back.
func TestCreateDeviceGrantIntegration(t *testing.T) {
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

	const communityAuth = "go-integration-community-auth"
	env := &api.Env{NodeEnv: "development", CommunityAuthHash: crypto.Sha256(communityAuth),
		DeploymentTag: "go-test", EmailTokenExpirationMs: 86400000}
	now := time.Now().UnixMilli()

	email := "go-devgrant-" + uid.New() + "@example.com"
	evToken := "go-devgrant-ev-token"
	signing := base64.StdEncoding.EncodeToString(make([]byte, 32))
	evItems := db.ObjectTransactionItems{Puts: []db.Put{{
		Pkey: emailverify.Pkey(email), Skey: evToken, CreatedAt: now, UpdatedAt: now,
		Body: map[string]any{"type": "emailVerification", "token": evToken,
			"email": email, "authType": "sign_up", "expiresAt": now + 60_000}}}}

	stmts, err := db.ObjectTransactionStatements(evItems, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	regPayload, err := json.Marshal(map[string]any{
		"hostType": "community", "provider": "email", "communityAuth": communityAuth,
		"emailVerificationToken": evToken,
		"user":                   map[string]any{"email": email, "firstName": "Go", "lastName": "Test"},
		"org":                    map[string]any{"name": "Grant Org", "settings": map[string]any{"auth": map[string]any{"deviceGrantExpirationMs": 86400000}}},
		"device":                 map[string]any{"name": "d", "pubkey": map[string]any{"keys": map[string]any{"signingKey": signing}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	regAction := &api.Action{Type: "envkey/api/REGISTER", Payload: regPayload}
	regAction.Meta.Client.ClientVersion = "2.5.0"
	resp, regItems, err := register.Register(&api.Context{
		Ctx: ctx, Tx: tx, Now: now, Env: env, Action: regAction})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	stmts, err = db.ObjectTransactionStatements(regItems, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	session := resp.(map[string]any)
	orgID, userID := session["orgId"].(string), session["userId"].(string)
	g, err := graph.GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	orgRoleID, _ := g[userID].Body["orgRoleId"].(string)

	const host = "app.envkey.com"
	const identityHash = "identity-hash-1"
	pubkey := `{"keys":{"encryptionKey":"enc","signingKey":"sig"}}`

	c := &api.Context{Ctx: ctx, Tx: tx, Now: now + 1000, Env: env, Host: host,
		Auth: &auth.Context{Type: "tokenAuthContext", Org: g[orgID], User: g[userID],
			OrgUserDevice: g[session["deviceId"].(string)], OrgRoleID: orgRoleID,
			OrgPermissions: graph.NewCtx(g).OrgPermissions(orgRoleID)},
		Action: &api.Action{Type: "envkey/api/BULK_GRAPH_ACTION"}}

	graphUpdatedAt := int64(c.Auth.Org.Body["graphUpdatedAt"].(float64))
	grant := func(grantee string) (any, db.ObjectTransactionItems, error) {
		c.Action.Payload = json.RawMessage(fmt.Sprintf(
			`[{"type":"envkey/api/CREATE_DEVICE_GRANT","payload":{"granteeId":%q,`+
				`"identityHash":%q,"pubkey":%s,`+
				`"encryptedPrivkey":{"ciphertext":"ct"},"signedTrustedRoot":{"data":"AAA="}},`+
				`"meta":{"graphUpdatedAt":%d}}]`, grantee, identityHash, pubkey, graphUpdatedAt))
		return graphaction.Bulk(routes)(c)
	}

	_, items, err := grant(userID)
	if err != nil {
		t.Fatalf("CREATE_DEVICE_GRANT: %v", err)
	}
	if len(items.Puts) != 2 {
		t.Fatalf("puts = %d, want 2 (grant + pointer)", len(items.Puts))
	}

	var grantPut, pointerPut db.Put
	for _, p := range items.Puts {
		if typ, _ := p.Body["type"].(string); typ == "deviceGrantPointer" {
			pointerPut = p
		} else {
			grantPut = p
		}
	}
	if grantPut.Body["grantedByUserId"] != userID {
		t.Errorf("grantedByUserId = %v, want %v", grantPut.Body["grantedByUserId"], userID)
	}
	if grantPut.Body["email"] != nil {
		t.Error("grant must not copy unrelated user fields")
	}
	if got, want := grantPut.Body["expiresAt"], int64(now+1000)+86400000; got != want {
		t.Errorf("expiresAt = %v, want %v", got, want)
	}
	if got, want := grantPut.Body["pubkeyId"], crypto.GetPubkeyHashRaw(json.RawMessage(pubkey)); got != want {
		t.Errorf("pubkeyId = %v, want %v", got, want)
	}
	if grantPut.Body["uid"] != email {
		t.Errorf("uid = %v, want the grantee's uid %v", grantPut.Body["uid"], email)
	}

	if pointerPut.Pkey != "deviceGrant|"+identityHash {
		t.Errorf("pointer pkey = %v", pointerPut.Pkey)
	}
	parts := strings.Split(pointerPut.Skey, "_")
	if len(parts) != 3 || parts[0] != "dg" || len(parts[1]) != 22 {
		t.Errorf("pointer skey = %v, want dg_<22 chars>_<base58 host>", pointerPut.Skey)
	}
	if parts[2] != crypto.Base58Encode([]byte(host)) {
		t.Errorf("pointer skey host part = %v, want %v", parts[2], crypto.Base58Encode([]byte(host)))
	}

	stmts, err = db.ObjectTransactionStatements(items, now+1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}
	pointers, err := db.Query(ctx, tx, db.QueryParams{Pkey: []string{"deviceGrant|" + identityHash}})
	if err != nil || len(pointers) != 1 {
		t.Fatalf("pointer row did not read back: %v (%d)", err, len(pointers))
	}
	after, err := graph.GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(g)+1 {
		t.Errorf("graph has %d objects, want %d", len(after), len(g)+1)
	}

	// a grantee who is not in the org is refused
	if _, _, err := grant(uid.New()); err == nil {
		t.Error("unknown grantee should be refused")
	} else if e, ok := err.(*api.Error); !ok || e.Status != 403 {
		t.Errorf("unknown grantee error = %v, want 403", err)
	}
}
