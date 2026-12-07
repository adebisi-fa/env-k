package register

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/emailverify"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// TestRegisterHandlerIntegration runs the REGISTER handler against a live MySQL
// inside a transaction that is rolled back, so nothing is left behind.
func TestRegisterHandlerIntegration(t *testing.T) {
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
	env := &api.Env{
		NodeEnv: "development", CommunityAuthHash: crypto.Sha256(communityAuth),
		DeploymentTag: "go-test", EmailTokenExpirationMs: 86400000,
	}
	now := time.Now().UnixMilli()
	email := "go-register-" + uid.New() + "@example.com"
	token := "go-register-token"

	// a sign_up verification the registration can consume
	ev := db.Put{Pkey: emailverify.Pkey(email), Skey: token, CreatedAt: now, UpdatedAt: now,
		Body: map[string]any{"type": "emailVerification", "token": token, "email": email,
			"authType": "sign_up", "expiresAt": now + 60_000}}
	stmts, err := db.ObjectTransactionStatements(db.ObjectTransactionItems{Puts: []db.Put{ev}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	signing := base64.StdEncoding.EncodeToString(make([]byte, 32))
	payload, err := json.Marshal(map[string]any{
		"hostType": "community", "provider": "email", "communityAuth": communityAuth,
		"emailVerificationToken": token, "test": true,
		"user":   map[string]any{"email": email, "firstName": "Go", "lastName": "Test"},
		"org":    map[string]any{"name": "Go Test Org", "settings": map[string]any{"auth": map[string]any{"tokenExpirationMs": 2419200000}}},
		"device": map[string]any{"name": "go-test-device", "pubkey": map[string]any{"keys": map[string]any{"signingKey": signing}}},
	})
	if err != nil {
		t.Fatal(err)
	}

	action := &api.Action{Type: "envkey/api/REGISTER", Payload: payload}
	action.Meta.Client.ClientVersion = "2.5.0"
	c := &api.Context{Ctx: ctx, Tx: tx, Action: action, Now: now, Env: env}

	resp, items, err := Register(c)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	body := resp.(map[string]any)
	if body["type"] != "tokenSession" || body["hostType"] != "self-hosted" {
		t.Fatalf("response = %v", body["type"])
	}
	orgID, _ := body["orgId"].(string)
	if orgID == "" {
		t.Fatalf("no orgId in response")
	}
	if tok, _ := body["token"].(string); len(tok) != 22 {
		t.Errorf("token = %q, want 22 chars", tok)
	}
	if graph, ok := body["graph"].(map[string]map[string]any); !ok || len(graph) != 21 {
		t.Errorf("graph has %d objects, want 21", len(body["graph"].(map[string]map[string]any)))
	}

	stmts, err = db.ObjectTransactionStatements(items, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	// the org row and the creator's lookup row must read back
	org, err := db.GetDB(ctx, tx, graphkey.Org(orgID), nil, "")
	if err != nil || org == nil {
		t.Fatalf("org row missing: %v", err)
	}
	if org.Body["name"] != "Go Test Org" {
		t.Errorf("org name = %v", org.Body["name"])
	}
	lookups, err := db.Query(ctx, tx, db.QueryParams{Pkey: []string{"email|" + email}})
	if err != nil || len(lookups) == 0 {
		t.Fatalf("userIdByEmail row missing: %v", err)
	}
	if lookups[0].Body["userId"] != body["userId"] {
		t.Errorf("lookup userId = %v, want %v", lookups[0].Body["userId"], body["userId"])
	}
	// the verification is consumed
	used, err := db.GetDB(ctx, tx, db.DbKey{Pkey: emailverify.Pkey(email), Skey: token}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if used == nil || used.DeletedAt == nil || *used.DeletedAt == 0 {
		t.Error("email verification was not consumed")
	}

	// guards
	guard := func(name string, mutate func(map[string]any), wantStatus int) {
		p := map[string]any{
			"hostType": "community", "provider": "email", "communityAuth": communityAuth,
			"emailVerificationToken": token,
			"user":                   map[string]any{"email": email, "firstName": "G", "lastName": "T"},
			"org":                    map[string]any{"name": "x", "settings": map[string]any{}},
			"device":                 map[string]any{"name": "d", "pubkey": map[string]any{"keys": map[string]any{"signingKey": signing}}},
		}
		mutate(p)
		raw, _ := json.Marshal(p)
		a := &api.Action{Type: "envkey/api/REGISTER", Payload: raw}
		a.Meta.Client.ClientVersion = "2.5.0"
		_, _, err := Register(&api.Context{Ctx: ctx, Tx: tx, Action: a, Now: now, Env: env})
		var apiErr *api.Error
		if !errors.As(err, &apiErr) || apiErr.Status != wantStatus {
			t.Errorf("%s: err = %v, want %d", name, err, wantStatus)
		}
	}
	guard("bad community auth", func(p map[string]any) { p["communityAuth"] = "wrong" }, 401)
	guard("missing email token", func(p map[string]any) { delete(p, "emailVerificationToken") }, 400)
	guard("used email token", func(p map[string]any) { p["emailVerificationToken"] = "nope" }, 401)
}
