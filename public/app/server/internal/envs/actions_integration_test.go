package envs

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/blob"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graph"
	"github.com/envkey/envkey/public/app/server/internal/graphkey"
	"github.com/envkey/envkey/public/app/server/internal/uid"
)

func seedRow(t *testing.T, ctx context.Context, tx *sql.Tx, key db.DbKey, body map[string]any, now int64) db.Put {
	t.Helper()
	var secondary *string
	if key.SecondaryIndex != "" {
		s := key.SecondaryIndex
		secondary = &s
	}
	p := db.Put{Pkey: key.Pkey, Skey: key.Skey, Body: body, CreatedAt: now, UpdatedAt: now,
		SecondaryIndex: secondary}
	stmts, err := db.ObjectTransactionStatements(db.ObjectTransactionItems{Puts: []db.Put{p}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}
	return p
}

func execEnvItems(t *testing.T, ctx context.Context, tx *sql.Tx, items db.ObjectTransactionItems, now int64) {
	t.Helper()
	stmts, err := db.ObjectTransactionStatements(items, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}
}

func TestEnvDeletionAndRevokeKeyIntegration(t *testing.T) {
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
	now := time.Now().UnixMilli()

	orgID := "org-" + uid.New()
	ownerID := "owner-" + uid.New()
	deviceID := "dev-" + uid.New()
	envID := "env-" + uid.New()
	subID := "sub-" + uid.New()
	appID := "app-" + uid.New()
	serverID := "srv-" + uid.New()
	localID := "lk-" + uid.New()
	geServerID := "ge-" + uid.New()
	geLocalID := "ge2-" + uid.New()
	partServer := "p" + strings.ReplaceAll(uid.New(), "-", "")
	partLocal := "q" + strings.ReplaceAll(uid.New(), "-", "")

	rows := []db.Put{
		{Pkey: graphkey.Org(orgID).Pkey, Skey: graphkey.Org(orgID).Skey, Body: map[string]any{
			"type": "org", "id": orgID, "name": "Org", "serverEnvkeyCount": float64(2),
		}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.OrgRole(orgID, "ownerRole").Pkey, Skey: graphkey.OrgRole(orgID, "ownerRole").Skey,
			Body: map[string]any{"type": "orgRole", "id": "ownerRole", "isDefault": true,
				"defaultName": "Org Owner", "autoAppRoleId": "fullAppRole"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.AppRole(orgID, "fullAppRole").Pkey, Skey: graphkey.AppRole(orgID, "fullAppRole").Skey,
			Body: map[string]any{"type": "appRole", "id": "fullAppRole", "isDefault": true,
				"defaultName": "Admin", "hasFullEnvironmentPermissions": true}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.EnvironmentRole(orgID, "devEnvRole").Pkey, Skey: graphkey.EnvironmentRole(orgID, "devEnvRole").Skey,
			Body: map[string]any{"type": "environmentRole", "id": "devEnvRole", "isDefault": true,
				"defaultName": "Development"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.OrgUser(orgID, ownerID).Pkey, Skey: graphkey.OrgUser(orgID, ownerID).Skey,
			Body: map[string]any{"type": "orgUser", "id": ownerID, "orgRoleId": "ownerRole",
				"isCreator": true, "inviteAcceptedAt": 1}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.OrgUserDevice(orgID, ownerID, deviceID).Pkey, Skey: graphkey.OrgUserDevice(orgID, ownerID, deviceID).Skey,
			Body: map[string]any{"type": "orgUserDevice", "id": deviceID, "userId": ownerID,
				"name": "dev", "approvedAt": 1}, CreatedAt: now, UpdatedAt: now, SecondaryIndex: &deviceID},
		{Pkey: graphkey.App(orgID, appID).Pkey, Skey: graphkey.App(orgID, appID).Skey,
			Body: map[string]any{"type": "app", "id": appID, "name": "app"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.Environment(orgID, appID, envID).Pkey, Skey: graphkey.Environment(orgID, appID, envID).Skey,
			Body: map[string]any{"type": "environment", "id": envID, "envParentId": appID,
				"environmentRoleId": "devEnvRole", "upgradedCrypto-2.1.0": true}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.Environment(orgID, appID, subID).Pkey, Skey: graphkey.Environment(orgID, appID, subID).Skey,
			Body: map[string]any{"type": "environment", "id": subID, "envParentId": appID,
				"parentEnvironmentId": envID, "isSub": true, "environmentRoleId": "devEnvRole",
				"upgradedCrypto-2.1.0": true}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.Server(orgID, appID, serverID).Pkey, Skey: graphkey.Server(orgID, appID, serverID).Skey,
			Body: map[string]any{"type": "server", "id": serverID, "appId": appID,
				"environmentId": envID, "name": "srv"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.LocalKey(orgID, appID, localID).Pkey, Skey: graphkey.LocalKey(orgID, appID, localID).Skey,
			Body: map[string]any{"type": "localKey", "id": localID, "appId": appID,
				"environmentId": envID, "userId": ownerID, "deviceId": deviceID}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.GeneratedEnvkey(orgID, appID, partServer).Pkey, Skey: graphkey.GeneratedEnvkey(orgID, appID, partServer).Skey,
			Body: map[string]any{"type": "generatedEnvkey", "id": geServerID, "envkeyIdPart": partServer,
				"keyableParentId": serverID, "keyableParentType": "server", "appId": appID,
				"environmentId": envID}, CreatedAt: now, UpdatedAt: now,
			SecondaryIndex: strPtr(partServer)},
		{Pkey: graphkey.GeneratedEnvkey(orgID, appID, partLocal).Pkey, Skey: graphkey.GeneratedEnvkey(orgID, appID, partLocal).Skey,
			Body: map[string]any{"type": "generatedEnvkey", "id": geLocalID, "envkeyIdPart": partLocal,
				"keyableParentId": localID, "keyableParentType": "localKey", "appId": appID,
				"environmentId": envID}, CreatedAt: now, UpdatedAt: now,
			SecondaryIndex: strPtr(partLocal)},
		// env rows and keys to be hard-deleted on DELETE_ENVIRONMENT
		{Pkey: "encryptedBlobs|" + orgID, Skey: "env|" + appID + "|" + envID + "|env|env",
			Body: map[string]any{"type": "encryptedBlob"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: "encryptedBlobs|" + orgID, Skey: "changeset|" + appID + "|" + envID,
			Body: map[string]any{"type": "encryptedBlob"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: "encryptedKeys|" + orgID + "|" + ownerID + "|" + deviceID, Skey: "env|" + appID + "|" + envID + "|env|env",
			Body: map[string]any{"type": "userEncryptedKey"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: "encryptedKeys|" + orgID + "|" + ownerID + "|" + deviceID, Skey: "changeset|" + appID + "|" + envID,
			Body: map[string]any{"type": "userEncryptedKey"}, CreatedAt: now, UpdatedAt: now},
		// envkey key rows to be hard-deleted on REVOKE_KEY
		{Pkey: "envkey|" + partServer, Skey: "env|" + appID + "|" + envID + "|env|env",
			Body: map[string]any{"type": "generatedEnvkeyEncryptedKey"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: "envkey|" + partLocal, Skey: "env|" + appID + "|" + envID + "|env|env",
			Body: map[string]any{"type": "generatedEnvkeyEncryptedKey"}, CreatedAt: now, UpdatedAt: now},
	}
	execEnvItems(t, ctx, tx, db.ObjectTransactionItems{Puts: rows}, now)

	g, err := graph.GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	prev := map[string]*db.Object{}
	for id, o := range g {
		prev[id] = o
	}
	c := &api.Context{Ctx: ctx, Tx: tx, Now: now, Prev: prev, Auth: &auth.Context{
		Type: "tokenAuthContext", Org: g[orgID], User: g[ownerID], OrgUserDevice: g[deviceID],
		OrgRoleID: "ownerRole", OrgPermissions: graph.NewCtx(g).OrgPermissions("ownerRole"),
	}, Action: &api.Action{Type: "envkey/api/DELETE_ENVIRONMENT"}}

	delPayload := json.RawMessage(`{"id":"` + envID + `"}`)
	if err := DeleteEnvironment.Authorize(c, delPayload, g); err != nil {
		t.Fatalf("authorize delete env: %v", err)
	}
	res, err := DeleteEnvironment.Update(c, delPayload, g, now)
	if err != nil {
		t.Fatalf("delete env: %v", err)
	}
	items := graph.GetGraphTransactionItems(prev, g, now)
	items = db.Merge(items, res.Items)
	execEnvItems(t, ctx, tx, items, now)

	// Environment graph rows are soft-deleted; env/changeset blobs/keys removed.
	for _, key := range []db.DbKey{
		graphkey.Environment(orgID, appID, envID), graphkey.Environment(orgID, appID, subID),
		graphkey.Server(orgID, appID, serverID), graphkey.LocalKey(orgID, appID, localID),
		graphkey.GeneratedEnvkey(orgID, appID, partServer), graphkey.GeneratedEnvkey(orgID, appID, partLocal),
	} {
		row, err := db.GetDB(ctx, tx, key, nil, "")
		if err != nil || row == nil || row.DeletedAt == nil {
			t.Fatalf("graph row %s not soft-deleted: %v %+v", key.Skey, err, row)
		}
	}
	for _, key := range []db.DbKey{
		{Pkey: "encryptedBlobs|" + orgID, Skey: "env|" + appID + "|" + envID + "|env|env"},
		{Pkey: "encryptedBlobs|" + orgID, Skey: "changeset|" + appID + "|" + envID},
		{Pkey: "encryptedKeys|" + orgID + "|" + ownerID + "|" + deviceID, Skey: "env|" + appID + "|" + envID + "|env|env"},
		{Pkey: "encryptedKeys|" + orgID + "|" + ownerID + "|" + deviceID, Skey: "changeset|" + appID + "|" + envID},
	} {
		row, err := db.GetDB(ctx, tx, key, nil, "")
		if err != nil || row != nil {
			t.Fatalf("env row %s not hard-deleted: %v %+v", key.Pkey+"|"+key.Skey, err, row)
		}
	}

	// Revoke the server key: graph object soft-deleted and envkey|part rows gone.
	g, err = graph.GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	// DELETE_ENVIRONMENT already removed the server row, so seed a fresh server
	// + generated envkey for REVOKE_KEY on an active object.
	server2ID := "srv2-" + uid.New()
	ge2ID := "ge3-" + uid.New()
	part2 := "r" + strings.ReplaceAll(uid.New(), "-", "")
	now2 := now + 1
	execEnvItems(t, ctx, tx, db.ObjectTransactionItems{Puts: []db.Put{
		{Pkey: graphkey.Server(orgID, appID, server2ID).Pkey, Skey: graphkey.Server(orgID, appID, server2ID).Skey,
			Body: map[string]any{"type": "server", "id": server2ID, "appId": appID,
				"environmentId": envID, "name": "srv2"}, CreatedAt: now2, UpdatedAt: now2},
		{Pkey: graphkey.GeneratedEnvkey(orgID, appID, part2).Pkey, Skey: graphkey.GeneratedEnvkey(orgID, appID, part2).Skey,
			Body: map[string]any{"type": "generatedEnvkey", "id": ge2ID, "envkeyIdPart": part2,
				"keyableParentId": server2ID, "keyableParentType": "server", "appId": appID,
				"environmentId": envID}, CreatedAt: now2, UpdatedAt: now2, SecondaryIndex: &part2},
		{Pkey: "envkey|" + part2, Skey: "some-key", Body: map[string]any{"type": "generatedEnvkeyEncryptedKey"},
			CreatedAt: now2, UpdatedAt: now2},
	}}, now2)
	// Re-read the active env graph and seed active server/envkey directly into g
	// (the env rows were soft-deleted above; restore the env for this action).
	g, _ = graph.GetOrgGraph(ctx, tx, orgID)
	// Use a standalone in-memory active graph for REVOKE_KEY DB cleanup check.
	g[server2ID] = &db.Object{Pkey: graphkey.Server(orgID, appID, server2ID).Pkey, Skey: graphkey.Server(orgID, appID, server2ID).Skey,
		Body: map[string]any{"type": "server", "id": server2ID, "appId": appID,
			"environmentId": envID, "name": "srv2"}}
	g[ge2ID] = &db.Object{Pkey: graphkey.GeneratedEnvkey(orgID, appID, part2).Pkey, Skey: graphkey.GeneratedEnvkey(orgID, appID, part2).Skey,
		Body: map[string]any{"type": "generatedEnvkey", "id": ge2ID, "envkeyIdPart": part2,
			"keyableParentId": server2ID, "keyableParentType": "server", "appId": appID,
			"environmentId": envID}, SecondaryIndex: &part2}
	g[envID] = &db.Object{Pkey: graphkey.Environment(orgID, appID, envID).Pkey, Skey: graphkey.Environment(orgID, appID, envID).Skey,
		Body: map[string]any{"type": "environment", "id": envID, "envParentId": appID,
			"environmentRoleId": "devEnvRole", "upgradedCrypto-2.1.0": true}}
	g[appID].Body = map[string]any{"type": "app", "id": appID, "name": "app"}
	g[ownerID].Body = map[string]any{"type": "orgUser", "id": ownerID, "orgRoleId": "ownerRole",
		"isCreator": true, "inviteAcceptedAt": 1}
	g["ownerRole"].Body = map[string]any{"type": "orgRole", "id": "ownerRole",
		"isDefault": true, "defaultName": "Org Owner", "autoAppRoleId": "fullAppRole"}
	g["fullAppRole"].Body = map[string]any{"type": "appRole", "id": "fullAppRole",
		"isDefault": true, "defaultName": "Admin", "hasFullEnvironmentPermissions": true}
	prev2 := map[string]*db.Object{}
	for id, o := range g {
		prev2[id] = o
	}
	c2 := &api.Context{Ctx: ctx, Tx: tx, Now: now2, Prev: prev2, Auth: &auth.Context{
		Type: "tokenAuthContext", Org: g[orgID], User: g[ownerID], OrgUserDevice: g[deviceID],
		OrgRoleID: "ownerRole", OrgPermissions: graph.NewCtx(g).OrgPermissions("ownerRole"),
	}, Action: &api.Action{Type: "envkey/api/REVOKE_KEY"}}
	payload2 := json.RawMessage(`{"id":"` + ge2ID + `"}`)
	if err := RevokeKey.Authorize(c2, payload2, g); err != nil {
		t.Fatalf("authorize revoke key: %v", err)
	}
	res2, err := RevokeKey.Update(c2, payload2, g, now2)
	if err != nil {
		t.Fatalf("revoke key: %v", err)
	}
	items2 := graph.GetGraphTransactionItems(prev2, g, now2)
	items2 = db.Merge(items2, res2.Items)
	execEnvItems(t, ctx, tx, items2, now2)
	row, err := db.GetDB(ctx, tx, db.DbKey{Pkey: "envkey|" + part2, Skey: "some-key"}, nil, "")
	if err != nil || row != nil {
		t.Fatalf("revoked envkey rows not deleted: %v %+v", err, row)
	}
	geRow, err := db.GetDB(ctx, tx, graphkey.GeneratedEnvkey(orgID, appID, part2), nil, "")
	if err != nil || geRow == nil || geRow.DeletedAt == nil {
		t.Fatalf("revoked generated envkey not soft-deleted: %v %+v", err, geRow)
	}
}

func TestReencryptEnvsIntegration(t *testing.T) {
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
	now := time.Now().UnixMilli()
	orgID := "org-" + uid.New()
	ownerID := "owner-" + uid.New()
	deviceID := "dev-" + uid.New()
	appID := "app-" + uid.New()
	envID := "env-" + uid.New()
	execEnvItems(t, ctx, tx, db.ObjectTransactionItems{Puts: []db.Put{
		{Pkey: graphkey.Org(orgID).Pkey, Skey: graphkey.Org(orgID).Skey, Body: map[string]any{"type": "org", "id": orgID, "name": "Org"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.OrgRole(orgID, "ownerRole").Pkey, Skey: graphkey.OrgRole(orgID, "ownerRole").Skey,
			Body: map[string]any{"type": "orgRole", "id": "ownerRole", "isDefault": true,
				"defaultName": "Org Owner", "autoAppRoleId": "fullAppRole"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.AppRole(orgID, "fullAppRole").Pkey, Skey: graphkey.AppRole(orgID, "fullAppRole").Skey,
			Body: map[string]any{"type": "appRole", "id": "fullAppRole", "isDefault": true,
				"defaultName": "Admin", "hasFullEnvironmentPermissions": true}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.EnvironmentRole(orgID, "devEnvRole").Pkey, Skey: graphkey.EnvironmentRole(orgID, "devEnvRole").Skey,
			Body: map[string]any{"type": "environmentRole", "id": "devEnvRole", "isDefault": true,
				"defaultName": "Development"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.OrgUser(orgID, ownerID).Pkey, Skey: graphkey.OrgUser(orgID, ownerID).Skey,
			Body: map[string]any{"type": "orgUser", "id": ownerID, "orgRoleId": "ownerRole",
				"isCreator": true, "inviteAcceptedAt": 1}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.OrgUserDevice(orgID, ownerID, deviceID).Pkey, Skey: graphkey.OrgUserDevice(orgID, ownerID, deviceID).Skey,
			Body: map[string]any{"type": "orgUserDevice", "id": deviceID, "userId": ownerID,
				"name": "dev", "approvedAt": 1}, CreatedAt: now, UpdatedAt: now, SecondaryIndex: &deviceID},
		{Pkey: graphkey.App(orgID, appID).Pkey, Skey: graphkey.App(orgID, appID).Skey,
			Body: map[string]any{"type": "app", "id": appID, "name": "app",
				"localsReencryptionRequiredAt": map[string]any{ownerID: float64(5)}}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.Environment(orgID, appID, envID).Pkey, Skey: graphkey.Environment(orgID, appID, envID).Skey,
			Body: map[string]any{"type": "environment", "id": envID, "envParentId": appID,
				"environmentRoleId": "devEnvRole", "reencryptionRequiredAt": float64(5),
				"upgradedCrypto-2.1.0": true}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.OrgRole(orgID, "basicRole").Pkey, Skey: graphkey.OrgRole(orgID, "basicRole").Skey,
			Body: map[string]any{"type": "orgRole", "id": "basicRole", "isDefault": true,
				"defaultName": "Basic User"}, CreatedAt: now, UpdatedAt: now},
		{Pkey: graphkey.OrgUser(orgID, "basic-"+orgID).Pkey, Skey: graphkey.OrgUser(orgID, "basic-"+orgID).Skey,
			Body: map[string]any{"type": "orgUser", "id": "basic-" + orgID, "orgRoleId": "basicRole",
				"inviteAcceptedAt": 1}, CreatedAt: now, UpdatedAt: now},
	}}, now)
	g, err := graph.GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	prev := map[string]*db.Object{}
	for id, o := range g {
		prev[id] = o
	}
	c := &api.Context{Ctx: ctx, Tx: tx, Now: now, Prev: prev, Auth: &auth.Context{
		Type: "tokenAuthContext", Org: g[orgID], User: g[ownerID], OrgUserDevice: g[deviceID],
		OrgRoleID: "ownerRole", OrgPermissions: graph.NewCtx(g).OrgPermissions("ownerRole"),
	}, Action: &api.Action{Type: "envkey/api/REENCRYPT_ENVS"}}
	enc := func(v string) map[string]any { return map[string]any{"data": v, "nonce": "n"} }
	envUpdate := map[string]any{
		"env": enc("e"), "meta": enc("m"), "inherits": enc("i"), "changesets": enc("c"),
	}
	localUpdate := map[string]any{
		"env": enc("le"), "meta": enc("lm"), "changesets": enc("lc"),
	}
	payloadBytes, _ := json.Marshal(map[string]any{
		"keys": map[string]any{"users": map[string]any{ownerID: map[string]any{deviceID: map[string]any{
			appID: map[string]any{
				"environments": map[string]any{envID: envUpdate},
				"locals":       map[string]any{ownerID: localUpdate},
			},
		}}}},
		"blobs": map[string]any{appID: map[string]any{
			"environments": map[string]any{envID: envUpdate},
			"locals":       map[string]any{ownerID: localUpdate},
		}},
	})
	payload := json.RawMessage(payloadBytes)
	// Unauthorized user: env-params authorization rejects and no rows are written.
	gUnauth, err := graph.GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	cUnauth := &api.Context{Ctx: ctx, Tx: tx, Now: now, Auth: &auth.Context{
		Type: "tokenAuthContext", Org: gUnauth[orgID], User: gUnauth["basic-"+orgID],
		OrgUserDevice: gUnauth[deviceID], OrgRoleID: "basicRole",
		OrgPermissions: graph.NewCtx(gUnauth).OrgPermissions("basicRole"),
	}, Action: &api.Action{Type: "envkey/api/REENCRYPT_ENVS"}}
	if _, err := ReencryptEnvs.Update(cUnauth, payload, gUnauth, now); err != nil {
		t.Fatalf("unauthorized reencrypt update: %v", err)
	}
	unauthItems, err := blob.ApplyEnvParamsAction(cUnauth, "REENCRYPT_ENVS", payload, gUnauth, now)
	if err == nil || len(unauthItems.Puts) != 0 || len(unauthItems.Updates) != 0 ||
		len(unauthItems.HardDeleteScopes) != 0 || len(unauthItems.HardDeleteKeys) != 0 {
		t.Fatalf("unauthorized reencrypt err=%v items=%+v", err, unauthItems)
	}
	unchanged, _ := db.GetDB(ctx, tx, graphkey.Environment(orgID, appID, envID), nil, "")
	if unchanged == nil || unchanged.Body["reencryptionRequiredAt"] == nil {
		t.Fatalf("unauthorized reencrypt mutated environment row: %+v", unchanged)
	}
	if _, err := ReencryptEnvs.Update(c, payload, g, now); err != nil {
		t.Fatalf("reencrypt update: %v", err)
	}
	envItems, err := blob.ApplyEnvParamsAction(c, "REENCRYPT_ENVS", payload, g, now)
	if err != nil {
		t.Fatalf("reencrypt env params: %v", err)
	}
	items := graph.GetGraphTransactionItems(prev, g, now)
	items = db.Merge(items, envItems)
	execEnvItems(t, ctx, tx, items, now)

	envRow, err := db.GetDB(ctx, tx, graphkey.Environment(orgID, appID, envID), nil, "")
	if err != nil || envRow == nil {
		t.Fatalf("reloaded env: %v", err)
	}
	if _, ok := envRow.Body["reencryptionRequiredAt"]; ok || envRow.Body["encryptedById"] != deviceID {
		t.Fatalf("env flags = %+v", envRow.Body)
	}
	appRow, _ := db.GetDB(ctx, tx, graphkey.App(orgID, appID), nil, "")
	flags, _ := appRow.Body["localsReencryptionRequiredAt"].(map[string]any)
	if _, ok := flags[ownerID]; ok {
		t.Fatalf("locals flag preserved: %+v", flags)
	}
	// Newly written encrypted env key/blob rows round-trip.
	keyRow, _ := db.GetDB(ctx, tx, db.DbKey{
		Pkey: blob.UserEncryptedKeyPkey(orgID, ownerID, deviceID),
		Skey: "env|" + appID + "|" + envID + "|env|env"}, nil, "")
	if keyRow == nil || string(keyRow.Data) != `{"data":"e","nonce":"n"}` {
		t.Fatalf("reencrypted env key row = %+v", keyRow)
	}
	blobRow, _ := db.GetDB(ctx, tx, db.DbKey{
		Pkey: blob.EncryptedBlobPkey(orgID), Skey: "env|" + appID + "|" + envID + "|env|env"}, nil, "")
	if blobRow == nil || string(blobRow.Data) != `{"data":"e","nonce":"n"}` {
		t.Fatalf("reencrypted env blob row = %+v", blobRow)
	}
}

func strPtr(s string) *string { return &s }
