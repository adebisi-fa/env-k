package sessions_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/emailverify"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/register"
	"github.com/envkey/envkey/public/app/server-go/internal/sessions"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// TestGetSessionIntegration registers an org, then runs GET_SESSION twice with
// the token: full session first, 304 once the client is current. Rolled back.
func TestGetSessionIntegration(t *testing.T) {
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

	email := "go-session-" + uid.New() + "@example.com"
	evToken := "go-session-ev-token"
	signing := base64.StdEncoding.EncodeToString(make([]byte, 32))
	evItems := db.ObjectTransactionItems{Puts: []db.Put{{
		Pkey: emailverify.Pkey(email), Skey: evToken, CreatedAt: now, UpdatedAt: now,
		Body: map[string]any{"type": "emailVerification", "token": evToken,
			"email": email, "authType": "sign_up", "expiresAt": now + 60_000}}}}

	regPayload, err := json.Marshal(map[string]any{
		"hostType": "community", "provider": "email", "communityAuth": communityAuth,
		"emailVerificationToken": evToken,
		"user":                   map[string]any{"email": email, "firstName": "Go", "lastName": "Test"},
		"org":                    map[string]any{"name": "Session Org"},
		"device":                 map[string]any{"name": "d", "pubkey": map[string]any{"keys": map[string]any{"signingKey": signing}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	evStmts, err := db.ObjectTransactionStatements(evItems, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, evStmts); err != nil {
		t.Fatal(err)
	}

	regAction := &api.Action{Type: "envkey/api/REGISTER", Payload: regPayload}
	regAction.Meta.Client.ClientVersion = "2.5.0"
	resp, regItems, err := register.Register(&api.Context{
		Ctx: ctx, Tx: tx, Now: now, Env: env, Action: regAction})
	if err != nil {
		t.Fatal(err)
	}
	{
		items := regItems
		stmts, err := db.ObjectTransactionStatements(items, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
			t.Fatal(err)
		}
	}

	session := resp.(map[string]any)
	orgID, userID := session["orgId"].(string), session["userId"].(string)
	g, err := graph.GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	orgRoleID, _ := g[userID].Body["orgRoleId"].(string)

	// the token the session issued, read back the way Authenticate reads it
	token, _ := session["token"].(string)
	tokenKey := auth.GetAuthTokenKey(orgID, userID, session["deviceId"].(string), token)
	authToken, err := db.GetDB(ctx, tx, tokenKey, nil, "")
	if err != nil || authToken == nil {
		t.Fatalf("authToken row missing after register: %v", err)
	}

	authCtx := &auth.Context{Type: "tokenAuthContext", Org: g[orgID], User: g[userID],
		OrgRoleID: orgRoleID, OrgPermissions: graph.NewCtx(g).OrgPermissions(orgRoleID),
		OrgUserDevice: g[session["deviceId"].(string)], AuthToken: authToken}

	call := func(graphUpdatedAt int64, version string) (*api.Context, any, error) {
		c := &api.Context{Ctx: ctx, Tx: tx, Now: now + 1000, Env: env, Auth: authCtx,
			Action: &api.Action{Type: "envkey/api/GET_SESSION"}}
		c.Action.Meta.Client.ClientName = "core"
		c.Action.Meta.Client.ClientVersion = version
		c.Action.Payload, _ = json.Marshal(map[string]any{"graphUpdatedAt": graphUpdatedAt})
		res, _, err := sessions.GetSession(c)
		return c, res, err
	}

	c, res, err := call(0, "2.5.0")
	if err != nil {
		t.Fatalf("GET_SESSION: %v", err)
	}
	sess := res.(map[string]any)
	if c.Status != 0 || sess["type"] != "tokenSession" || sess["token"] != token ||
		sess["email"] != email || sess["hostType"] != "self-hosted" ||
		sess["deploymentTag"] != "go-test" {
		t.Errorf("session response = %+v (status %d)", sess, c.Status)
	}
	if _, ok := sess["graph"].(map[string]map[string]any); !ok {
		t.Error("session graph missing")
	}
	if orgGraphUpdatedAt(sess) != orgGraphUpdatedAt(map[string]any{"graphUpdatedAt": g[orgID].Body["graphUpdatedAt"]}) {
		t.Errorf("graphUpdatedAt = %v, want %v", sess["graphUpdatedAt"], g[orgID].Body["graphUpdatedAt"])
	}

	orgUpdatedAt := orgGraphUpdatedAt(sess)
	c2, res2, err := call(orgUpdatedAt, "2.5.0")
	if err != nil {
		t.Fatalf("GET_SESSION current: %v", err)
	}
	if c2.Status != 304 || res2.(map[string]any)["type"] != "notModified" {
		t.Errorf("current client: status %d, res %+v, want 304 notModified", c2.Status, res2)
	}

	// an old client never gets a 304
	if c2, _, _ := call(orgUpdatedAt, "2.0.10"); c2.Status != 0 {
		t.Errorf("old client: status %d, want 200", c2.Status)
	}

	// CLEAR_TOKEN soft-deletes the caller's token row
	c3 := &api.Context{Ctx: ctx, Tx: tx, Now: now + 2000, Env: env, Auth: authCtx,
		Action: &api.Action{Type: "envkey/api/CLEAR_TOKEN"}}
	res, items, err := sessions.ClearToken(c3)
	if err != nil {
		t.Fatalf("CLEAR_TOKEN: %v", err)
	}
	if res.(map[string]any)["type"] != "success" || len(items.SoftDeleteKeys) != 1 {
		t.Errorf("clear response = %v, items %+v", res, items)
	}
	stmts, err := db.ObjectTransactionStatements(items, now+2000)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}
	// getDb returns soft-deleted rows (the TS getDb does too; Authenticate is
	// what refuses them), so the check is that deletedAt moved.
	row, err := db.GetDB(ctx, tx, tokenKey, nil, "")
	if err != nil || row == nil || row.DeletedAt == nil {
		t.Errorf("token row not soft-deleted after clear: %v", err)
	}
}

func orgGraphUpdatedAt(sess map[string]any) int64 {
	switch v := sess["graphUpdatedAt"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}
