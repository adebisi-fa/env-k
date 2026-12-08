package blob_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/apps"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/blob"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/emailverify"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/register"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// TestFetchEnvsIntegration registers an org, creates an app, plants encrypted
// key/blob rows (including an orphan key, an unkeyed blob and changesets), and
// checks the FETCH_ENVS response: composite indexing, orphan + permission +
// createdAfter filtering, and changeset grouping. Rolled back.
func TestFetchEnvsIntegration(t *testing.T) {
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

	// --- register + create app ---
	email := "go-fetchenvs-" + uid.New() + "@example.com"
	evToken := "go-fetchenvs-ev"
	signing := base64.StdEncoding.EncodeToString(make([]byte, 32))
	exec(db.ObjectTransactionItems{Puts: []db.Put{{
		Pkey: emailverify.Pkey(email), Skey: evToken, CreatedAt: now, UpdatedAt: now,
		Body: map[string]any{"type": "emailVerification", "token": evToken,
			"email": email, "authType": "sign_up", "expiresAt": now + 60_000}}}}, now)

	regPayload, _ := json.Marshal(map[string]any{
		"hostType": "community", "provider": "email", "communityAuth": communityAuth,
		"emailVerificationToken": evToken,
		"user":                   map[string]any{"email": email, "firstName": "Go", "lastName": "Test"},
		"org":                    map[string]any{"name": "Envs Org"},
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

	// auth context rebuilt after each graph change (fresh graphUpdatedAt)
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
	appAction := &api.Action{Type: "envkey/api/CREATE_APP", Payload: []byte(`{"name":"Test App"}`)}
	appAction.Meta.GraphUpdatedAt = guat
	_, appItems, err := graphaction.Single(map[string]graphaction.Handler{"CREATE_APP": apps.CreateApp})(
		&api.Context{Ctx: ctx, Tx: tx, Now: now + 1, Env: env, Action: appAction, Auth: authCtx})
	if err != nil {
		t.Fatal(err)
	}
	exec(appItems, now+1)

	authCtx, g, guat := reauth()
	var appID string
	var envIDs []string
	for _, o := range g {
		switch o.Body["type"] {
		case "app":
			appID, _ = o.Body["id"].(string)
		case "environment":
			envIDs = append(envIDs, o.Body["id"].(string))
		}
	}
	if appID == "" || len(envIDs) < 2 {
		t.Fatalf("app/envs missing: app=%s envs=%v", appID, envIDs)
	}
	envID, envID2 := envIDs[0], envIDs[1]

	// --- plant encrypted rows ---
	keyPkey := blob.UserEncryptedKeyPkey(orgID, userID, deviceID)
	blobPkey := blob.EncryptedBlobPkey(orgID)
	scopeBody := func(extra map[string]any) map[string]any {
		b := map[string]any{"blobType": "env", "orgId": orgID, "envParentId": appID}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	data := func(nonce, ct string) json.RawMessage {
		d, _ := json.Marshal(map[string]any{"nonce": nonce, "ciphertext": ct})
		return d
	}
	t1, t2 := now+10, now+20
	plant := db.ObjectTransactionItems{}
	addKey := func(skey string, body map[string]any, at int64) {
		plant.Puts = append(plant.Puts, db.Put{Pkey: keyPkey, Skey: skey, CreatedAt: at, UpdatedAt: at, Body: body})
	}
	addBlob := func(pkey, skey string, body map[string]any, d json.RawMessage, at int64) {
		plant.Puts = append(plant.Puts, db.Put{Pkey: pkey, Skey: skey, CreatedAt: at, UpdatedAt: at, Body: body, Data: d})
	}
	// env key + blob for envID (the happy path)
	addKey("env|"+appID+"|"+envID+"|env", scopeBody(map[string]any{
		"type": "userEncryptedKey", "userId": userID, "deviceId": deviceID,
		"environmentId": envID, "envPart": "env", "encryptedKey": "ek1"}), now)
	addBlob(blobPkey, "env|"+appID+"|"+envID+"|env", scopeBody(map[string]any{
		"type": "encryptedBlob", "environmentId": envID, "envPart": "env"}), data("n1", "c1"), now)
	// orphan key (environment gone) — must be dropped
	addKey("env|"+appID+"|deadbeef|env", scopeBody(map[string]any{
		"type": "userEncryptedKey", "userId": userID, "deviceId": deviceID,
		"environmentId": "deadbeef", "envPart": "env", "encryptedKey": "orphan"}), now)
	// blob with no key but empty nonce — kept
	addBlob(blobPkey, "env|"+appID+"|"+envID2+"|env", scopeBody(map[string]any{
		"type": "encryptedBlob", "environmentId": envID2, "envPart": "env"}), data("", ""), now)
	// blob with no key and a nonce — dropped
	addBlob(blobPkey, "env|"+appID+"|"+envID+"|meta", scopeBody(map[string]any{
		"type": "encryptedBlob", "environmentId": envID, "envPart": "meta"}), data("n2", "c2"), now)
	// changeset key + two blobs (the older one predates createdAfter)
	plant.Puts = append(plant.Puts,
		db.Put{Pkey: keyPkey, Skey: "changeset|" + appID, CreatedAt: now, UpdatedAt: now,
			Body: map[string]any{"blobType": "changeset", "type": "userEncryptedKey", "orgId": orgID,
				"userId": userID, "deviceId": deviceID, "envParentId": appID,
				"environmentId": envID, "encryptedKey": "csk"}},
		db.Put{Pkey: blobPkey, Skey: "changeset|" + appID + "|cs1", CreatedAt: t1, UpdatedAt: t1,
			Body: map[string]any{"blobType": "changeset", "type": "encryptedBlob", "orgId": orgID,
				"envParentId": appID, "environmentId": envID}, Data: data("a", "a")},
		db.Put{Pkey: blobPkey, Skey: "changeset|" + appID + "|cs2", CreatedAt: t2, UpdatedAt: t2,
			Body: map[string]any{"blobType": "changeset", "type": "encryptedBlob", "orgId": orgID,
				"envParentId": appID, "environmentId": envID}, Data: data("b", "b")})
	exec(plant, now)

	// --- FETCH_ENVS ---
	payload, _ := json.Marshal(map[string]any{
		"byEnvParentId": map[string]any{appID: map[string]any{
			"envs": true, "changesets": true,
			"changesetOptions": map[string]any{"createdAfter": t1 + 1}}},
	})
	action := &api.Action{Type: "envkey/api/FETCH_ENVS", Payload: payload}
	action.Meta.GraphUpdatedAt = guat
	c := &api.Context{Ctx: ctx, Tx: tx, Now: now + 30, Env: env, Action: action, Auth: authCtx}
	resp, items, err := graphaction.Single(map[string]graphaction.Handler{"FETCH_ENVS": blob.FetchEnvs})(c)
	if err != nil {
		t.Fatalf("FETCH_ENVS: %v", err)
	}
	if len(items.Puts) > 0 || len(items.Updates) > 0 || len(items.SoftDeleteKeys) > 0 {
		t.Errorf("FETCH_ENVS must not write rows: %+v", items)
	}

	r := resp.(map[string]any)
	if r["type"] != "envsAndOrChangesets" {
		t.Fatalf("response type = %v", r["type"])
	}
	envs := r["envs"].(map[string]any)
	keys, blobs := envs["keys"].(map[string]map[string]any), envs["blobs"].(map[string]map[string]any)

	if len(keys) != 1 {
		t.Errorf("env keys = %v, want only the envID||env entry", keys)
	}
	entry, ok := keys[envID+"||env"]
	if !ok {
		t.Fatalf("composite %s||env missing from %v", envID, keys)
	}
	if entry["encryptedKey"] != "ek1" || entry["environmentId"] != envID || entry["createdAt"] == nil {
		t.Errorf("key entry shape = %v", entry)
	}
	if _, ok := keys["deadbeef||env"]; ok {
		t.Error("orphaned key not filtered")
	}
	if _, ok := blobs[envID+"||env"]; !ok {
		t.Errorf("env blob missing: %v", blobs)
	}
	if _, ok := blobs[envID2+"||env"]; !ok {
		t.Errorf("empty-nonce blob missing: %v", blobs)
	}
	if _, ok := blobs[envID+"||meta"]; ok {
		t.Error("unkeyed nonce blob not filtered")
	}
	if _, ok := blobs["deadbeef||env"]; ok {
		t.Error("orphan blob present")
	}

	cs := r["changesets"].(map[string]any)
	csKeys := cs["keys"].(map[string]map[string]any)
	if csKeys[envID] == nil || csKeys[envID]["encryptedKey"] != "csk" {
		t.Errorf("changeset keys = %v", csKeys)
	}
	csBlobs := cs["blobs"].(map[string][]map[string]any)
	group := csBlobs[envID]
	if len(group) != 1 || group[0]["skey"] != nil {
		t.Errorf("changeset blobs = %v, want one entry (createdAfter filter)", group)
	}
	if len(group) == 1 {
		d, _ := group[0]["data"].(map[string]any)
		if d["nonce"] != "b" {
			t.Errorf("changeset blob = %v, want the newer one", group[0])
		}
	}

	// keysOnly: blobs empty, keys kept
	payload, _ = json.Marshal(map[string]any{
		"byEnvParentId": map[string]any{appID: map[string]any{"envs": true}},
		"keysOnly":      true,
	})
	action = &api.Action{Type: "envkey/api/FETCH_ENVS", Payload: payload}
	action.Meta.GraphUpdatedAt = guat
	resp, _, err = graphaction.Single(map[string]graphaction.Handler{"FETCH_ENVS": blob.FetchEnvs})(
		&api.Context{Ctx: ctx, Tx: tx, Now: now + 40, Env: env, Action: action, Auth: authCtx})
	if err != nil {
		t.Fatalf("FETCH_ENVS keysOnly: %v", err)
	}
	envs = resp.(map[string]any)["envs"].(map[string]any)
	if len(envs["blobs"].(map[string]map[string]any)) != 0 {
		t.Error("keysOnly must not return blobs")
	}
	if len(envs["keys"].(map[string]map[string]any)) != 1 {
		t.Errorf("keysOnly keys = %v, want the unfiltered key set", envs["keys"])
	}

	// an env parent the caller cannot see is unauthorized
	payload, _ = json.Marshal(map[string]any{
		"byEnvParentId": map[string]any{"nope": map[string]any{"envs": true}},
	})
	action = &api.Action{Type: "envkey/api/FETCH_ENVS", Payload: payload}
	action.Meta.GraphUpdatedAt = guat
	if _, _, err := graphaction.Single(map[string]graphaction.Handler{"FETCH_ENVS": blob.FetchEnvs})(
		&api.Context{Ctx: ctx, Tx: tx, Now: now + 50, Env: env, Action: action, Auth: authCtx}); err == nil {
		t.Error("unknown env parent must be unauthorized")
	} else if e, _ := err.(*api.Error); e == nil || e.Status != 403 {
		t.Errorf("err = %v, want 403", err)
	}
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
