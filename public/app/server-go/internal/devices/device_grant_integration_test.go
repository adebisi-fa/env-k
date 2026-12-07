package devices_test

import (
	"context"
	ed25519 "crypto/ed25519"
	crand "crypto/rand"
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

var routes = map[string]graphaction.Handler{
	"CREATE_DEVICE_GRANT": devices.CreateDeviceGrant,
	"LOAD_DEVICE_GRANT":   devices.LoadDeviceGrant,
	"ACCEPT_DEVICE_GRANT": devices.AcceptDeviceGrant,
}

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
	// the grant's signing key is real: LOAD/ACCEPT authenticate with a signature
	// over [identityHash, emailToken] made by the grantee's client
	grantPub, grantPriv, err := ed25519GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	pubkey := fmt.Sprintf(`{"keys":{"encryptionKey":"enc","signingKey":%q}}`, grantPub)

	c := &api.Context{Ctx: ctx, Tx: tx, Now: now + 1000, Env: env, Host: host,
		Auth: &auth.Context{Type: "tokenAuthContext", Org: g[orgID], User: g[userID],
			OrgUserDevice: g[session["deviceId"].(string)], OrgRoleID: orgRoleID,
			OrgPermissions: graph.NewCtx(g).OrgPermissions(orgRoleID)},
		Action: &api.Action{Type: "envkey/api/BULK_GRAPH_ACTION"}}

	grant := func(grantee string) (any, db.ObjectTransactionItems, error) {
		// the engine compares against the locked org row, so each attempt sends
		// the graphUpdatedAt left by the previous one in this transaction
		current, err := graph.GetOrgGraph(ctx, tx, orgID)
		if err != nil {
			return nil, db.ObjectTransactionItems{}, err
		}
		graphUpdatedAt := int64(current[orgID].Body["graphUpdatedAt"].(float64))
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

	// --- LOAD then ACCEPT, authenticated by the email token ---
	emailToken := pointerPut.Skey
	sig := grantSign(grantPriv, identityHash, emailToken)
	orgUpdatedAt := int64(after[orgID].Body["graphUpdatedAt"].(float64))
	deviceID, _ := grantPut.Body["deviceId"].(string)

	grantAction := func(typ, paramsType, payload string, now int64) (any, db.ObjectTransactionItems, error) {
		params := auth.Params{Type: paramsType, IdentityHash: identityHash,
			EmailToken: emailToken, Signature: sig}
		authCtx, err := auth.Authenticate(ctx, tx, params, "", now, env.NodeEnv)
		if err != nil {
			return nil, db.ObjectTransactionItems{}, err
		}
		ac := &api.Context{Ctx: ctx, Tx: tx, Now: now, Env: env, Host: host, Auth: authCtx,
			Action: &api.Action{Type: "envkey/api/" + typ, Payload: json.RawMessage(payload)}}
		ac.Action.Meta.Auth = params
		ac.Action.Meta.GraphUpdatedAt = orgUpdatedAt
		return graphaction.Single(routes)(ac)
	}

	// a device name the grantee already used is refused
	if _, _, err := grantAction("ACCEPT_DEVICE_GRANT", "acceptDeviceGrantAuthParams",
		`{"device":{"name":"D","pubkey":{"keys":{"signingKey":"x"}}}}`, now+2000); err == nil {
		t.Error("duplicate device name should be refused")
	} else if e, ok := err.(*api.Error); !ok || e.Status != 403 {
		t.Errorf("duplicate device name error = %v, want 403", err)
	}

	resp, loadItems, err := grantAction("LOAD_DEVICE_GRANT", "loadDeviceGrantAuthParams", "{}", now+2000)
	if err != nil {
		t.Fatalf("LOAD_DEVICE_GRANT: %v", err)
	}
	if len(loadItems.Puts) != 0 {
		t.Errorf("load must not write rows, got %d puts", len(loadItems.Puts))
	}
	load := resp.(map[string]any)
	if load["type"] != "loadedDeviceGrant" || load["orgId"] != orgID {
		t.Errorf("load response = %v/%v", load["type"], load["orgId"])
	}
	if dg, _ := load["deviceGrant"].(map[string]any); dg["id"] != grantPut.Body["id"] || dg["encryptedPrivkey"] == nil {
		t.Errorf("loaded deviceGrant = %v", load["deviceGrant"])
	}
	if _, ok := load["graph"].(map[string]map[string]any); !ok {
		t.Error("load response graph missing")
	}

	acceptPayload := `{"device":{"name":"accepted device","pubkey":{"keys":{"encryptionKey":"e2","signingKey":"s2"}},` +
		`"signedTrustedRoot":{"data":"AAA="}}}`
	resp, acceptItems, err := grantAction("ACCEPT_DEVICE_GRANT", "acceptDeviceGrantAuthParams",
		acceptPayload, now+3000)
	if err != nil {
		t.Fatalf("ACCEPT_DEVICE_GRANT: %v", err)
	}
	sess := resp.(map[string]any)
	token, _ := sess["token"].(string)
	if sess["type"] != "tokenSession" || len(token) != 22 ||
		sess["deviceId"] != deviceID || sess["userId"] != userID || sess["email"] != email {
		t.Errorf("session response = %+v", sess)
	}

	stmts, err = db.ObjectTransactionStatements(acceptItems, now+3000)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	if row, err := db.GetDB(ctx, tx, auth.GetAuthTokenKey(orgID, userID, deviceID, token), nil, ""); err != nil || row == nil {
		t.Fatalf("authToken row not readable: %v", err)
	}
	final, err := graph.GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	if objNum(final[grantPut.Body["id"].(string)], "acceptedAt") == 0 {
		t.Error("grant not marked accepted")
	}
	dev := final[deviceID]
	if dev == nil || dev.Body["approvedByType"] != "deviceGrant" || objNum(dev, "approvedAt") == 0 {
		t.Errorf("device row wrong: %v", dev)
	}
	user := final[userID]
	ids, _ := user.Body["deviceIds"].([]any)
	if objNum(user, "inviteAcceptedAt") == 0 || len(ids) == 0 || ids[len(ids)-1] != deviceID {
		t.Errorf("user not updated: deviceIds=%v inviteAcceptedAt=%v", user.Body["deviceIds"], user.Body["inviteAcceptedAt"])
	}

	// the grant is single-use: accepting again fails at authentication
	if _, _, err := grantAction("ACCEPT_DEVICE_GRANT", "acceptDeviceGrantAuthParams",
		acceptPayload, now+4000); err == nil {
		t.Error("re-accepting a grant must fail")
	} else if e, ok := err.(*auth.ApiError); !ok || e.Code != 404 {
		t.Errorf("re-accept error = %v, want 404", err)
	}
}

func objNum(o *db.Object, k string) int64 {
	switch v := o.Body[k].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

func ed25519GenerateKey() (string, ed25519.PrivateKey, error) {
	pub, priv, err := ed25519.GenerateKey(crand.Reader)
	return base64.StdEncoding.EncodeToString(pub), priv, err
}

// grantSign mirrors the client: sign(JSON.stringify([identityHash, emailToken])).
func grantSign(priv ed25519.PrivateKey, identityHash, emailToken string) string {
	msg, _ := json.Marshal([]string{identityHash, emailToken})
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, msg))
}
