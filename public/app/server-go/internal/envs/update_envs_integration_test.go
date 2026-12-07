package envs_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/apps"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/blob"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/emailverify"
	"github.com/envkey/envkey/public/app/server-go/internal/envs"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/register"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// TestUpdateEnvsIntegration registers an org, creates an app, runs UPDATE_ENVS
// with blobs + per-device keys, and checks the stored rows match the TS skey /
// body shapes (verified against live TS-written rows) and that FETCH_ENVS reads
// back exactly what UPDATE_ENVS wrote. Rolled back.
func TestUpdateEnvsIntegration(t *testing.T) {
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

	exec := func(items db.ObjectTransactionItems, at int64) {
		stmts, err := db.ObjectTransactionStatements(items, at)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
			t.Fatal(err)
		}
	}

	email := "go-updateenvs-" + uid.New() + "@example.com"
	evToken := "go-updateenvs-ev"
	signing := base64.StdEncoding.EncodeToString(make([]byte, 32))
	exec(db.ObjectTransactionItems{Puts: []db.Put{{
		Pkey: emailverify.Pkey(email), Skey: evToken, CreatedAt: now, UpdatedAt: now,
		Body: map[string]any{"type": "emailVerification", "token": evToken,
			"email": email, "authType": "sign_up", "expiresAt": now + 60_000}}}}, now)

	regPayload, _ := json.Marshal(map[string]any{
		"hostType": "community", "provider": "email", "communityAuth": communityAuth,
		"emailVerificationToken": evToken,
		"user":                   map[string]any{"email": email, "firstName": "Go", "lastName": "Test"},
		"org":                    map[string]any{"name": "Update Org"},
		"device":                 map[string]any{"name": "d", "pubkey": map[string]any{"keys": map[string]any{"signingKey": signing}}},
	})
	regAction := &api.Action{Type: "envkey/api/REGISTER", Payload: regPayload}
	regAction.Meta.Client.ClientVersion = "2.5.0"
	regResp, regItems, err := register.Register(&api.Context{
		Ctx: ctx, Tx: tx, Now: now, Env: env, Action: regAction})
	if err != nil {
		t.Fatal(err)
	}
	exec(regItems, now)
	session := regResp.(map[string]any)
	orgID, userID, deviceID := session["orgId"].(string), session["userId"].(string), session["deviceId"].(string)
	token, _ := session["token"].(string)

	reauth := func() (*auth.Context, map[string]*db.Object, int64) {
		g, err := graph.GetOrgGraph(ctx, tx, orgID)
		if err != nil {
			t.Fatal(err)
		}
		tokenKey := auth.GetAuthTokenKey(orgID, userID, deviceID, token)
		authToken, err := db.GetDB(ctx, tx, tokenKey, nil, "")
		if err != nil || authToken == nil {
			t.Fatalf("authToken row: %v", err)
		}
		orgRoleID, _ := g[userID].Body["orgRoleId"].(string)
		return &auth.Context{Type: "tokenAuthContext", Org: g[orgID], User: g[userID],
			OrgRoleID: orgRoleID, OrgPermissions: graph.NewCtx(g).OrgPermissions(orgRoleID),
			OrgUserDevice: g[deviceID], AuthToken: authToken}, g, orgUpdatedAt(g[orgID])
	}

	authCtx, _, guat := reauth()
	appAction := &api.Action{Type: "envkey/api/CREATE_APP", Payload: []byte(`{"name":"UE Org App"}`)}
	appAction.Meta.GraphUpdatedAt = guat
	_, appItems, err := graphaction.Single(map[string]graphaction.Handler{"CREATE_APP": apps.CreateApp})(
		&api.Context{Ctx: ctx, Tx: tx, Now: now + 1, Env: env, Action: appAction, Auth: authCtx})
	if err != nil {
		t.Fatal(err)
	}
	exec(appItems, now+1)

	authCtx, g, guat := reauth()
	var appID string
	var envID string
	for _, o := range g {
		switch o.Body["type"] {
		case "app":
			appID, _ = o.Body["id"].(string)
		case "environment":
			if envID == "" {
				envID, _ = o.Body["id"].(string)
			}
		}
	}
	if appID == "" || envID == "" {
		t.Fatalf("app/env missing app=%s env=%s", appID, envID)
	}

	// --- UPDATE_ENVS: blobs for envID (+ a changeset with an explicit id) and
	// keys for the caller's own device + the caller's own locals (composite
	// environmentId app|userId, localOverrides type) ---
	csID := uid.New()
	enc := func(s string) json.RawMessage {
		d, _ := json.Marshal(map[string]any{"data": s, "nonce": "n-" + s})
		return d
	}
	csCreatedAt := now - 5000
	payload := map[string]any{
		"blobs": map[string]any{appID: map[string]any{
			"environments": map[string]any{
				envID: map[string]any{
					"env": enc("E"), "meta": enc("M"), "inherits": enc("I"),
					"changesetsById": map[string]any{csID: map[string]any{
						"data": enc("CS"), "createdById": deviceID, "createdAt": csCreatedAt}},
				},
			},
			"locals": map[string]any{userID: map[string]any{
				"env": enc("LE"), "meta": enc("LM"),
				"changesetsById": map[string]any{csID: map[string]any{
					"data": enc("LCS"), "createdById": deviceID}},
			}},
		}},
		"keys": map[string]any{"users": map[string]any{userID: map[string]any{deviceID: map[string]any{
			appID: map[string]any{
				"environments": map[string]any{
					envID: map[string]any{"env": enc("kE"), "meta": enc("kM"),
						"inherits": enc("kI"), "changesets": enc("kCS")},
				},
				"locals": map[string]any{
					userID: map[string]any{"env": enc("lkE"), "meta": enc("lkM"), "changesets": enc("lkCS")},
				},
			},
		}}}},
	}
	bs, _ := json.Marshal(payload)
	action := &api.Action{Type: "envkey/api/UPDATE_ENVS", Payload: bs}
	action.Meta.GraphUpdatedAt = guat
	updateNow := now + 10
	resp, items, err := graphaction.Single(map[string]graphaction.Handler{"UPDATE_ENVS": envs.UpdateEnvs})(
		&api.Context{Ctx: ctx, Tx: tx, Now: updateNow, Env: env, Action: action, Auth: authCtx})
	if err != nil {
		t.Fatalf("UPDATE_ENVS: %v", err)
	}
	if r := resp.(map[string]any); r["type"] != "graphDiffs" {
		t.Fatalf("response = %v", r["type"])
	}
	exec(items, updateNow)

	// --- graph side: env + envParent stamps ---
	_, g, _ = reauth()
	environment := g[envID]
	if objNum(environment, "envUpdatedAt") != updateNow || environment.Body["encryptedById"] != deviceID ||
		environment.Body["upgradedCrypto-2.1.0"] != true {
		t.Errorf("environment stamps = %v", environment.Body)
	}
	app := g[appID]
	if objNum(app, "envsUpdatedAt") != updateNow || objNum(app, "envsOrLocalsUpdatedAt") != updateNow {
		t.Errorf("app stamps = %v", app.Body)
	}

	// --- row side: skey/body shapes match the live TS rows ---
	keyPkey := blob.UserEncryptedKeyPkey(orgID, userID, deviceID)
	blobPkey := blob.EncryptedBlobPkey(orgID)
	type want struct {
		pkey, skey string
		body       map[string]any
		dataHas    string
	}
	wants := []want{
		{keyPkey, "env|" + appID + "|" + envID + "|env|env",
			map[string]any{"envType": "env", "envPart": "env", "blobType": "env", "encryptedById": deviceID}, `"kE"`},
		{keyPkey, "env|" + appID + "|" + envID + "|meta|env",
			map[string]any{"envPart": "meta"}, `"kM"`},
		{keyPkey, "env|" + appID + "|" + envID + "|inherits|env",
			map[string]any{"envPart": "inherits"}, `"kI"`},
		{keyPkey, "changeset|" + appID + "|" + envID,
			map[string]any{"blobType": "changeset"}, `"kCS"`},
		{keyPkey, "env|" + appID + "|" + appID + "|" + userID + "|env|localOverrides",
			map[string]any{"envType": "localOverrides", "envPart": "env"}, `"lkE"`},
		{keyPkey, "env|" + appID + "|" + appID + "|" + userID + "|meta|localOverrides",
			map[string]any{"envPart": "meta"}, `"lkM"`},
		{keyPkey, "changeset|" + appID + "|" + appID + "|" + userID,
			map[string]any{"blobType": "changeset"}, `"lkCS"`},
		{blobPkey, "env|" + appID + "|" + envID + "|env|env",
			map[string]any{"envType": "env", "envPart": "env", "blobType": "env"}, `"E"`},
		{blobPkey, "env|" + appID + "|" + envID + "|meta|env", map[string]any{}, `"M"`},
		{blobPkey, "env|" + appID + "|" + envID + "|inherits|env", map[string]any{}, `"I"`},
		{blobPkey, "changeset|" + appID + "|" + envID + "|" + csID,
			map[string]any{"changesetId": csID, "createdById": deviceID}, `"CS"`},
		{blobPkey, "env|" + appID + "|" + appID + "|" + userID + "|env|localOverrides",
			map[string]any{"envType": "localOverrides", "envPart": "env"}, `"LE"`},
		{blobPkey, "env|" + appID + "|" + appID + "|" + userID + "|meta|localOverrides",
			map[string]any{}, `"LM"`},
		{blobPkey, "changeset|" + appID + "|" + appID + "|" + userID + "|" + csID,
			map[string]any{"changesetId": csID}, `"LCS"`},
	}
	for _, w := range wants {
		row, err := db.GetDB(ctx, tx, db.DbKey{Pkey: w.pkey, Skey: w.skey}, nil, "")
		if err != nil || row == nil {
			t.Errorf("row %s missing: %v", w.skey, err)
			continue
		}
		for k, v := range w.body {
			if row.Body[k] != v {
				t.Errorf("row %s body[%s] = %v, want %v", w.skey, k, row.Body[k], v)
			}
		}
		if !strings.Contains(string(row.Data), w.dataHas) {
			t.Errorf("row %s data = %s, want it to contain %s", w.skey, row.Data, w.dataHas)
		}
	}
	// the locals rows carry the reversed-composite localOverrides index
	for _, skey := range []string{
		"env|" + appID + "|" + appID + "|" + userID + "|env|localOverrides",
		"changeset|" + appID + "|" + appID + "|" + userID,
	} {
		row, _ := db.GetDB(ctx, tx, db.DbKey{Pkey: keyPkey, Skey: skey}, nil, "")
		if row == nil {
			t.Errorf("row %s missing", skey)
		} else if row.SecondaryIndex == nil || *row.SecondaryIndex != "localOverrides|"+userID+"|"+appID {
			t.Errorf("row %s secondaryIndex = %v, want localOverrides|%s|%s",
				skey, deref(row.SecondaryIndex), userID, appID)
		}
	}
	// the changeset blob keeps its client createdAt
	csBlob, _ := db.GetDB(ctx, tx, db.DbKey{Pkey: blobPkey, Skey: "changeset|" + appID + "|" + envID + "|" + csID}, nil, "")
	if csBlob != nil && csBlob.CreatedAt != csCreatedAt {
		t.Errorf("changeset blob createdAt = %d, want %d", csBlob.CreatedAt, csCreatedAt)
	}

	// --- round trip: FETCH_ENVS returns exactly what UPDATE_ENVS stored ---
	authCtx, _, guat = reauth()
	fetchPayload, _ := json.Marshal(map[string]any{
		"byEnvParentId": map[string]any{appID: map[string]any{"envs": true, "changesets": true}}})
	fetchAction := &api.Action{Type: "envkey/api/FETCH_ENVS", Payload: fetchPayload}
	fetchAction.Meta.GraphUpdatedAt = guat
	fresp, _, err := graphaction.Single(map[string]graphaction.Handler{"FETCH_ENVS": blob.FetchEnvs})(
		&api.Context{Ctx: ctx, Tx: tx, Now: now + 20, Env: env, Action: fetchAction, Auth: authCtx})
	if err != nil {
		t.Fatalf("FETCH_ENVS: %v", err)
	}
	r := fresp.(map[string]any)
	envsR := r["envs"].(map[string]any)
	if len(envsR["keys"].(map[string]map[string]any)) != 5 || len(envsR["blobs"].(map[string]map[string]any)) != 5 {
		t.Errorf("envs round trip = keys %v blobs %v, want 5 each",
			envsR["keys"], envsR["blobs"])
	}
	csR := r["changesets"].(map[string]any)
	if k := csR["keys"].(map[string]map[string]any); k[envID] == nil || k[appID+"|"+userID] == nil {
		t.Errorf("changeset keys round trip = %v, want %s and %s|%s", k, envID, appID, userID)
	}
	if g2 := csR["blobs"].(map[string][]map[string]any); len(g2[envID]) != 1 || len(g2[appID+"|"+userID]) != 1 {
		t.Errorf("changeset blobs round trip = %v, want one each under %s and %s|%s", g2, envID, appID, userID)
	}

	// --- unauthorized: a blob for an env parent outside the graph ---
	bad, _ := json.Marshal(map[string]any{"blobs": map[string]any{"nope": map[string]any{
		"environments": map[string]any{envID: map[string]any{
			"env": enc("x"), "meta": enc("x"), "inherits": enc("x"), "changesets": enc("x")}}}}})
	badAction := &api.Action{Type: "envkey/api/UPDATE_ENVS", Payload: bad}
	badAction.Meta.GraphUpdatedAt = guat
	if _, _, err := graphaction.Single(map[string]graphaction.Handler{"UPDATE_ENVS": envs.UpdateEnvs})(
		&api.Context{Ctx: ctx, Tx: tx, Now: now + 30, Env: env, Action: badAction, Auth: authCtx}); err == nil {
		t.Error("unknown env parent must be unauthorized")
	} else if e, _ := err.(*api.Error); e == nil || e.Status != 403 {
		t.Errorf("err = %v, want 403", err)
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

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func orgUpdatedAt(org *db.Object) int64 {
	switch v := org.Body["graphUpdatedAt"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}
