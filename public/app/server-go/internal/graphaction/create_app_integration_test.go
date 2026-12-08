package graphaction_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/apps"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/emailverify"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/jsonpatch"
	"github.com/envkey/envkey/public/app/server-go/internal/register"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

var graphActions = map[string]graphaction.Handler{"CREATE_APP": apps.CreateApp}

func bodyInt(o *db.Object, key string) int64 {
	switch v := o.Body[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

func graphUpdatedAt(o *db.Object) int64 { return bodyInt(o, "graphUpdatedAt") }

// TestCreateAppIntegration registers an org, then runs CREATE_APP through the
// graph-action engine against live MySQL in a transaction that is rolled back.
func TestCreateAppIntegration(t *testing.T) {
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

	// register a fresh org so the default environment and app roles are present
	email := "go-createapp-" + uid.New() + "@example.com"
	evToken := "go-createapp-ev-token"
	ev := db.Put{Pkey: emailverify.Pkey(email), Skey: evToken, CreatedAt: now, UpdatedAt: now,
		Body: map[string]any{"type": "emailVerification", "token": evToken, "email": email,
			"authType": "sign_up", "expiresAt": now + 60_000}}
	signing := base64.StdEncoding.EncodeToString(make([]byte, 32))
	regPayload, err := json.Marshal(map[string]any{
		"hostType": "community", "provider": "email", "communityAuth": communityAuth,
		"emailVerificationToken": evToken,
		"user":                   map[string]any{"email": email, "firstName": "Go", "lastName": "Test"},
		"org":                    map[string]any{"name": "Graph Action Org", "settings": map[string]any{}},
		"device":                 map[string]any{"name": "d", "pubkey": map[string]any{"keys": map[string]any{"signingKey": signing}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	regAction := &api.Action{Type: "envkey/api/REGISTER", Payload: regPayload}
	regAction.Meta.Client.ClientVersion = "2.5.0"
	regCtx := &api.Context{Ctx: ctx, Tx: tx, Now: now, Env: env, Action: regAction}

	evStmts, err := db.ObjectTransactionStatements(db.ObjectTransactionItems{Puts: []db.Put{ev}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, evStmts); err != nil {
		t.Fatal(err)
	}

	resp, items, err := register.Register(regCtx)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	session := resp.(map[string]any)
	stmts, err := db.ObjectTransactionStatements(items, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	orgID, userID, deviceID := session["orgId"].(string), session["userId"].(string), session["deviceId"].(string)
	orgGraph, err := graph.GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	org, user, device := orgGraph[orgID], orgGraph[userID], orgGraph[deviceID]
	if org == nil || user == nil || device == nil {
		t.Fatal("registered rows did not read back")
	}
	orgRoleID, _ := user.Body["orgRoleId"].(string)

	// a later timestamp than the registration, as a real later request would have
	actionNow := now + 1000
	c := &api.Context{Ctx: ctx, Tx: tx, Now: actionNow, Env: env, Action: &api.Action{
		Type: "envkey/api/BULK_GRAPH_ACTION"},
		Auth: &auth.Context{Type: "tokenAuthContext", Org: org, User: user,
			OrgUserDevice: device, OrgRoleID: orgRoleID,
			OrgPermissions: graph.NewCtx(orgGraph).OrgPermissions(orgRoleID)}}

	bulk := func(name string, graphUpdatedAt int64) (any, db.ObjectTransactionItems, error) {
		c.Action.Payload = json.RawMessage(fmt.Sprintf(
			`[{"type":"envkey/api/CREATE_APP","payload":{"name":%q},"meta":{"graphUpdatedAt":%d}}]`,
			name, graphUpdatedAt))
		return graphaction.Bulk(graphActions)(c)
	}

	body, items, err := bulk("My App", graphUpdatedAt(org))
	if err != nil {
		t.Fatalf("CREATE_APP: %v", err)
	}
	result := body.(map[string]any)
	if result["type"] != "graphDiffs" {
		t.Fatalf("response = %v", result["type"])
	}
	if result["graphUpdatedAt"].(int64) != actionNow {
		t.Errorf("graphUpdatedAt = %v, want %d", result["graphUpdatedAt"], actionNow)
	}
	if ops, ok := result["diffs"].([]jsonpatch.Op); !ok || len(ops) == 0 {
		t.Errorf("no diffs in %v", result["diffs"])
	} else {
		// the client applies diffs with immer, which cannot replace the draft
		// root — a root replace means the patch degenerated (typed-map diff bug)
		addedApp := false
		for _, op := range ops {
			if op.Path == "" {
				t.Errorf("root replace op in diffs: %v", ops)
				break
			}
			if v, ok := op.Value.(map[string]any); ok && v["type"] == "app" {
				addedApp = true
			}
		}
		if !addedApp {
			t.Error("diffs do not add the new app object")
		}
	}

	kinds := map[string]int{}
	for _, p := range items.Puts {
		typ, _ := p.Body["type"].(string)
		kinds[typ]++
	}
	for kind, want := range map[string]int{"app": 1, "environment": 3, "includedAppRole": 5} {
		if kinds[kind] != want {
			t.Errorf("%s puts = %d, want %d", kind, kinds[kind], want)
		}
	}
	if len(items.Updates) != 1 {
		t.Errorf("org update items = %d, want 1", len(items.Updates))
	}

	stmts, err = db.ObjectTransactionStatements(items, actionNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	after, err := graph.GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(orgGraph)+len(items.Puts) {
		t.Errorf("graph has %d objects, want %d", len(after), len(orgGraph)+len(items.Puts))
	}
	if graphUpdatedAt(after[orgID]) != actionNow {
		t.Errorf("stored org graphUpdatedAt = %v, want %d", graphUpdatedAt(after[orgID]), now)
	}
	if graph.NumActiveDeviceLike(after, actionNow) != int(bodyInt(after[orgID], "deviceLikeCount")) {
		t.Error("stored deviceLikeCount does not match the recomputed count")
	}

	// a stale graphUpdatedAt must be rejected before anything is written
	if _, _, err := bulk("Stale", 1); err == nil {
		t.Error("stale graphUpdatedAt should be rejected")
	}
}
